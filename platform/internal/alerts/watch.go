package alerts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

const (
	// lookEvery is how often the watcher looks at the servers.
	lookEvery = time.Minute
	// linuxGrace is how long a Linux server may be silent before an alert
	// is sent. A reboot after updates is over well before that.
	linuxGrace = 5 * time.Minute
	// proxmoxGrace is the same for a Proxmox server and for its nodes.
	proxmoxGrace = 3 * time.Minute
	// maxBackupAlerts is how many failed backups of one Proxmox server get
	// an alert of their own in one look. The rest are counted in one more.
	maxBackupAlerts = 5
)

// LinuxServers is what the watcher needs from the Linux servers.
type LinuxServers interface {
	List(ctx context.Context) ([]hosts.Host, error)
	AppsLook(ctx context.Context, id int64) ([]hosts.AppHealth, error)
}

// ProxmoxServers is what the watcher needs from the Proxmox connections.
// It only reads.
type ProxmoxServers interface {
	List(ctx context.Context) ([]proxmox.Connection, error)
	Inventory(ctx context.Context, id int64) (proxmox.Inventory, error)
	BackupTasks(ctx context.Context, id int64) ([]proxmox.BackupTask, error)
	Tasks(ctx context.Context, id int64) ([]proxmox.Task, error)
	GuestMACs(ctx context.Context, id int64, guests []proxmox.Guest, fresh bool) map[int][]string
}

// Watch sends the alerts that wait, and looks at the servers once a minute,
// until ctx ends.
func (s *Service) Watch(ctx context.Context, linux LinuxServers, servers ProxmoxServers) {
	s.linux, s.proxmox, s.started = linux, servers, s.now()
	send := time.NewTicker(sendEvery)
	defer send.Stop()
	look := time.NewTicker(lookEvery)
	defer look.Stop()
	for {
		s.SendPending(ctx)
		select {
		case <-ctx.Done():
			return
		case <-look.C:
			s.Look(ctx)
		case <-send.C:
		case <-s.nudge:
		}
	}
}

// wanted returns the kinds of event that some channel that is on wants.
func (s *Service) wanted(ctx context.Context) (map[string]bool, error) {
	channels, err := s.channels(ctx)
	if err != nil {
		return nil, err
	}
	kinds := map[string]bool{}
	for _, c := range channels {
		for _, kind := range c.Events {
			if c.Enabled {
				kinds[kind] = true
			}
		}
	}
	return kinds, nil
}

// Look checks whether the servers answer, whether a backup failed, a guest
// stopped or a disk filled up, and whether the summary is due, and raises
// an alert for what is new. It asks nothing that no channel wants.
func (s *Service) Look(ctx context.Context) {
	wanted, err := s.wanted(ctx)
	if err == nil && wanted[Linux] {
		err = s.lookLinux(ctx)
	}
	if err == nil && wanted[Disk] {
		err = s.lookLinuxDisks(ctx)
	}
	if err == nil && (wanted[Proxmox] || wanted[Backup] || wanted[Guest] || wanted[Disk]) {
		err = s.lookProxmox(ctx, wanted)
	}
	if err == nil && !wanted[Guest] {
		// A guest that stops while nobody listens is not sent later.
		s.mu.Lock()
		clear(s.running)
		s.mu.Unlock()
	}
	if err == nil && wanted[App] {
		err = s.lookApps(ctx)
	} else if err == nil {
		// An app that stops while nobody listens is not sent later.
		s.mu.Lock()
		clear(s.working)
		s.mu.Unlock()
	}
	if err == nil && wanted[Certificate] {
		err = s.lookCertificate(ctx)
	}
	if err == nil && wanted[Version] {
		err = s.lookVersion(ctx)
	}
	if err == nil && wanted[Summary] {
		err = s.lookSummary(ctx)
	}
	if err == nil && !wanted[Backup] {
		// Backups that fail while nobody listens are not sent later.
		_, err = s.db.ExecContext(ctx, "DELETE FROM alert_states WHERE key LIKE 'tasks:%'")
	}
	if err != nil && ctx.Err() == nil {
		slog.Error("the watcher for alerts could not look", "error", err)
	}
}

// firstSeen remembers when a problem was first seen, and forgets it when
// the problem is over.
func (s *Service) firstSeen(key string, bad bool) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !bad {
		delete(s.failing, key)
		return time.Time{}
	}
	if _, known := s.failing[key]; !known {
		s.failing[key] = s.now()
	}
	return s.failing[key]
}

// settle raises an alert when a problem has lasted longer than grace, once,
// and another when a problem that was alerted about is over.
func (s *Service) settle(ctx context.Context, key string, bad bool, since time.Time, grace time.Duration, problem func() Event, over func(lasted time.Duration) Event) error {
	var alerted int64
	err := s.db.QueryRowContext(ctx, "SELECT since FROM alert_states WHERE key = ?", key).Scan(&alerted)
	known := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	switch {
	case bad && !known && s.now().Sub(since) >= grace:
		if _, err := s.db.ExecContext(ctx, "INSERT INTO alert_states (key, since) VALUES (?, ?)", key, since.Unix()); err != nil {
			return err
		}
		s.Raise(ctx, problem())
	case !bad && known:
		if _, err := s.db.ExecContext(ctx, "DELETE FROM alert_states WHERE key = ?", key); err != nil {
			return err
		}
		s.Raise(ctx, over(s.now().Sub(time.Unix(alerted, 0))))
	}
	return nil
}

// forget removes what is remembered under a prefix about things that no
// longer exist, without an alert.
func (s *Service) forget(ctx context.Context, prefix string, exists func(key string) bool) error {
	rows, err := s.db.QueryContext(ctx, "SELECT key FROM alert_states WHERE key LIKE ?", prefix+"%")
	if err != nil {
		return err
	}
	var gone []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			rows.Close()
			return err
		}
		if !exists(key) {
			gone = append(gone, key)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, key := range gone {
		if _, err := s.db.ExecContext(ctx, "DELETE FROM alert_states WHERE key = ?", key); err != nil {
			return err
		}
	}
	return nil
}

// about says a length of time in words, such as "about 12 minutes".
func about(d time.Duration) string {
	plural := func(n int, one string) string {
		if n == 1 {
			return "about 1 " + one
		}
		return fmt.Sprintf("about %d %ss", n, one)
	}
	switch {
	case d < 90*time.Second:
		return "about a minute"
	case d < 90*time.Minute:
		return plural(int(d.Round(time.Minute).Minutes()), "minute")
	case d < 36*time.Hour:
		return plural(int(d.Round(time.Hour).Hours()), "hour")
	}
	return plural(int(d.Round(24*time.Hour).Hours()/24), "day")
}

func (s *Service) lookLinux(ctx context.Context) error {
	list, err := s.linux.List(ctx)
	if err != nil {
		return err
	}
	exists := map[string]bool{}
	for _, host := range list {
		key := fmt.Sprintf("linux:%d", host.ID)
		exists[key] = true
		// IBRAMENU cannot know what happened while it was not running
		// itself, so the silence counts from its own start at the earliest.
		since := time.Unix(host.LastSeen, 0)
		if since.Before(s.started) {
			since = s.started
		}
		err := s.settle(ctx, key, !host.Connected, since, linuxGrace, func() Event {
			lines := []string{"Its agent hasn't connected to IBRAMENU for " + about(s.now().Sub(since)) + "."}
			if host.LastSeen == 0 {
				lines = []string{"Its agent has never connected to IBRAMENU."}
			}
			return Event{Kind: Linux, Level: Problem, Title: host.Name + " isn't responding",
				Lines: append(lines, "The server may be off, or it can't reach IBRAMENU. Until the agent connects again, it can't be checked or managed.")}
		}, func(lasted time.Duration) Event {
			return Event{Kind: Linux, Level: Recovered, Title: host.Name + " is responding again",
				Lines: []string{"It was unreachable for " + about(lasted) + "."}}
		})
		if err != nil {
			return err
		}
	}
	return s.forget(ctx, "linux:", func(key string) bool { return exists[key] })
}

// shown is a Proxmox server's address as a person would type it.
func shown(address string) string { return strings.TrimPrefix(address, "https://") }

func (s *Service) lookProxmox(ctx context.Context, wanted map[string]bool) error {
	availability, backups := wanted[Proxmox], wanted[Backup]
	connections, err := s.proxmox.List(ctx)
	if err != nil {
		return err
	}
	ids := map[string]bool{}
	for _, c := range connections {
		ids[strconv.FormatInt(c.ID, 10)] = true
		name := shown(c.Address)
		key := fmt.Sprintf("proxmox:%d", c.ID)
		down := c.Problem != ""
		if availability {
			err := s.settle(ctx, key, down, s.firstSeen(key, down), proxmoxGrace, func() Event {
				return Event{Kind: Proxmox, Level: Problem, Title: "Proxmox server " + name + " isn't responding", Lines: []string{c.Problem}}
			}, func(lasted time.Duration) Event {
				return Event{Kind: Proxmox, Level: Recovered, Title: "Proxmox server " + name + " is responding again",
					Lines: []string{"It was unreachable for " + about(lasted) + "."}}
			})
			if err != nil {
				return err
			}
		}
		if down || ctx.Err() != nil {
			continue
		}
		// What its nodes and guests are called. Read at most once per look.
		var inventory *proxmox.Inventory
		read := func() *proxmox.Inventory {
			if inventory == nil {
				inventory = &proxmox.Inventory{}
				if got, err := s.proxmox.Inventory(ctx, c.ID); err == nil {
					inventory = &got
				}
			}
			return inventory
		}
		if availability {
			if err := s.lookNodes(ctx, c.ID, name, read().Nodes); err != nil {
				return err
			}
		}
		if backups {
			if err := s.lookBackups(ctx, c.ID, name, read); err != nil {
				return err
			}
		}
		if wanted[Guest] {
			if err := s.lookGuests(ctx, c.ID, name, read()); err != nil {
				return err
			}
		}
		if wanted[Disk] {
			if err := s.lookStorage(ctx, c.ID, name, read()); err != nil {
				return err
			}
		}
	}
	// Keys are "proxmox:ID", "proxmox:ID:node:NAME", "tasks:ID",
	// "guest:ID:NUMBER" and "storage:ID:NODE/NAME".
	connected := func(key string) bool {
		parts := strings.SplitN(key, ":", 3)
		return len(parts) > 1 && ids[parts[1]]
	}
	for _, prefix := range []string{"proxmox:", "guest:", "storage:"} {
		if err := s.forget(ctx, prefix, connected); err != nil {
			return err
		}
	}
	return s.forget(ctx, "tasks:", connected)
}

func (s *Service) lookNodes(ctx context.Context, id int64, server string, nodes []proxmox.Node) error {
	if len(nodes) == 0 {
		return nil // the inventory could not be read, so nothing is known
	}
	prefix := fmt.Sprintf("proxmox:%d:node:", id)
	exists := map[string]bool{}
	for _, node := range nodes {
		key := prefix + node.Name
		exists[key] = true
		err := s.settle(ctx, key, !node.Online, s.firstSeen(key, !node.Online), proxmoxGrace, func() Event {
			return Event{Kind: Proxmox, Level: Problem, Title: "Proxmox node " + node.Name + " is offline",
				Lines: []string{"It belongs to " + server + ". Guests on this node can't be reached or managed until it's back."}}
		}, func(lasted time.Duration) Event {
			return Event{Kind: Proxmox, Level: Recovered, Title: "Proxmox node " + node.Name + " is back online",
				Lines: []string{"It belongs to " + server + " and was offline for " + about(lasted) + "."}}
		})
		if err != nil {
			return err
		}
	}
	return s.forget(ctx, prefix, func(key string) bool { return exists[key] })
}

// lookBackups raises an alert for every backup that failed since the last look.
func (s *Service) lookBackups(ctx context.Context, id int64, server string, inventory func() *proxmox.Inventory) error {
	tasks, err := s.proxmox.BackupTasks(ctx, id)
	if err != nil {
		// The next look reads the same list again.
		if !proxmox.ForPerson(err) && ctx.Err() == nil {
			slog.Warn("the backups of a Proxmox server could not be read", "server", server, "error", err)
		}
		return nil
	}
	key := fmt.Sprintf("tasks:%d", id)
	var read int64
	err = s.db.QueryRowContext(ctx, "SELECT since FROM alert_states WHERE key = ?", key).Scan(&read)
	if errors.Is(err, sql.ErrNoRows) {
		// The first look: what failed before alerts were wanted is not news.
		_, err = s.db.ExecContext(ctx, "INSERT INTO alert_states (key, since) VALUES (?, ?)", key, s.now().Unix())
		return err
	}
	if err != nil {
		return err
	}
	newest, failed := read, 0
	for _, task := range tasks {
		if task.EndedAt <= read {
			continue
		}
		newest = max(newest, task.EndedAt)
		if !task.Failed {
			continue
		}
		if failed++; failed > maxBackupAlerts {
			continue
		}
		title := "A backup job failed on Proxmox node " + task.Node
		if task.GuestID != 0 {
			name := strconv.Itoa(task.GuestID)
			for _, guest := range inventory().Guests {
				if guest.ID == task.GuestID && guest.Name != "" {
					name = fmt.Sprintf("%s (%d)", guest.Name, guest.ID)
				}
			}
			title = "Backup of " + name + " failed"
		}
		s.Raise(ctx, Event{Kind: Backup, Level: Problem, Title: title, Lines: []string{
			"On node " + task.Node + " of " + server + ".",
			"Proxmox reported: " + task.Status,
			"The task log in Proxmox has the details.",
		}})
	}
	if failed > maxBackupAlerts {
		s.Raise(ctx, Event{Kind: Backup, Level: Problem, Title: fmt.Sprintf("%d more backups failed on %s", failed-maxBackupAlerts, server),
			Lines: []string{"The task log in Proxmox has the details."}})
	}
	if newest > read {
		_, err = s.db.ExecContext(ctx, "UPDATE alert_states SET since = ? WHERE key = ?", newest, key)
	}
	return err
}
