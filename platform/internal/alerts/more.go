package alerts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/overview"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

// More that a channel can be told about.
const (
	Guest       = "guest"       // a Proxmox guest stopped, and nobody stopped it
	Disk        = "disk"        // a disk or a Proxmox storage is nearly full
	Certificate = "certificate" // IBRAMENU's own HTTPS certificate is about to run out
	Version     = "version"     // a newer IBRAMENU has been released
	Summary     = "summary"     // the weekly summary
	SignIn      = "signin"      // someone is guessing the password of an account
	App         = "app"         // an app from the catalogue stopped answering
)

const (
	// guestGrace is how long a guest may be stopped before an alert is
	// sent, so that one that is started again right away says nothing.
	guestGrace = 2 * time.Minute
	// stopWindow is how far back a task counts as the reason for a stop.
	stopWindow = 15 * time.Minute
	// fullFrom is the part of a disk in use from which it is nearly full,
	// as on the Home page, and roomFrom the part below which it has room
	// again. The gap keeps a disk at the edge from alerting over and over.
	fullFrom = 0.90
	roomFrom = 0.85
	// appGrace is how long an app may be down before an alert, so that
	// one that restarts by itself says nothing.
	appGrace = 3 * time.Minute
	// appAsk is how long one server gets to say how its apps are doing.
	appAsk = 15 * time.Second
	// diskGrace is how long a disk must be nearly full before an alert.
	diskGrace = 5 * time.Minute
	// certSoon and certNow are how long before its end a certificate gets
	// its first and its second alert.
	certSoon = 14 * 24 * time.Hour
	certNow  = 3 * 24 * time.Hour
	// summaryLate is how long after its time a summary is still sent, for
	// an IBRAMENU that was off at the time.
	summaryLate = 24 * time.Hour
	// maxSummaryIssues is how many things a summary lists.
	maxSummaryIssues = 10
)

// stops are the tasks of Proxmox that stop a guest, or take it away, on
// someone's request.
var stops = map[string]bool{
	"qmstop": true, "qmshutdown": true, "qmreboot": true, "qmreset": true, "qmsuspend": true, "qmpause": true,
	"vzstop": true, "vzshutdown": true, "vzreboot": true, "vzsuspend": true,
	"qmigrate": true, "vzmigrate": true, "qmdestroy": true, "vzdestroy": true, "qmrestore": true, "vzrestore": true,
	"hastop": true, "hashutdown": true, "hamigrate": true,
	// A backup in stop mode stops the guest for a moment.
	"vzdump": true,
}

// nodeStops are the tasks that stop every guest of a node.
var nodeStops = map[string]bool{"stopall": true, "suspendall": true, "migrateall": true}

// Overview is where the weekly summary reads the state of everything.
type Overview interface {
	Read(ctx context.Context) (overview.Overview, error)
}

// Release is a newer IBRAMENU that has been released.
type Release struct{ Version, URL string }

// WatchCertificate lets the watcher ask when the HTTPS certificate of the
// web interface ends. own is false for the one that IBRAMENU makes and
// renews by itself.
func (s *Service) WatchCertificate(ask func() (notAfter time.Time, own bool)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.certificate = ask
}

// WatchVersion lets the watcher ask whether a newer IBRAMENU is out.
func (s *Service) WatchVersion(ask func() (Release, bool)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.newer = ask
}

// Summarise lets the watcher read the state of everything for the summary.
func (s *Service) Summarise(from Overview) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.overview = from
}

// alerted reports whether an alert was sent about a problem that is not
// over yet.
func (s *Service) alerted(ctx context.Context, key string) (bool, error) {
	var since int64
	err := s.db.QueryRowContext(ctx, "SELECT since FROM alert_states WHERE key = ?", key).Scan(&since)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func kindWord(guest proxmox.Guest) string {
	if guest.Kind == "container" {
		return "container"
	}
	return "virtual machine"
}

func guestName(guest proxmox.Guest) string {
	if guest.Name != "" {
		return fmt.Sprintf("%s (%d)", guest.Name, guest.ID)
	}
	return fmt.Sprint(guest.ID)
}

// lookGuests raises an alert for a guest that was running and is stopped
// now, unless Proxmox knows of a task that stopped it.
func (s *Service) lookGuests(ctx context.Context, id int64, server string, inventory *proxmox.Inventory) error {
	if len(inventory.Nodes) == 0 {
		return nil // the inventory could not be read, so nothing is known
	}
	prefix := fmt.Sprintf("guest:%d:", id)
	// What Proxmox was asked to do. Read at most once per look, and only
	// when a guest stopped.
	var tasks []proxmox.Task
	var tasksErr error
	asked := false
	onRequest := func(guest proxmox.Guest) (bool, error) {
		if !asked {
			asked = true
			tasks, tasksErr = s.proxmox.Tasks(ctx, id)
		}
		if tasksErr != nil {
			return false, tasksErr
		}
		from := s.now().Add(-stopWindow).Unix()
		// A shutdown from the Linux server's tile goes through the agent
		// inside the guest, and Proxmox has no task for it. The Linux
		// server that a guest is has one of its hardware addresses.
		if s.linux != nil {
			servers, err := s.linux.List(ctx)
			if err != nil {
				return false, err
			}
			var macs []string
			if slices.ContainsFunc(servers, func(host hosts.Host) bool { return host.Facts != nil && len(host.Facts.MACs) > 0 }) {
				macs = s.proxmox.GuestMACs(ctx, id, inventory.Guests, false)[guest.ID]
			}
			for _, host := range servers {
				if host.Facts == nil || !slices.ContainsFunc(macs, func(mac string) bool { return slices.Contains(host.Facts.MACs, mac) }) {
					continue
				}
				var asked bool
				if err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM linux_jobs WHERE host_id = ? AND action IN (?, ?) AND started_at >= ?)",
					host.ID, hosts.ShutDown, hosts.Reboot, from).Scan(&asked); err != nil {
					return false, err
				}
				if asked {
					return true, nil
				}
			}
		}
		for _, task := range tasks {
			if task.EndedAt != 0 && task.EndedAt < from {
				continue
			}
			if stops[task.Type] && task.GuestID == guest.ID || nodeStops[task.Type] && task.Node == guest.Node {
				return true, nil
			}
		}
		return false, nil
	}
	exists := map[string]bool{}
	for _, guest := range inventory.Guests {
		if guest.Template {
			continue
		}
		key := prefix + fmt.Sprint(guest.ID)
		exists[key] = true
		known, err := s.alerted(ctx, key)
		if err != nil {
			return err
		}
		s.mu.Lock()
		wasRunning := s.running[key]
		switch guest.Status {
		case "running":
			s.running[key] = true
			delete(s.failing, key)
		case "stopped":
			delete(s.running, key)
		}
		s.mu.Unlock()
		if guest.Status == "stopped" && wasRunning {
			deliberate, err := onRequest(guest)
			if err != nil {
				// Without the list of tasks, a guest that someone stopped
				// can't be told from one that stopped by itself.
				if !proxmox.ForPerson(err) && ctx.Err() == nil {
					slog.Warn("the tasks of a Proxmox server could not be read", "server", server, "error", err)
				}
				continue
			}
			if !deliberate {
				s.firstSeen(key, true)
			}
		}
		s.mu.Lock()
		since, suspect := s.failing[key]
		s.mu.Unlock()
		bad := guest.Status != "running" && (suspect || known)
		if !suspect {
			since = s.now()
		}
		err = s.settle(ctx, key, bad, since, guestGrace, func() Event {
			return Event{Kind: Guest, Level: Problem, Title: guestName(guest) + " stopped by itself", Lines: []string{
				fmt.Sprintf("It's a %s on node %s of %s.", kindWord(guest), guest.Node, server),
				"Nobody stopped it from IBRAMENU or Proxmox. It may have crashed, run out of memory or been shut down from inside.",
			}}
		}, func(lasted time.Duration) Event {
			return Event{Kind: Guest, Level: Recovered, Title: guestName(guest) + " is running again",
				Lines: []string{"It was stopped for " + about(lasted) + "."}}
		})
		if err != nil {
			return err
		}
	}
	s.mu.Lock()
	for key := range s.running {
		if strings.HasPrefix(key, prefix) && !exists[key] {
			delete(s.running, key)
			delete(s.failing, key)
		}
	}
	s.mu.Unlock()
	return s.forget(ctx, prefix, func(key string) bool { return exists[key] })
}

// lookApps raises an alert for an app from the catalogue that worked and
// doesn't now: a container of it stopped, or it no longer answers where its
// recipe says. An app that someone just changed, stopped or removed from
// IBRAMENU says nothing, and neither does one on a server that is away.
func (s *Service) lookApps(ctx context.Context) error {
	list, err := s.linux.List(ctx)
	if err != nil {
		return err
	}
	type answer struct {
		apps []hosts.AppHealth
		err  error
	}
	answers := make([]answer, len(list))
	var wait sync.WaitGroup
	for i, host := range list {
		if !host.Connected || host.TwoMachines || host.Limits == nil || host.Limits.Docker != "read-only" && host.Limits.Docker != "manage" {
			answers[i].err = errors.New("not asked")
			continue
		}
		wait.Add(1)
		go func() {
			defer wait.Done()
			ctx, cancel := context.WithTimeout(ctx, appAsk)
			defer cancel()
			answers[i].apps, answers[i].err = s.linux.AppsLook(ctx, host.ID)
		}()
	}
	wait.Wait()
	exists := map[string]bool{}
	for i, host := range list {
		prefix := fmt.Sprintf("app:%d:", host.ID)
		if answers[i].err != nil {
			// Nothing is known, so nothing is said and nothing forgotten.
			rows, err := s.db.QueryContext(ctx, "SELECT key FROM alert_states WHERE key LIKE ?", prefix+"%")
			if err != nil {
				return err
			}
			for rows.Next() {
				var key string
				if err := rows.Scan(&key); err != nil {
					rows.Close()
					return err
				}
				exists[key] = true
			}
			if err := rows.Close(); err != nil {
				return err
			}
			continue
		}
		// A change from IBRAMENU explains an app that is down: installing,
		// updating and stopping all do that, and each reports for itself.
		var changed bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM linux_jobs WHERE host_id = ? AND started_at >= ?
			AND (state IN ('queued', 'running') OR action LIKE 'app-%' OR action LIKE 'docker-%' OR action IN (?, ?)))`,
			host.ID, s.now().Add(-stopWindow).Unix(), hosts.Reboot, hosts.ShutDown).Scan(&changed); err != nil {
			return err
		}
		for _, app := range answers[i].apps {
			key := prefix + app.ID
			exists[key] = true
			known, err := s.alerted(ctx, key)
			if err != nil {
				return err
			}
			s.mu.Lock()
			wasWell := s.working[key]
			if app.Well {
				s.working[key] = true
				delete(s.failing, key)
			} else {
				delete(s.working, key)
			}
			s.mu.Unlock()
			if !app.Well && wasWell && !changed {
				s.firstSeen(key, true)
			}
			s.mu.Lock()
			since, suspect := s.failing[key]
			s.mu.Unlock()
			if !suspect {
				since = s.now()
			}
			err = s.settle(ctx, key, !app.Well && (suspect || known), since, appGrace, func() Event {
				return Event{Kind: App, Level: Problem, Title: fmt.Sprintf("%s on %s stopped working", app.Name, host.Name), Lines: []string{
					app.Problem, "Nobody changed it from IBRAMENU. Its containers and their logs are on the Linux servers page, under Docker."}}
			}, func(lasted time.Duration) Event {
				return Event{Kind: App, Level: Recovered, Title: fmt.Sprintf("%s on %s works again", app.Name, host.Name),
					Lines: []string{"It was down for " + about(lasted) + "."}}
			})
			if err != nil {
				return err
			}
		}
	}
	s.mu.Lock()
	for key := range s.working {
		if strings.HasPrefix(key, "app:") && !exists[key] {
			delete(s.working, key)
			delete(s.failing, key)
		}
	}
	s.mu.Unlock()
	return s.forget(ctx, "app:", func(key string) bool { return exists[key] })
}

func gigabytes(bytes int64) string {
	return fmt.Sprintf("%.1f GB", float64(bytes)/(1<<30))
}

// lookDisk raises an alert for one disk or storage that is nearly full,
// and another when it has room again.
func (s *Service) lookDisk(ctx context.Context, key, name string, used, total int64, lines ...string) error {
	part := min(float64(used)/float64(total), 1)
	known, err := s.alerted(ctx, key)
	if err != nil {
		return err
	}
	full := part >= fullFrom || known && part >= roomFrom
	return s.settle(ctx, key, full, s.firstSeen(key, full), diskGrace, func() Event {
		return Event{Kind: Disk, Level: Problem, Title: fmt.Sprintf("%s is %d%% full", name, int(part*100)),
			Lines: append([]string{fmt.Sprintf("%s of %s are free.", gigabytes(total-used), gigabytes(total))}, lines...)}
	}, func(time.Duration) Event {
		return Event{Kind: Disk, Level: Recovered, Title: name + " has room again",
			Lines: []string{fmt.Sprintf("It's %d%% full now, with %s free.", int(part*100), gigabytes(total-used))}}
	})
}

// lookFiles raises an alert for a file system that has almost no file
// entries left, which stops new files however much space is free.
func (s *Service) lookFiles(ctx context.Context, key, name string, d ops.Disk) error {
	part := min(float64(d.FilesUsed)/float64(d.Files), 1)
	known, err := s.alerted(ctx, key)
	if err != nil {
		return err
	}
	full := part >= fullFrom || known && part >= roomFrom
	return s.settle(ctx, key, full, s.firstSeen(key, full), diskGrace, func() Event {
		return Event{Kind: Disk, Level: Problem, Title: fmt.Sprintf("%s has room for only %d more files", name, d.Files-d.FilesUsed),
			Lines: []string{fmt.Sprintf("%d%% of its file entries are in use. New files fail when they run out, even with space free. Many small files, such as old logs or caches, use them up.", int(part*100))}}
	}, func(time.Duration) Event {
		return Event{Kind: Disk, Level: Recovered, Title: name + " has room for files again",
			Lines: []string{fmt.Sprintf("%d%% of its file entries are in use now.", int(part*100))}}
	})
}

func (s *Service) lookLinuxDisks(ctx context.Context) error {
	list, err := s.linux.List(ctx)
	if err != nil {
		return err
	}
	exists := map[string]bool{}
	for _, host := range list {
		key := fmt.Sprintf("disk:linux:%d", host.ID)
		exists[key] = true
		// A server that is away says nothing new about its disk.
		if !host.Connected || host.Facts == nil || host.Facts.DiskTotal <= 0 {
			continue
		}
		if err := s.lookDisk(ctx, key, "The disk of "+host.Name, host.Facts.DiskUsed, host.Facts.DiskTotal,
			"This is its root file system. Updates, Docker and logs stop working when it's full."); err != nil {
			return err
		}
		// Its other file systems, and each one's room for files: a disk
		// with space left can still refuse every new file.
		for _, d := range host.Facts.Disks {
			if d.Mount != "/" && d.Total > 0 {
				other := fmt.Sprintf("%s:%s", key, d.Mount)
				exists[other] = true
				if err := s.lookDisk(ctx, other, fmt.Sprintf("The disk at %s of %s", d.Mount, host.Name), d.Used, d.Total,
					"Whatever keeps its files there stops working when it's full."); err != nil {
					return err
				}
			}
			if d.Files > 0 {
				files := fmt.Sprintf("%s:%s:files", key, d.Mount)
				exists[files] = true
				if err := s.lookFiles(ctx, files, fmt.Sprintf("The disk at %s of %s", d.Mount, host.Name), d); err != nil {
					return err
				}
			}
		}
	}
	return s.forget(ctx, "disk:linux:", func(key string) bool { return exists[key] })
}

func (s *Service) lookStorage(ctx context.Context, id int64, server string, inventory *proxmox.Inventory) error {
	if len(inventory.Nodes) == 0 {
		return nil
	}
	prefix := fmt.Sprintf("storage:%d:", id)
	exists := map[string]bool{}
	for _, place := range inventory.Storage {
		key := prefix + place.Node + "/" + place.Name
		exists[key] = true
		if !place.Active || place.Total <= 0 {
			continue
		}
		name := "Storage " + place.Name
		if place.Node != "" {
			name += " on " + place.Node
		}
		if err := s.lookDisk(ctx, key, name, place.Used, place.Total, "It belongs to "+server+". Backups and new disks fail when it's full."); err != nil {
			return err
		}
	}
	return s.forget(ctx, prefix, func(key string) bool { return exists[key] })
}

// zone is the time zone that people chose for the summary, or UTC.
func (s *Service) zone(ctx context.Context) *time.Location {
	if saved, err := s.Settings(ctx); err == nil && saved.Zone != "" {
		if zone, err := time.LoadLocation(saved.Zone); err == nil {
			return zone
		}
	}
	return time.UTC
}

// lookCertificate raises an alert when the owner's own HTTPS certificate
// ends within two weeks, again within three days, and when it has ended.
func (s *Service) lookCertificate(ctx context.Context) error {
	s.mu.Lock()
	ask := s.certificate
	s.mu.Unlock()
	if ask == nil {
		return nil
	}
	notAfter, own := ask()
	if !own || notAfter.IsZero() {
		// The one that IBRAMENU makes is renewed without anyone's help.
		return s.forget(ctx, "cert:web:", func(string) bool { return false })
	}
	left := notAfter.Sub(s.now())
	stage := ""
	switch {
	case left <= 0:
		stage = "ended"
	case left <= certNow:
		stage = "now"
	case left <= certSoon:
		stage = "soon"
	}
	prefix := fmt.Sprintf("cert:web:%d:", notAfter.Unix())
	// What is remembered about a certificate that was replaced.
	var old int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM alert_states WHERE key LIKE 'cert:web:%' AND key NOT LIKE ?", prefix+"%").Scan(&old); err != nil {
		return err
	}
	if old > 0 {
		if err := s.forget(ctx, "cert:web:", func(key string) bool { return strings.HasPrefix(key, prefix) }); err != nil {
			return err
		}
		if stage == "" {
			s.Raise(ctx, Event{Kind: Certificate, Level: Recovered, Title: "IBRAMENU's HTTPS certificate was replaced",
				Lines: []string{"The new one is valid until " + notAfter.In(s.zone(ctx)).Format("2 January 2006") + "."}})
		}
	}
	if stage == "" {
		return nil
	}
	if known, err := s.alerted(ctx, prefix+stage); err != nil || known {
		return err
	}
	if _, err := s.db.ExecContext(ctx, "INSERT INTO alert_states (key, since) VALUES (?, ?)", prefix+stage, s.now().Unix()); err != nil {
		return err
	}
	until := notAfter.In(s.zone(ctx)).Format("2 January 2006 at 15:04")
	replace := "Replace the files that IBRAMENU_HTTPS_CERT and IBRAMENU_HTTPS_KEY name. IBRAMENU picks up the new ones within a minute, without a restart."
	if stage == "ended" {
		s.Raise(ctx, Event{Kind: Certificate, Level: Problem, Title: "IBRAMENU's HTTPS certificate has run out",
			Lines: []string{"It was valid until " + until + ". Browsers now warn before they open IBRAMENU.", replace}})
		return nil
	}
	days := int(left.Round(24*time.Hour).Hours() / 24)
	when := fmt.Sprintf("in %d days", days)
	if days <= 1 {
		when = "within a day"
	}
	s.Raise(ctx, Event{Kind: Certificate, Level: Problem, Title: "IBRAMENU's HTTPS certificate runs out " + when,
		Lines: []string{"It's valid until " + until + ". After that, browsers warn before they open IBRAMENU.", replace}})
	return nil
}

// lookVersion tells people once about each newer IBRAMENU.
func (s *Service) lookVersion(ctx context.Context) error {
	s.mu.Lock()
	ask := s.newer
	s.mu.Unlock()
	if ask == nil {
		return nil
	}
	release, found := ask()
	if !found {
		return nil
	}
	key := "version:" + release.Version
	if known, err := s.alerted(ctx, key); err != nil || known {
		return err
	}
	if err := s.forget(ctx, "version:", func(string) bool { return false }); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, "INSERT INTO alert_states (key, since) VALUES (?, ?)", key, s.now().Unix()); err != nil {
		return err
	}
	s.Raise(ctx, Event{Kind: Version, Level: Notice, Title: "IBRAMENU " + release.Version + " is available",
		Lines: []string{"What's new: " + release.URL, "Back up IBRAMENU before you update."}})
	return nil
}

// summaryDue returns the latest moment at which a summary was due.
func summaryDue(saved Settings, now time.Time) time.Time {
	zone := time.UTC
	if saved.Zone != "" {
		if found, err := time.LoadLocation(saved.Zone); err == nil {
			zone = found
		}
	}
	minute, _ := minuteOf(saved.SummaryTime)
	local := now.In(zone)
	for back := 0; back <= 7; back++ {
		day := time.Date(local.Year(), local.Month(), local.Day()-back, minute/60, minute%60, 0, 0, zone)
		if int(day.Weekday()) == saved.SummaryDay && !day.After(now) {
			return day
		}
	}
	return time.Time{}
}

// lookSummary sends the weekly summary when its time has come.
func (s *Service) lookSummary(ctx context.Context) error {
	saved, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	due := summaryDue(saved, s.now())
	var last int64
	err = s.db.QueryRowContext(ctx, "SELECT since FROM alert_states WHERE key = 'summary'").Scan(&last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if due.IsZero() || last >= due.Unix() || s.now().Sub(due) > summaryLate {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, "INSERT INTO alert_states (key, since) VALUES ('summary', ?) ON CONFLICT (key) DO UPDATE SET since = excluded.since", s.now().Unix()); err != nil {
		return err
	}
	return s.sendSummary(ctx)
}

// ErrNoSummary says that no channel wants the weekly summary.
var ErrNoSummary = Invalid{"No place gets the weekly summary yet. Tick “The weekly summary” for one of them first."}

// SummaryNow sends a summary now, to the channels that want it.
func (s *Service) SummaryNow(ctx context.Context, user string) error {
	wanted, err := s.wanted(ctx)
	if err != nil {
		return err
	}
	if !wanted[Summary] {
		return ErrNoSummary
	}
	if err := s.sendSummary(ctx); err != nil {
		return err
	}
	s.audit(ctx, user, "send summary now", "IBRAMENU", "ok")
	return nil
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func (s *Service) sendSummary(ctx context.Context) error {
	s.mu.Lock()
	from := s.overview
	s.mu.Unlock()
	if from == nil {
		return nil
	}
	state, err := from.Read(ctx)
	if err != nil {
		return err
	}
	var issues, facts []string
	attention := 0
	add := func(name string, list []overview.Issue) {
		for _, issue := range list {
			if issue.Level != overview.Attention {
				continue
			}
			if attention++; attention <= maxSummaryIssues {
				issues = append(issues, name+": "+issue.Text)
			}
		}
	}
	connected, updates, security, pending := 0, 0, 0, 0
	for _, server := range state.Linux {
		add(server.Name, server.Issues)
		if server.Connected {
			connected++
		}
		if server.Updates != nil && *server.Updates > 0 {
			updates += *server.Updates
			pending++
			if server.Security != nil {
				security += *server.Security
			}
		}
	}
	if n := len(state.Linux); n > 0 && connected == n {
		facts = append(facts, fmt.Sprintf("Linux servers: all %d connected.", n))
		if n == 1 {
			facts[len(facts)-1] = "Linux servers: 1, connected."
		}
	} else if n > 0 {
		facts = append(facts, fmt.Sprintf("Linux servers: %d of %d connected.", connected, n))
	}
	if updates > 0 {
		line := fmt.Sprintf("Pending updates: %d on %s", updates, count(pending, "server", "servers"))
		if security > 0 {
			line += fmt.Sprintf(", %d of them security updates", security)
		}
		facts = append(facts, line+".")
	} else if len(state.Linux) > 0 {
		facts = append(facts, "Pending updates: none.")
	}
	for _, server := range state.Proxmox {
		add(server.Name, server.Issues)
		if !server.Reachable {
			continue
		}
		line := fmt.Sprintf("Proxmox %s: %d of %s running", server.Name, server.GuestsRunning, count(server.Guests, "guest", "guests"))
		if server.Nodes > 1 {
			line += fmt.Sprintf(", %d of %d nodes online", server.NodesOnline, server.Nodes)
		}
		facts = append(facts, line+".")
		if server.LastBackup > 0 {
			facts = append(facts, "Latest backup that worked: "+time.Unix(server.LastBackup, 0).In(s.zone(ctx)).Format("Monday 2 January at 15:04")+".")
		}
	}
	if attention > maxSummaryIssues {
		issues = append(issues, fmt.Sprintf("And %d more.", attention-maxSummaryIssues))
	}
	var problems, over int
	week := s.now().Add(-7 * 24 * time.Hour).Unix()
	if err := s.db.QueryRowContext(ctx, `SELECT coalesce(sum(level = 'problem'), 0), coalesce(sum(level = 'recovered'), 0) FROM alerts
		WHERE at > ? AND kind <> ?`, week, Summary).Scan(&problems, &over); err != nil {
		return err
	}
	switch {
	case problems == 0:
		facts = append(facts, "Alerts in the last 7 days: none.")
	default:
		facts = append(facts, fmt.Sprintf("Alerts in the last 7 days: %s, %d resolved.", count(problems, "problem", "problems"), over))
	}
	e := Event{Kind: Summary, Level: Notice, Lines: append(issues, facts...)}
	switch {
	case len(state.Linux)+len(state.Proxmox) == 0:
		e.Title = "Weekly summary: nothing is connected yet"
	case attention == 0:
		e.Title = "Weekly summary: everything looks fine"
	case attention == 1:
		e.Title = "Weekly summary: 1 thing needs attention"
	default:
		e.Title = fmt.Sprintf("Weekly summary: %d things need attention", attention)
	}
	s.Raise(ctx, e)
	return nil
}
