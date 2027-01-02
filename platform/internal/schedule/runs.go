package schedule

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/guard"
)

const runColumns = "id, schedule_id, schedule_name, kind, started_by, due_at, started_at, finished_at, state, detail, attention, window_end"

func scanRun(row interface{ Scan(...any) error }) (Run, error) {
	var run Run
	err := row.Scan(&run.ID, &run.ScheduleID, &run.ScheduleName, &run.Kind, &run.StartedBy, &run.DueAt, &run.StartedAt, &run.FinishedAt,
		&run.State, &run.Detail, &run.Attention, &run.windowEnd)
	return run, err
}

// Runs returns the latest runs of all schedules, newest first, without
// their reports.
func (s *Service) Runs(ctx context.Context, limit int) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+runColumns+" FROM schedule_runs ORDER BY id DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := []Run{}
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		s.mark(&run)
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

// Run returns one run with its report.
func (s *Service) Run(ctx context.Context, id int64) (Run, error) {
	var report string
	run, err := scanRun(s.db.QueryRowContext(ctx, "SELECT "+runColumns+" FROM schedule_runs WHERE id = ?", id))
	if err == nil {
		err = s.db.QueryRowContext(ctx, "SELECT report FROM schedule_runs WHERE id = ?", id).Scan(&report)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, ErrNoRun
	}
	if err != nil {
		return Run{}, err
	}
	s.mark(&run)
	if report != "" {
		run.Report = new(Report)
		if json.Unmarshal([]byte(report), run.Report) != nil {
			run.Report = nil
		}
	}
	return run, nil
}

// addRun saves a run of a schedule, unless one is still under way: then it
// saves that this one was skipped. A patch whose window has passed is saved
// as missed, and so is a workflow that would start much later than planned.
// Old runs leave the history.
func addRun(ctx context.Context, tx *sql.Tx, sch Schedule, by string, due, now time.Time) (Run, error) {
	run := Run{ScheduleID: sch.ID, ScheduleName: sch.Name, Kind: sch.Kind, StartedBy: by, DueAt: due.Unix(), StartedAt: now.Unix(), State: "running"}
	var busy int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM schedule_runs WHERE schedule_id = ? AND state = 'running'", sch.ID).Scan(&busy); err != nil {
		return Run{}, err
	}
	var windowEnd int64
	if sch.Kind == Patch {
		windowEnd = due.Add(time.Duration(sch.WindowMinutes) * time.Minute).Unix()
	}
	switch {
	case busy > 0:
		run.State, run.FinishedAt = "skipped", now.Unix()
		run.Detail = "Skipped, because the previous run was still in progress."
	case sch.Kind == Patch && now.Unix() >= windowEnd:
		// Updates are never installed outside the window, however late.
		run.State, run.FinishedAt = "missed", now.Unix()
		run.Detail = "IBRAMENU wasn't running during this window, so nothing was installed."
	case sch.Kind == Workflow && by == "schedule" && now.Sub(due) > workflowLate:
		// A workflow changes servers, and the person chose a time for that.
		run.State, run.FinishedAt = "missed", now.Unix()
		run.Detail = "IBRAMENU wasn't running at the planned time, so nothing was done."
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO schedule_runs (schedule_id, schedule_name, kind, started_by, due_at, started_at, finished_at, state, detail, window_end)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, run.ScheduleID, run.ScheduleName, run.Kind, run.StartedBy, run.DueAt, run.StartedAt, run.FinishedAt, run.State, run.Detail,
		windowEnd)
	if err != nil {
		return Run{}, err
	}
	if run.ID, err = result.LastInsertId(); err != nil {
		return Run{}, err
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM schedule_runs WHERE id <= ? AND state <> 'running'", run.ID-keepRuns)
	return run, err
}

// RunNow runs a check or a workflow at once, whether its schedule is on or
// off. Whoever calls it for a workflow has asked for the person's password.
func (s *Service) RunNow(ctx context.Context, id int64, user string) (Run, error) {
	sch, err := s.schedule(ctx, id)
	if err != nil {
		return Run{}, err
	}
	if sch.Kind == Patch {
		return Run{}, ErrWindow
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback()
	now := s.now()
	run, err := addRun(ctx, tx, sch, user, now, now)
	if err != nil {
		return Run{}, err
	}
	if run.State != "running" {
		return Run{}, ErrRunning // nothing is saved
	}
	if err := tx.Commit(); err != nil {
		return Run{}, err
	}
	s.audit(ctx, user, "run schedule now", sch.Name, "asked")
	// It goes on when this request has been answered, and ends when
	// IBRAMENU stops.
	s.mu.Lock()
	background := s.stop
	s.mu.Unlock()
	if background == nil {
		background = context.WithoutCancel(ctx)
	}
	s.begin(background, run.ID)
	return run, nil
}

// startDue saves a run for every schedule whose time has come, and plans
// its next time.
//
// If IBRAMENU was not running at the planned time, a check runs once as soon
// as it is running again, however many times were missed.
func (s *Service) startDue(ctx context.Context) error {
	now := s.now()
	rows, err := s.db.QueryContext(ctx, "SELECT "+scheduleColumns+" FROM schedules WHERE enabled = 1 AND next_due > 0 AND next_due <= ?", now.Unix())
	if err != nil {
		return err
	}
	var due []Schedule
	for rows.Next() {
		sch, err := scanSchedule(rows)
		if err != nil {
			rows.Close()
			return err
		}
		due = append(due, sch)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, sch := range due {
		if err := s.startOne(ctx, sch, now); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) startOne(ctx context.Context, sch Schedule, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Only if nobody changed or ran the schedule in between.
	result, err := tx.ExecContext(ctx, "UPDATE schedules SET next_due = ? WHERE id = ? AND enabled = 1 AND next_due = ?", s.due(sch), sch.ID, sch.NextDue)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return nil
	}
	run, err := addRun(ctx, tx, sch, "schedule", time.Unix(sch.NextDue, 0), now)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if run.State != "running" {
		s.audit(ctx, actor(sch.Name), "scheduled "+sch.Kind, sch.Name, run.State+": "+run.Detail)
		if s.ended != nil {
			s.ended(ctx, run)
		}
	}
	return nil
}

// actor is the name that a schedule's own doings are recorded under.
func actor(name string) string { return "schedule: " + name }

// Tick starts the runs whose time has come, and picks up every run that is
// under way and that nobody works on: a new one, or one that a restart of
// IBRAMENU interrupted.
func (s *Service) Tick(ctx context.Context) {
	if s.wait != nil && s.wait(ctx) {
		// IBRAMENU has just started and its servers have not found it
		// again. A run now would call every one of them offline.
		return
	}
	if err := s.startDue(ctx); err != nil && ctx.Err() == nil {
		slog.Error("the schedules could not be checked", "error", err)
		return
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+runColumns+" FROM schedule_runs WHERE state = 'running' ORDER BY id")
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("the scheduled runs could not be read", "error", err)
		}
		return
	}
	var running []Run
	for rows.Next() {
		if run, err := scanRun(rows); err == nil {
			running = append(running, run)
		}
	}
	rows.Close()
	for _, run := range running {
		s.begin(ctx, run.ID)
	}
	s.tellSlow(ctx, running)
}

// tellSlow says once about each run that is still going long after it should
// have ended. While such a run holds its schedule, every later run is
// skipped, and a skipped run tells nobody.
func (s *Service) tellSlow(ctx context.Context, running []Run) {
	s.mu.Lock()
	var hanging []Run
	still := map[int64]bool{}
	for _, run := range running {
		still[run.ID] = true
		if s.mark(&run); run.Slow && !s.told[run.ID] {
			s.told[run.ID] = true
			hanging = append(hanging, run)
		}
	}
	for id := range s.told {
		if !still[id] {
			delete(s.told, id)
		}
	}
	s.mu.Unlock()
	for _, run := range hanging {
		s.audit(ctx, actor(run.ScheduleName), "scheduled "+run.Kind, run.ScheduleName, "still in progress after "+Lasted(s.now().Sub(time.Unix(run.StartedAt, 0))))
		if s.slow != nil {
			s.slow(ctx, run)
		}
	}
}

// Lasted says how long something has been going, in whole hours or, under
// two hours, in minutes: "6 hours", "75 minutes".
func Lasted(d time.Duration) string {
	if d < 2*time.Hour {
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	}
	return fmt.Sprintf("%d hours", int(d.Hours()))
}

// begin works on a run in the background, unless that is happening already.
func (s *Service) begin(ctx context.Context, id int64) {
	s.mu.Lock()
	if s.active[id] {
		s.mu.Unlock()
		return
	}
	s.active[id] = true
	s.working.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.working.Done()
		defer func() {
			s.mu.Lock()
			delete(s.active, id)
			s.mu.Unlock()
		}()
		crashed := guard.Try("a scheduled run", func() {
			if err := s.work(ctx, id); err != nil && ctx.Err() == nil {
				slog.Error("a scheduled run could not go on", "run", id, "error", err)
			}
		})
		if crashed {
			s.crashed(ctx, id)
		}
	}()
}

// maxCrashes is how often IBRAMENU may run into an error of its own while
// it works on one run before the run is ended.
const maxCrashes = 3

// crashed notes that IBRAMENU ran into an error of its own while it worked
// on a run. The next look picks the run up again, as after a restart. A run
// that keeps crashing is ended, so that it doesn't hold up its schedule for
// good: every later run would be skipped while it is "running".
func (s *Service) crashed(ctx context.Context, id int64) {
	s.mu.Lock()
	s.crashes[id]++
	times := s.crashes[id]
	if times >= maxCrashes {
		delete(s.crashes, id)
	}
	s.mu.Unlock()
	if times < maxCrashes {
		return
	}
	run, err := scanRun(s.db.QueryRowContext(ctx, "SELECT "+runColumns+" FROM schedule_runs WHERE id = ? AND state = 'running'", id))
	if err != nil {
		return
	}
	detail := fmt.Sprintf("Stopped, because IBRAMENU ran into an error of its own %d times while working on it. Its log has the details: please report them.", maxCrashes)
	if err := s.finish(ctx, run, "failed", detail, nil); err != nil {
		slog.Error("a scheduled run that kept crashing could not be ended", "run", id, "error", err)
	}
}

// work does what a run is for and saves how it ended.
func (s *Service) work(ctx context.Context, id int64) error {
	run, err := scanRun(s.db.QueryRowContext(ctx, "SELECT "+runColumns+" FROM schedule_runs WHERE id = ? AND state = 'running'", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	sch, err := s.schedule(ctx, run.ScheduleID)
	if errors.Is(err, ErrNotFound) {
		return s.finish(ctx, run, "failed", "Didn't finish, because its schedule was removed.", nil)
	}
	if err != nil {
		return err
	}
	if sch.Kind == Patch {
		return s.patch(ctx, run, sch)
	}
	if sch.Kind == Workflow {
		return s.workflow(ctx, run, sch)
	}
	limited, cancel := context.WithTimeout(ctx, checkTime)
	defer cancel()
	report := s.check(limited, sch)
	if ctx.Err() != nil {
		// IBRAMENU is stopping. The run stays as it is and starts again.
		return ctx.Err()
	}
	if limited.Err() != nil {
		return s.finish(ctx, run, "failed", fmt.Sprintf("Timed out after %d minutes, before everything was checked.", int(checkTime.Minutes())), &report)
	}
	state, detail := "ok", "Nothing needs attention."
	if len(report.Systems) == 0 {
		detail = "There was nothing to check: none of its servers are connected to IBRAMENU."
	}
	if n := report.attention(); n == 1 {
		state, detail = "attention", "1 thing needs attention."
	} else if n > 1 {
		state, detail = "attention", fmt.Sprintf("%d things need attention.", n)
	}
	return s.finish(ctx, run, state, detail, &report)
}

// finish saves how a run ended, once.
func (s *Service) finish(ctx context.Context, run Run, state, detail string, report *Report) error {
	now := s.now()
	if run.StartedBy == "schedule" && time.Unix(run.StartedAt, 0).Sub(time.Unix(run.DueAt, 0)) > lateAfter {
		detail += " It ran later than planned, because IBRAMENU wasn't running at that time."
	}
	text, attention := "", 0
	if report != nil {
		raw, err := json.Marshal(report)
		if err != nil {
			return err
		}
		text, attention = string(raw), report.attention()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	result, err := s.db.ExecContext(ctx, "UPDATE schedule_runs SET state = ?, detail = ?, attention = ?, report = ?, finished_at = ? WHERE id = ? AND state = 'running'",
		state, detail, attention, text, now.Unix(), run.ID)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n > 0 {
		s.audit(ctx, actor(run.ScheduleName), "scheduled "+run.Kind, run.ScheduleName, state+": "+detail)
		if s.ended != nil {
			run.State, run.Detail, run.Attention, run.Report, run.FinishedAt = state, detail, attention, report, now.Unix()
			s.ended(ctx, run)
		}
	}
	return nil
}

// Watch runs the schedules until ctx ends.
func (s *Service) Watch(ctx context.Context) {
	s.mu.Lock()
	s.stop = ctx
	s.mu.Unlock()
	ticker := time.NewTicker(tickEvery)
	defer ticker.Stop()
	for {
		s.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
