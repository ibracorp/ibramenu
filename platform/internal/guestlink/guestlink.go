// Package guestlink remembers which Proxmox guest a Linux server is.
//
// A server and a guest look like the same machine when they share the
// hardware address of a network interface. The server's agent reports its
// own addresses, so that alone is only the server's word: a server that was
// taken over could report a neighbour's address, and a snapshot, a backup
// or a shutdown meant for it would land on the neighbour.
//
// So the first match is saved, and from then on only the saved link counts.
// A server that starts to match another guest, or a guest that a second
// server claims, changes nothing until an administrator says yes.
package guestlink

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

// These errors are written for the person.
var (
	ErrNoMatch = errors.New("This server doesn't have a network hardware address of that guest right now, so they can't be linked. Check that both are running, then look again.")
	ErrAnswer  = errors.New("Answer yes or no.")
)

// ForPerson reports whether the text of an error is meant for the person.
func ForPerson(err error) bool { return errors.Is(err, ErrNoMatch) || errors.Is(err, ErrAnswer) }

// System is the name in the audit log for what IBRAMENU did by itself.
const System = "IBRAMENU"

// Service keeps the links in the database.
type Service struct {
	db  *sql.DB
	now func() time.Time
}

// New returns a Service.
func New(db *sql.DB) *Service { return &Service{db: db, now: time.Now} }

// View is what a look at the servers and guests found.
type View struct {
	// Guest is the guest that each server is, by the server's ID: a saved
	// link that still fits. Only these may be acted on.
	Guest map[int64]proxmox.GuestAddresses
	// Ask is what an administrator has to decide, by the server's ID.
	Ask map[int64]hosts.LinkQuestion
	// host is the reverse of Guest.
	host map[place]int64
}

// Host returns the server that a guest is, or false.
func (v View) Host(connection int64, guest int) (int64, bool) {
	id, ok := v.host[place{connection, guest}]
	return id, ok
}

type place struct {
	connection int64
	guest      int
}

type saved struct {
	place
	name string
}

func sharesMAC(host hosts.Host, macs []string) bool {
	return host.Facts != nil && slices.ContainsFunc(macs, func(mac string) bool { return slices.Contains(host.Facts.MACs, mac) })
}

func refOf(g proxmox.GuestAddresses) hosts.GuestRef {
	return hosts.GuestRef{ConnectionID: g.Connection, Node: g.Guest.Node, ID: g.Guest.ID, Kind: g.Guest.Kind, Name: g.Guest.Name}
}

// read returns the saved links and the matches that were refused.
func (s *Service) read(ctx context.Context) (linked map[int64]saved, refused map[int64][]place, err error) {
	rows, err := s.db.QueryContext(ctx, "SELECT host_id, connection_id, guest_id, guest_name, state FROM linux_guest_links")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	linked, refused = map[int64]saved{}, map[int64][]place{}
	for rows.Next() {
		var host int64
		var row saved
		var state string
		if err := rows.Scan(&host, &row.connection, &row.guest, &row.name, &state); err != nil {
			return nil, nil, err
		}
		if state == "linked" {
			linked[host] = row
		} else {
			refused[host] = append(refused[host], row.place)
		}
	}
	return linked, refused, rows.Err()
}

// Look works out which guest each server is. guests are the guests that
// Proxmox listed just now, with their hardware addresses: a guest that is
// not among them is not linked to anything in the answer, so a Proxmox
// server that doesn't answer leaves its guests out and changes nothing.
//
// The link of a server that matches exactly one guest which nothing else
// claims is saved here. So pass the guests of every Proxmox server: with
// fewer, a second match could be missed.
func (s *Service) Look(ctx context.Context, list []hosts.Host, guests []proxmox.GuestAddresses) (View, error) {
	view := View{Guest: map[int64]proxmox.GuestAddresses{}, Ask: map[int64]hosts.LinkQuestion{}, host: map[place]int64{}}
	linked, refused, err := s.read(ctx)
	if err != nil {
		return view, err
	}
	names := map[int64]string{}
	owner := map[place]int64{}
	for _, host := range list {
		names[host.ID] = host.Name
	}
	for host, row := range linked {
		owner[row.place] = host
	}
	// What each server matches now. A template never runs, so it is
	// nobody's machine.
	matches := map[int64][]proxmox.GuestAddresses{}
	claims := map[place]int{} // by servers without a saved link
	for _, host := range list {
		for _, g := range guests {
			if g.Guest.Template || !sharesMAC(host, g.MACs) {
				continue
			}
			matches[host.ID] = append(matches[host.ID], g)
			if _, has := linked[host.ID]; !has {
				claims[place{g.Connection, g.Guest.ID}]++
			}
		}
	}
	use := func(host int64, g proxmox.GuestAddresses) {
		view.Guest[host] = g
		view.host[place{g.Connection, g.Guest.ID}] = host
	}
	for _, host := range list {
		found := matches[host.ID]
		row, has := linked[host.ID]
		if has {
			if at := slices.IndexFunc(found, func(g proxmox.GuestAddresses) bool { return g.Connection == row.connection && g.Guest.ID == row.guest }); at >= 0 {
				// The saved link still fits. Whatever else the server
				// claims to be is ignored.
				use(host.ID, found[at])
				continue
			}
		}
		if !has && len(found) == 1 && len(refused[host.ID]) == 0 {
			g := found[0]
			at := place{g.Connection, g.Guest.ID}
			if _, taken := owner[at]; !taken && claims[at] == 1 {
				fresh, err := s.save(ctx, System, host, g, false)
				if err != nil {
					return view, err
				}
				if fresh {
					owner[at] = host.ID
					use(host.ID, g)
					continue
				}
			}
		}
		// Whatever is left needs a person. An offline server's addresses
		// are old news, and it can't be acted on anyway, so it doesn't ask.
		if !host.Connected {
			continue
		}
		question := hosts.LinkQuestion{}
		if has {
			question.Was = &hosts.GuestRef{ConnectionID: row.connection, ID: row.guest, Name: row.name}
		}
		for _, g := range found {
			at := place{g.Connection, g.Guest.ID}
			if slices.Contains(refused[host.ID], at) {
				continue
			}
			candidate := hosts.LinkCandidate{GuestRef: refOf(g)}
			if other, taken := owner[at]; taken && other != host.ID {
				candidate.Server = names[other]
				if candidate.Server == "" {
					candidate.Server = "another server"
				}
			}
			question.Candidates = append(question.Candidates, candidate)
		}
		if len(question.Candidates) > 0 {
			view.Ask[host.ID] = question
		}
	}
	return view, nil
}

// save writes a link. With replace it takes the place of the server's old
// link and of another server's link to the same guest. Without, it only
// saves where neither exists, and reports whether it did.
func (s *Service) save(ctx context.Context, user string, host hosts.Host, g proxmox.GuestAddresses, replace bool) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if replace {
		if _, err := tx.ExecContext(ctx, `DELETE FROM linux_guest_links WHERE state = 'linked' AND (host_id = ? OR connection_id = ? AND guest_id = ?)
			OR host_id = ? AND connection_id = ? AND guest_id = ?`, host.ID, g.Connection, g.Guest.ID, host.ID, g.Connection, g.Guest.ID); err != nil {
			return false, err
		}
	}
	done, err := tx.ExecContext(ctx, `INSERT INTO linux_guest_links (host_id, connection_id, guest_id, guest_name, state, at, user)
		VALUES (?, ?, ?, ?, 'linked', ?, ?) ON CONFLICT DO NOTHING`, host.ID, g.Connection, g.Guest.ID, g.Guest.Name, s.now().Unix(), user)
	if err != nil {
		return false, err
	}
	if n, _ := done.RowsAffected(); n == 0 {
		return false, nil // someone else saved one a moment ago
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	how := "ok: it has a network hardware address of " + label(refOf(g))
	if replace {
		how = "ok: now " + label(refOf(g))
	}
	s.audit(ctx, user, "link a Linux server to its Proxmox guest", host.Name, how)
	return true, nil
}

func label(g hosts.GuestRef) string {
	if g.Name == "" {
		return fmt.Sprintf("guest %d", g.ID)
	}
	return fmt.Sprintf("%s (%d)", g.Name, g.ID)
}

// Answer is an administrator's yes or no to a server that matches a guest.
// guests are the guests that Proxmox lists now: a yes is only taken for a
// guest that the server still matches.
func (s *Service) Answer(ctx context.Context, user string, host hosts.Host, connection int64, guest int, yes bool, guests []proxmox.GuestAddresses) error {
	at := slices.IndexFunc(guests, func(g proxmox.GuestAddresses) bool {
		return g.Connection == connection && g.Guest.ID == guest && !g.Guest.Template && sharesMAC(host, g.MACs)
	})
	if at < 0 {
		return ErrNoMatch
	}
	g := guests[at]
	if yes {
		_, err := s.save(ctx, user, host, g, true)
		return err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO linux_guest_links (host_id, connection_id, guest_id, guest_name, state, at, user)
		VALUES (?, ?, ?, ?, 'refused', ?, ?) ON CONFLICT DO NOTHING`, host.ID, connection, guest, g.Guest.Name, s.now().Unix(), user); err != nil {
		return err
	}
	s.audit(ctx, user, "link a Linux server to its Proxmox guest", host.Name, "refused: it is not "+label(refOf(g)))
	return nil
}

// Forget drops a server's link and every answer given about it, so that the
// next look starts from nothing.
func (s *Service) Forget(ctx context.Context, user string, host hosts.Host) error {
	if _, err := s.db.ExecContext(ctx, "DELETE FROM linux_guest_links WHERE host_id = ?", host.ID); err != nil {
		return err
	}
	s.audit(ctx, user, "forget a Linux server's Proxmox guest", host.Name, "ok")
	return nil
}

func (s *Service) audit(ctx context.Context, user, action, target, result string) {
	slog.Info("audit", "user", user, "action", action, "target", target, "result", result)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := store.Record(ctx, s.db, user, action, target, result); err != nil {
		slog.Error("the audit log could not be written", "error", err)
	}
}
