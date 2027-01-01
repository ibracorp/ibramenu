package hosts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/guard"
)

// MaxSetApps is the most apps that are installed in one go.
const MaxSetApps = 20

// AppSetInstall is the action of installing several apps in one go.
const AppSetInstall = "app-set-install"

// These errors are written for the person.
var (
	ErrSetApps    = Refused{"Choose between 1 and 20 apps, each only once."}
	ErrSetRunning = Refused{"Apps are already being installed on this server. Wait for that to finish, or stop it."}
	ErrSetEnded   = Refused{"That install has already ended."}
)

// SetApp is one app of a new set. Recipe names the recipe the person was
// shown. Empty stands for the recipe that this IBRAMENU has now.
type SetApp struct {
	ID     string `json:"id"`
	Recipe string `json:"recipe,omitempty"`
}

// AppSetItem is one app's turn in a set.
type AppSetItem struct {
	App  string `json:"app"`
	Name string `json:"name"`
	// State is "waiting", "installing", "ok", "failed" or "skipped".
	State string `json:"state"`
	// Detail is why an app wasn't installed, or what to know about one that was.
	Detail     string `json:"detail,omitempty"`
	FinishedAt int64  `json:"finishedAt,omitempty"`
	// FirstRun is what to know straight after installing the app.
	FirstRun string `json:"firstRun,omitempty"`

	id       int64
	position int
	recipe   string
	jobID    int64
}

// AppSet installs several apps on one Linux server, one after the other,
// each with its default settings. An app that fails does not stop the others.
type AppSet struct {
	ID       int64  `json:"id"`
	HostID   int64  `json:"hostId"`
	HostName string `json:"hostName"`
	User     string `json:"user"`
	// State is "running", "stopping", "ok" (every app installed), "partly"
	// (some), "failed" (none) or "stopped".
	State      string       `json:"state"`
	Detail     string       `json:"detail,omitempty"`
	StartedAt  int64        `json:"startedAt"`
	FinishedAt int64        `json:"finishedAt,omitempty"`
	Items      []AppSetItem `json:"items"`
}

// Ended reports whether nothing more happens in a set.
func (s AppSet) Ended() bool { return s.State != "running" && s.State != "stopping" }

// CheckAppSet checks the apps of a new set and puts them in the order they
// are installed in: an app comes after the apps it needs.
func CheckAppSet(apps []SetApp) ([]AppSetItem, error) {
	if len(apps) == 0 || len(apps) > MaxSetApps {
		return nil, ErrSetApps
	}
	chosen := map[string]CatalogueApp{}
	for _, app := range apps {
		known, ok := catalogueApp(app.ID)
		if !ok {
			return nil, errApp
		}
		if _, twice := chosen[app.ID]; twice {
			return nil, ErrSetApps
		}
		if app.Recipe != "" && app.Recipe != known.Recipe {
			return nil, errRecipe
		}
		// In a set every app gets its default settings, so nobody is asked.
		for _, input := range known.Inputs {
			if input.Required {
				return nil, Refused{known.Name + " needs settings that only you can enter, so it can't be installed together with others. Install it on its own."}
			}
		}
		chosen[app.ID] = known
	}
	for _, app := range apps {
		for _, rival := range chosen {
			if slices.Contains(chosen[app.ID].Conflicts, rival.Name) {
				return nil, Refused{chosen[app.ID].Name + " and " + rival.Name + " can't run on the same server. Choose one of them."}
			}
		}
	}
	items := []AppSetItem{}
	placed := map[string]bool{}
	for len(items) < len(apps) {
		before := len(items)
		for _, app := range apps {
			known := chosen[app.ID]
			ready := !placed[app.ID] && !slices.ContainsFunc(known.Needs, func(needed string) bool {
				_, inSet := chosen[needed]
				return inSet && !placed[needed]
			})
			if ready {
				placed[app.ID] = true
				items = append(items, AppSetItem{App: known.ID, Name: known.Name, State: "waiting", position: len(items), recipe: known.Recipe})
			}
		}
		if len(items) == before {
			return nil, ErrSetApps // apps that need each other in a circle
		}
	}
	return items, nil
}

// StartAppSet saves a set of apps to install on a server. The apps are then
// installed by Watch.
func (s *Service) StartAppSet(ctx context.Context, id int64, user string, apps []SetApp) (AppSet, error) {
	items, err := CheckAppSet(apps)
	if err != nil {
		return AppSet{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AppSet{}, err
	}
	defer tx.Rollback()
	var name, limits string
	err = tx.QueryRowContext(ctx, "SELECT name, limits FROM linux_hosts WHERE id = ?", id).Scan(&name, &limits)
	if errors.Is(err, sql.ErrNoRows) {
		return AppSet{}, ErrNotFound
	}
	if err != nil {
		return AppSet{}, err
	}
	// Say no early where the server would.
	var allowed ops.Limits
	json.Unmarshal([]byte(limits), &allowed)
	if level, _ := ops.ParseLevel(allowed.Docker); level < ops.Catalogue[ops.AppsApply].Min {
		tx.Rollback()
		s.audit(ctx, user, actionWords[AppSetInstall], name, "refused: the server does not allow it")
		return AppSet{}, NotAllowed{ops.Docker}
	}
	var busy int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM linux_app_sets WHERE host_id = ? AND state IN ('running', 'stopping')", id).Scan(&busy); err != nil {
		return AppSet{}, err
	}
	if busy > 0 {
		return AppSet{}, ErrSetRunning
	}
	result, err := tx.ExecContext(ctx, "INSERT INTO linux_app_sets (host_id, host_name, user, state, started_at) VALUES (?, ?, ?, 'running', ?)",
		id, name, user, s.now().Unix())
	if err != nil {
		return AppSet{}, err
	}
	set, err := result.LastInsertId()
	if err != nil {
		return AppSet{}, err
	}
	names := make([]string, len(items))
	for i, item := range items {
		if _, err := tx.ExecContext(ctx, "INSERT INTO linux_app_set_items (set_id, position, app, name, recipe) VALUES (?, ?, ?, ?, ?)",
			set, item.position, item.App, item.Name, item.recipe); err != nil {
			return AppSet{}, err
		}
		names[i] = item.Name
	}
	if err := tx.Commit(); err != nil {
		return AppSet{}, err
	}
	s.audit(ctx, user, actionWords[AppSetInstall], name+": "+strings.Join(names, ", "), "asked")
	return s.AppSetByID(ctx, set)
}

// AppSetByID returns one set with its apps.
func (s *Service) AppSetByID(ctx context.Context, id int64) (AppSet, error) {
	var set AppSet
	err := s.db.QueryRowContext(ctx, "SELECT id, host_id, host_name, user, state, detail, started_at, finished_at FROM linux_app_sets WHERE id = ?", id).
		Scan(&set.ID, &set.HostID, &set.HostName, &set.User, &set.State, &set.Detail, &set.StartedAt, &set.FinishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return AppSet{}, ErrNotFound
	}
	if err != nil {
		return AppSet{}, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, position, app, name, recipe, state, detail, job_id, finished_at FROM linux_app_set_items WHERE set_id = ? ORDER BY position", id)
	if err != nil {
		return AppSet{}, err
	}
	defer rows.Close()
	set.Items = []AppSetItem{}
	for rows.Next() {
		var item AppSetItem
		if err := rows.Scan(&item.id, &item.position, &item.App, &item.Name, &item.recipe, &item.State, &item.Detail, &item.jobID, &item.FinishedAt); err != nil {
			return AppSet{}, err
		}
		if known, ok := catalogueApp(item.App); ok {
			item.FirstRun = known.FirstRun
		}
		set.Items = append(set.Items, item)
	}
	return set, rows.Err()
}

// LatestAppSet returns the newest set of a server, or nil if it never had one.
func (s *Service) LatestAppSet(ctx context.Context, host int64) (*AppSet, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, "SELECT id FROM linux_app_sets WHERE host_id = ? ORDER BY id DESC LIMIT 1", host).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	set, err := s.AppSetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return &set, nil
}

// StopAppSet lets the app that is being installed finish, and leaves the
// apps after it alone.
func (s *Service) StopAppSet(ctx context.Context, host, id int64, user string) error {
	result, err := s.db.ExecContext(ctx, "UPDATE linux_app_sets SET state = 'stopping' WHERE id = ? AND host_id = ? AND state = 'running'", id, host)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		var state string
		if err := s.db.QueryRowContext(ctx, "SELECT state FROM linux_app_sets WHERE id = ? AND host_id = ?", id, host).Scan(&state); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if state == "stopping" {
			return nil
		}
		return ErrSetEnded
	}
	var name string
	s.db.QueryRowContext(ctx, "SELECT host_name FROM linux_app_sets WHERE id = ?", id).Scan(&name)
	s.audit(ctx, user, "stop installing apps", name, "asked")
	return nil
}

// Online reports whether a server's agent is connected.
func (s *Service) Online(ctx context.Context, id int64) (bool, error) {
	var lastSeen int64
	err := s.db.QueryRowContext(ctx, "SELECT last_seen FROM linux_hosts WHERE id = ?", id).Scan(&lastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return err == nil && lastSeen > 0 && s.now().Sub(time.Unix(lastSeen, 0)) < s.away(), err
}

// HostByCode returns the server that was added with a single-use code, or 0
// if no server was.
func (s *Service) HostByCode(ctx context.Context, code string) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, "SELECT id FROM linux_hosts WHERE enrol_code = ?", hashCode(code)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// AdvanceAppSets moves every set that is under way one step along, if it
// can. Everything it needs is saved, so it can be called again after a restart.
func (s *Service) AdvanceAppSets(ctx context.Context) {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM linux_app_sets WHERE state IN ('running', 'stopping') ORDER BY id")
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("the app sets could not be read", "error", err)
		}
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		giveUp := s.setStrikes.Try("an install of several apps", id, func() {
			if err := s.advanceSet(ctx, id); err != nil && ctx.Err() == nil {
				slog.Error("an app set could not go on", "set", id, "error", err)
			}
		})
		if giveUp {
			if err := s.giveUpAppSet(ctx, id); err != nil {
				slog.Error("an app set that kept crashing could not be ended", "set", id, "error", err)
			}
		}
	}
}

// giveUpAppSet ends a set after the work on it crashed again and again, so
// that its server is free for other installs. It reads as little as it can,
// because something about this set is what crashes.
func (s *Service) giveUpAppSet(ctx context.Context, id int64) error {
	now := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var user, host string
	if err := tx.QueryRowContext(ctx, "UPDATE linux_app_sets SET state = 'failed', detail = ?, finished_at = ? WHERE id = ? AND state IN ('running', 'stopping') RETURNING user, host_name",
		guard.GaveUp, now, id).Scan(&user, &host); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE linux_app_set_items SET state = 'failed', finished_at = ?,
		detail = 'IBRAMENU stopped following this install. The list of installed apps shows whether it worked.'
		WHERE set_id = ? AND state = 'installing'`, now, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE linux_app_set_items SET state = 'skipped', detail = 'Not installed, because the install was stopped.', finished_at = ?
		WHERE set_id = ? AND state = 'waiting'`, now, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.audit(ctx, user, actionWords[AppSetInstall], host, "failed: "+guard.GaveUp)
	return nil
}

func (s *Service) advanceSet(ctx context.Context, id int64) error {
	set, err := s.AppSetByID(ctx, id)
	if err != nil {
		return err
	}
	var item *AppSetItem
	for i := range set.Items {
		if state := set.Items[i].State; state == "waiting" || state == "installing" {
			item = &set.Items[i]
			break
		}
	}
	if item == nil {
		return s.endAppSet(ctx, set)
	}
	if item.State == "waiting" {
		if set.State == "stopping" {
			if _, err := s.db.ExecContext(ctx, `UPDATE linux_app_set_items SET state = 'skipped', detail = 'Skipped, because you stopped the install.', finished_at = ?
				WHERE set_id = ? AND state = 'waiting'`, s.now().Unix(), set.ID); err != nil {
				return err
			}
			return nil // the next look ends the set
		}
		if s.reconnecting(ctx, set.HostID) {
			return nil // IBRAMENU has just started, and the server has not found it again yet
		}
		return s.setInstall(ctx, set, item)
	}
	var state, detail string
	if err := s.db.QueryRowContext(ctx, "SELECT state, detail FROM linux_jobs WHERE id = ?", item.jobID).Scan(&state, &detail); err != nil {
		return err
	}
	switch state {
	case "queued", "running":
		return nil
	case "ok":
		// What the checks warned about before the install stays as the detail.
		_, err := s.db.ExecContext(ctx, "UPDATE linux_app_set_items SET state = 'ok', finished_at = ? WHERE id = ?", s.now().Unix(), item.id)
		return err
	case "unknown":
		detail = "The server never reported how the install went. Check the app on the Apps page."
	}
	if detail == "" {
		detail = "The install failed. The server's list of changes on the Apps page has the output."
	}
	return s.failSetItem(ctx, set, item, detail, false)
}

// setInstall has the server check one app and then starts its install.
func (s *Service) setInstall(ctx context.Context, set AppSet, item *AppSetItem) error {
	known, ok := catalogueApp(item.App)
	if !ok || known.Recipe != item.recipe {
		return s.failSetItem(ctx, set, item, "The app's recipe has changed since you chose it. Install it from the Apps page.", false)
	}
	plan, err := s.AppPlan(ctx, set.HostID, item.App, ops.AppInstall, nil, false)
	if err != nil {
		if errors.Is(err, ErrNoAnswer) {
			return nil // the server may be busy with the app before; asked again in a moment
		}
		// Without its agent, or with an agent that knows no apps, no app can be installed.
		all := errors.Is(err, ErrNotConnected) || errors.Is(err, ErrNotFound) || errors.Is(err, errNoAgent)
		return s.failSetItem(ctx, set, item, personText(err), all)
	}
	var stops, warnings []string
	for _, check := range plan.Checks {
		switch check.State {
		case ops.CheckStop:
			stops = append(stops, check.Text)
		case ops.CheckWarn:
			warnings = append(warnings, check.Text)
		}
	}
	if !plan.OK || len(stops) > 0 {
		detail := strings.Join(stops, " ")
		if detail == "" {
			detail = "The server's checks didn't pass."
		}
		return s.failSetItem(ctx, set, item, detail, false)
	}
	raw, err := json.Marshal(ops.AppRequest{App: item.App, Recipe: item.recipe, Mode: ops.AppInstall})
	if err != nil {
		return err
	}
	_, err = s.startWith(ctx, set.HostID, set.User, AppInstall, known.Name, ops.Request{Op: ops.AppsApply, Params: raw},
		func(tx *sql.Tx, job int64) error {
			_, err := tx.ExecContext(ctx, "UPDATE linux_app_set_items SET state = 'installing', job_id = ?, detail = ? WHERE id = ? AND state = 'waiting'",
				job, cut(strings.Join(warnings, " "), 1200), item.id)
			return err
		})
	switch {
	case errors.Is(err, ErrBusy):
		return nil // another change on this server comes first
	case err != nil && !ForPerson(err) && !errors.Is(err, ErrNotFound):
		return err
	case err != nil:
		return s.failSetItem(ctx, set, item, personText(err), true)
	}
	return nil
}

// failSetItem notes why an app wasn't installed. The apps after it still get
// their turn, unless all says that the reason holds for every app.
func (s *Service) failSetItem(ctx context.Context, set AppSet, item *AppSetItem, detail string, all bool) error {
	now := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE linux_app_set_items SET state = 'failed', detail = ?, finished_at = ? WHERE id = ?", cut(detail, 1200), now, item.id); err != nil {
		return err
	}
	if all {
		if _, err := tx.ExecContext(ctx, `UPDATE linux_app_set_items SET state = 'skipped', detail = ?, finished_at = ? WHERE set_id = ? AND state = 'waiting'`,
			"Skipped, because what stopped "+item.Name+" would stop this app too.", now, set.ID); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.audit(ctx, set.User, actionWords[AppSetInstall], set.HostName+": "+item.Name, "failed: "+detail)
	return nil
}

// endAppSet closes a set that has no app left, and says in one line how it went.
func (s *Service) endAppSet(ctx context.Context, set AppSet) error {
	var installed, missing []string
	for _, item := range set.Items {
		if item.State == "ok" {
			installed = append(installed, item.Name)
		} else {
			missing = append(missing, item.Name)
		}
	}
	state := "ok"
	detail := fmt.Sprintf("All %d apps are installed.", len(installed))
	if len(installed) == 1 {
		detail = installed[0] + " is installed."
	}
	switch {
	case set.State == "stopping" && len(missing) > 0:
		state = "stopped"
		detail = fmt.Sprintf("Stopped by you. Installed %d of %d apps. Not installed: %s.", len(installed), len(set.Items), strings.Join(missing, ", "))
	case len(installed) == 0:
		state = "failed"
		detail = "No app was installed. Each app below says why."
	case len(missing) > 0:
		state = "partly"
		detail = fmt.Sprintf("Installed %d of %d apps. Not installed: %s. Each one below says why.", len(installed), len(set.Items), strings.Join(missing, ", "))
	}
	result, err := s.db.ExecContext(ctx, "UPDATE linux_app_sets SET state = ?, detail = ?, finished_at = ? WHERE id = ? AND state IN ('running', 'stopping')",
		state, detail, s.now().Unix(), set.ID)
	if err != nil {
		return err
	}
	if changed, _ := result.RowsAffected(); changed > 0 {
		s.audit(ctx, set.User, actionWords[AppSetInstall], set.HostName, state+": "+detail)
	}
	return nil
}

func init() { actionWords[AppSetInstall] = "install several apps" }
