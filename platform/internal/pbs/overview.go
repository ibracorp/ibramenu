package pbs

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

// Overview is what a backup server says about itself, without the list of
// backups: that list is read for one datastore at a time, by Contents.
type Overview struct {
	Datastores []Datastore `json:"datastores"`
	// FailedTasks are the tasks that ended with an error in the last seven
	// days, newest first, at most 50.
	FailedTasks []Task `json:"failedTasks"`
	// Findings are what a person should look at, most important first.
	Findings []Finding `json:"findings"`
	// Unread names the parts that the token may not read, or that this
	// version of the server does not have: "jobs" or "tasks".
	Unread []string `json:"unread,omitempty"`
}

// Datastore is one place where a backup server keeps backups.
type Datastore struct {
	Name    string `json:"name"`
	Comment string `json:"comment,omitempty"`
	// Maintenance is set while the datastore is in maintenance mode, such as
	// "read-only" or "offline".
	Maintenance string `json:"maintenance,omitempty"`
	// Problem is why the server could not read the datastore.
	Problem string `json:"problem,omitempty"`
	// In bytes. All 0 if the token may not see the use of this datastore.
	Total     int64 `json:"total"`
	Used      int64 `json:"used"`
	Available int64 `json:"available"`
	// FullAt is the server's estimate of when the datastore is full, as a
	// Unix time. 0 if it has none, or if the use is not growing.
	FullAt int64 `json:"fullAt,omitempty"`
	// GC is the garbage collection, which frees the space of deleted backups.
	GC *GC `json:"gc,omitempty"`
	// VerifyJobs check that backups can still be read. PruneJobs delete old
	// backups by the rules that the administrator set.
	VerifyJobs []Job `json:"verifyJobs"`
	PruneJobs  []Job `json:"pruneJobs"`
}

// GC is the last garbage collection of a datastore.
type GC struct {
	Schedule string `json:"schedule,omitempty"`
	NextRun  int64  `json:"nextRun,omitempty"`
	// LastRun is when it last ended. 0 if it never ran.
	LastRun int64 `json:"lastRun,omitempty"`
	// LastState is "OK", or what went wrong.
	LastState string `json:"lastState,omitempty"`
	Failed    bool   `json:"failed,omitempty"`
	// RemovedBytes were freed by the last run. PendingBytes wait for the next one.
	RemovedBytes int64 `json:"removedBytes"`
	PendingBytes int64 `json:"pendingBytes"`
	// DataBytes is the size of all backups as their guests see them, and
	// DiskBytes what they take on disk after deduplication.
	DataBytes int64 `json:"dataBytes"`
	DiskBytes int64 `json:"diskBytes"`
	// BadChunks are pieces of backups that a verification found damaged and
	// that are still there.
	BadChunks int64 `json:"badChunks"`
	// scheduleKnown is false for an older server, which doesn't say
	// whether garbage collection has a schedule.
	scheduleKnown bool
}

// Job is a verification or prune job of a datastore.
type Job struct {
	ID        string `json:"id"`
	Namespace string `json:"namespace,omitempty"`
	Comment   string `json:"comment,omitempty"`
	Schedule  string `json:"schedule,omitempty"`
	Disabled  bool   `json:"disabled,omitempty"`
	NextRun   int64  `json:"nextRun,omitempty"`
	// LastRun is when it last ended. 0 if it never ran.
	LastRun   int64  `json:"lastRun,omitempty"`
	LastState string `json:"lastState,omitempty"`
	Failed    bool   `json:"failed,omitempty"`
	// Keep says what a prune job keeps, such as "7 daily, 4 weekly".
	Keep string `json:"keep,omitempty"`
	// ReverifyDays says after how many days a verification job checks a
	// backup again. 0: never again once it was verified.
	ReverifyDays int64 `json:"reverifyDays,omitempty"`
}

// Task is something the backup server did.
type Task struct {
	UPID string `json:"upid"`
	// Kind is the server's name for the kind of work, such as "backup",
	// "verificationjob" or "garbage_collection".
	Kind string `json:"kind"`
	// Subject is what it worked on, such as "store1:vm/101".
	Subject   string `json:"subject,omitempty"`
	User      string `json:"user"`
	StartedAt int64  `json:"startedAt"`
	EndedAt   int64  `json:"endedAt"`
	Status    string `json:"status"`
}

// Finding is one thing about a backup server that a person should know.
type Finding struct {
	// Level is "attention" or "info".
	Level     string `json:"level"`
	Text      string `json:"text"`
	Datastore string `json:"datastore,omitempty"`
}

const (
	attention = "attention"
	info      = "info"
	// From this much use, a datastore needs attention. The scheduled check
	// uses the same mark for disks and Proxmox storage.
	nearlyFull = 0.9
)

// worked reports whether a state that the server gives for a finished job or
// task means that it did its work. Warnings still count as done.
func worked(state string) bool {
	return state == "OK" || strings.HasPrefix(state, "WARNINGS")
}

// What the server answers. The names of the fields are the server's.
type (
	gcStatus struct {
		UPID          string `json:"upid"`
		IndexData     int64  `json:"index-data-bytes"`
		DiskBytes     int64  `json:"disk-bytes"`
		RemovedBytes  int64  `json:"removed-bytes"`
		PendingBytes  int64  `json:"pending-bytes"`
		StillBad      int64  `json:"still-bad"`
		Schedule      string `json:"schedule"`
		NextRun       int64  `json:"next-run"`
		LastRunEnd    int64  `json:"last-run-endtime"`
		LastRunState  string `json:"last-run-state"`
		DatastoreName string `json:"store"`
	}
	usage struct {
		Store string `json:"store"`
		// The server leaves these out for a datastore whose use the token
		// may not see, and can give -1 for one it could not read.
		Total    *int64    `json:"total"`
		Used     *int64    `json:"used"`
		Avail    *int64    `json:"avail"`
		FullDate int64     `json:"estimated-full-date"`
		Error    string    `json:"error"`
		GC       *gcStatus `json:"gc-status"`
	}
	jobAnswer struct {
		ID            string `json:"id"`
		Store         string `json:"store"`
		NS            string `json:"ns"`
		Comment       string `json:"comment"`
		Schedule      string `json:"schedule"`
		Disable       bool   `json:"disable"`
		NextRun       int64  `json:"next-run"`
		LastRunEnd    int64  `json:"last-run-endtime"`
		LastRunState  string `json:"last-run-state"`
		OutdatedAfter int64  `json:"outdated-after"`
		KeepLast      int64  `json:"keep-last"`
		KeepHourly    int64  `json:"keep-hourly"`
		KeepDaily     int64  `json:"keep-daily"`
		KeepWeekly    int64  `json:"keep-weekly"`
		KeepMonthly   int64  `json:"keep-monthly"`
		KeepYearly    int64  `json:"keep-yearly"`
	}
)

func (j jobAnswer) job() Job {
	job := Job{ID: proxmox.Clean(j.ID), Namespace: proxmox.Clean(j.NS), Comment: proxmox.Clean(j.Comment), Schedule: proxmox.Clean(j.Schedule),
		Disabled: j.Disable, NextRun: j.NextRun, LastRun: j.LastRunEnd, LastState: proxmox.Clean(j.LastRunState), ReverifyDays: j.OutdatedAfter}
	job.Failed = job.LastState != "" && !worked(job.LastState)
	var keep []string
	for _, rule := range []struct {
		count int64
		name  string
	}{{j.KeepLast, "last"}, {j.KeepHourly, "hourly"}, {j.KeepDaily, "daily"}, {j.KeepWeekly, "weekly"}, {j.KeepMonthly, "monthly"}, {j.KeepYearly, "yearly"}} {
		if rule.count > 0 {
			keep = append(keep, strconv.FormatInt(rule.count, 10)+" "+rule.name)
		}
	}
	job.Keep = strings.Join(keep, ", ")
	return job
}

func (g gcStatus) gc() *GC {
	gc := &GC{Schedule: proxmox.Clean(g.Schedule), NextRun: g.NextRun, LastRun: g.LastRunEnd, LastState: proxmox.Clean(g.LastRunState),
		RemovedBytes: g.RemovedBytes, PendingBytes: g.PendingBytes, DataBytes: g.IndexData, DiskBytes: g.DiskBytes, BadChunks: g.StillBad}
	// Older servers only say which task ran it last, not when it ended.
	if gc.LastRun == 0 {
		gc.LastRun = upidTime(g.UPID)
	}
	gc.Failed = gc.LastState != "" && !worked(gc.LastState)
	return gc
}

// Overview reads the datastores of a connected server, their jobs and the
// tasks that failed lately.
func (s *Service) Overview(ctx context.Context, id int64) (Overview, error) {
	client, err := s.client(ctx, id)
	if err != nil {
		return Overview{}, err
	}
	defer client.close()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	overview, err := client.overview(ctx, time.Now())
	return overview, saved(err)
}

func (c *client) overview(ctx context.Context, now time.Time) (Overview, error) {
	overview := Overview{Datastores: []Datastore{}, FailedTasks: []Task{}, Findings: []Finding{}}

	// One request for how full every datastore is, with the server's own
	// estimate of when it is full.
	var usages []usage
	if err := c.get(ctx, "/status/datastore-usage", nil, &usages); err != nil {
		return Overview{}, err
	}
	// Comments and maintenance mode are in the list of datastores.
	var listed []struct {
		Store       string `json:"store"`
		Comment     string `json:"comment"`
		Maintenance string `json:"maintenance"`
	}
	if _, err := c.optional(ctx, "/admin/datastore", nil, &listed); err != nil {
		return Overview{}, err
	}
	stores := map[string]*Datastore{}
	for _, u := range usages {
		store := Datastore{Name: proxmox.Clean(u.Store), Problem: proxmox.Clean(u.Error), VerifyJobs: []Job{}, PruneJobs: []Job{}}
		if u.Total != nil && u.Used != nil && *u.Total > 0 && *u.Used >= 0 {
			store.Total, store.Used = *u.Total, *u.Used
			if u.Avail != nil && *u.Avail >= 0 {
				store.Available = *u.Avail
			}
		}
		// An estimate in the past means that the use is not growing.
		if u.FullDate > now.Unix() {
			store.FullAt = u.FullDate
		}
		if u.GC != nil {
			store.GC = u.GC.gc()
		}
		overview.Datastores = append(overview.Datastores, store)
	}
	slices.SortFunc(overview.Datastores, func(a, b Datastore) int { return strings.Compare(a.Name, b.Name) })
	for i := range overview.Datastores {
		stores[overview.Datastores[i].Name] = &overview.Datastores[i]
	}
	for _, l := range listed {
		if store := stores[l.Store]; store != nil {
			store.Comment = proxmox.Clean(l.Comment)
			// The form is "read-only,message=..." or "offline".
			kind, _, _ := strings.Cut(l.Maintenance, ",")
			store.Maintenance = proxmox.Clean(kind)
		}
	}

	// Garbage collection with its schedule, on servers that list it. Older
	// ones gave the last run with the use, above.
	var collections []gcStatus
	if ok, err := c.optional(ctx, "/admin/gc", nil, &collections); err != nil {
		return Overview{}, err
	} else if ok {
		for _, g := range collections {
			if store := stores[g.DatastoreName]; store != nil {
				store.GC = g.gc()
				store.GC.scheduleKnown = true
			}
		}
	}

	jobsRead := true
	for _, kind := range []string{"verify", "prune"} {
		var jobs []jobAnswer
		ok, err := c.optional(ctx, "/admin/"+kind, nil, &jobs)
		if err != nil {
			return Overview{}, err
		}
		jobsRead = jobsRead && ok
		for _, j := range jobs {
			store := stores[j.Store]
			if store == nil {
				continue
			}
			if kind == "verify" {
				store.VerifyJobs = append(store.VerifyJobs, j.job())
			} else {
				store.PruneJobs = append(store.PruneJobs, j.job())
			}
		}
	}
	if !jobsRead {
		overview.Unread = append(overview.Unread, "jobs")
	}

	// Tasks of every user need the privilege Sys.Audit.
	var tasks []struct {
		UPID       string `json:"upid"`
		WorkerType string `json:"worker_type"`
		WorkerID   string `json:"worker_id"`
		User       string `json:"user"`
		StartTime  int64  `json:"starttime"`
		EndTime    int64  `json:"endtime"`
		Status     string `json:"status"`
	}
	week := now.Add(-7 * 24 * time.Hour).Unix()
	ok, err := c.optional(ctx, "/nodes/localhost/tasks", url.Values{"errors": {"true"}, "since": {strconv.FormatInt(week, 10)}, "limit": {"50"}}, &tasks)
	if err != nil {
		return Overview{}, err
	}
	if !ok {
		overview.Unread = append(overview.Unread, "tasks")
	}
	for _, t := range tasks {
		// Still running, or done with warnings only.
		if t.EndTime == 0 || worked(t.Status) {
			continue
		}
		overview.FailedTasks = append(overview.FailedTasks, Task{UPID: proxmox.Clean(t.UPID), Kind: proxmox.Clean(t.WorkerType),
			Subject: proxmox.Clean(t.WorkerID), User: proxmox.Clean(t.User), StartedAt: t.StartTime, EndedAt: t.EndTime, Status: proxmox.Clean(t.Status)})
	}
	slices.SortStableFunc(overview.FailedTasks, func(a, b Task) int { return int(b.EndedAt - a.EndedAt) })

	overview.Findings = findings(overview, jobsRead, now)
	return overview, nil
}

// findings says what in an overview a person should look at.
func findings(o Overview, jobsRead bool, now time.Time) []Finding {
	list := []Finding{}
	add := func(level, store, text string) {
		list = append(list, Finding{Level: level, Text: text, Datastore: store})
	}
	for _, d := range o.Datastores {
		if d.Problem != "" {
			add(attention, d.Name, fmt.Sprintf("The server can't read datastore %s: %s", d.Name, d.Problem))
			continue
		}
		if d.Maintenance != "" {
			add(info, d.Name, fmt.Sprintf("Datastore %s is in maintenance mode (%s).", d.Name, d.Maintenance))
		}
		if d.Total > 0 {
			part := float64(d.Used) / float64(d.Total)
			days := (d.FullAt - now.Unix()) / 86400
			switch {
			case part >= nearlyFull:
				add(attention, d.Name, fmt.Sprintf("Datastore %s is %d%% full.", d.Name, int(part*100)))
			case d.FullAt > 0 && days < 30:
				add(info, d.Name, fmt.Sprintf("At the current rate, datastore %s will be full in about %s.", d.Name, daysText(days)))
			}
		}
		if d.GC != nil {
			if d.GC.BadChunks > 0 {
				add(attention, d.Name, fmt.Sprintf("Datastore %s has %d damaged %s. Backups that use them can't be restored in full.",
					d.Name, d.GC.BadChunks, plural(d.GC.BadChunks, "chunk", "chunks")))
			}
			if d.GC.scheduleKnown && d.GC.Schedule == "" {
				add(info, d.Name, fmt.Sprintf("Garbage collection isn't scheduled for %s, so the space of pruned backups is only freed when someone runs it.", d.Name))
			}
			if d.GC.Failed {
				add(attention, d.Name, fmt.Sprintf("The last garbage collection of %s failed: %s", d.Name, d.GC.LastState))
			}
		}
		verifies := false
		for _, job := range d.VerifyJobs {
			if job.Failed {
				add(attention, d.Name, fmt.Sprintf("Verification job %s of %s failed: %s", job.ID, d.Name, job.LastState))
			}
			verifies = verifies || job.Schedule != "" && !job.Disabled
		}
		for _, job := range d.PruneJobs {
			if job.Failed {
				add(attention, d.Name, fmt.Sprintf("Prune job %s of %s failed: %s", job.ID, d.Name, job.LastState))
			}
		}
		if jobsRead && !verifies {
			add(info, d.Name, fmt.Sprintf("Nothing verifies the backups in %s on a schedule. You can add a verification job in Proxmox Backup Server.", d.Name))
		}
	}
	// The tasks that failed are listed in full on the page. Here: how many
	// were backups in the last day, because those leave a guest unprotected.
	day, backups := now.Add(-24*time.Hour).Unix(), int64(0)
	for _, task := range o.FailedTasks {
		if task.Kind == "backup" && task.EndedAt >= day {
			backups++
		}
	}
	if backups > 0 {
		add(attention, "", fmt.Sprintf("%d %s failed in the last 24 hours.", backups, plural(backups, "backup", "backups")))
	}
	slices.SortStableFunc(list, func(a, b Finding) int {
		return strings.Compare(a.Level, b.Level) // "attention" sorts before "info"
	})
	return list
}

func plural(count int64, one, many string) string {
	if count == 1 {
		return one
	}
	return many
}

func daysText(days int64) string {
	if days < 1 {
		return "a day"
	}
	return fmt.Sprintf("%d %s", days, plural(days, "day", "days"))
}
