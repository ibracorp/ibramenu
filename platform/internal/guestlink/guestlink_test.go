package guestlink

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

const (
	macWeb  = "bc:24:11:00:00:01"
	macDB   = "bc:24:11:00:00:02"
	macCopy = "bc:24:11:00:00:03"
)

type site struct {
	t  *testing.T
	s  *Service
	db *sql.DB
}

func newSite(t *testing.T) *site {
	t.Helper()
	db, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for id := 1; id <= 3; id++ {
		if _, err := db.Exec("INSERT INTO linux_hosts (id, name, key_pin, enrolled_at, enrolled_by) VALUES (?, 's', ?, 1, 'u')", id, fmt.Sprint("pin ", id)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("INSERT INTO proxmox_connections (id, address, token_id, secret, fingerprint, created_at) VALUES (1, 'https://pve.example:8006', 't', x'00', '', 1)"); err != nil {
		t.Fatal(err)
	}
	return &site{t, New(db), db}
}

func server(id int64, name string, macs ...string) hosts.Host {
	return hosts.Host{ID: id, Name: name, Connected: true, Facts: &ops.SystemFacts{MACs: macs}}
}

func guest(id int, name string, macs ...string) proxmox.GuestAddresses {
	return proxmox.GuestAddresses{Connection: 1, Guest: proxmox.Guest{ID: id, Name: name, Kind: "vm", Node: "pve1"}, MACs: macs}
}

// look returns what each server is linked to and what is asked, as text.
func (st *site) look(list []hosts.Host, guests []proxmox.GuestAddresses) string {
	st.t.Helper()
	view, err := st.s.Look(st.t.Context(), list, guests)
	if err != nil {
		st.t.Fatal(err)
	}
	text := ""
	for _, host := range list {
		text += host.Name
		if g, ok := view.Guest[host.ID]; ok {
			text += fmt.Sprintf("=%d", g.Guest.ID)
			if back, ok := view.Host(g.Connection, g.Guest.ID); !ok || back != host.ID {
				st.t.Errorf("guest %d doesn't lead back to %s", g.Guest.ID, host.Name)
			}
		}
		if ask, ok := view.Ask[host.ID]; ok {
			text += "?"
			if ask.Was != nil {
				text += fmt.Sprintf("was %d:", ask.Was.ID)
			}
			for _, c := range ask.Candidates {
				text += fmt.Sprintf("%d", c.ID)
				if c.Server != "" {
					text += "(" + c.Server + ")"
				}
			}
		}
		text += " "
	}
	return text
}

func (st *site) audit() []string {
	st.t.Helper()
	rows, err := st.db.Query("SELECT user || '|' || action || '|' || target || '|' || result FROM audit_log ORDER BY id")
	if err != nil {
		st.t.Fatal(err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var line string
		rows.Scan(&line)
		lines = append(lines, line)
	}
	return lines
}

func TestTheFirstMatchIsSavedAndALaterClaimWaitsForAnAdministrator(t *testing.T) {
	st := newSite(t)
	guests := []proxmox.GuestAddresses{guest(100, "web", macWeb), guest(101, "db", macDB)}
	web, db := server(1, "web", macWeb), server(2, "db", macDB)
	if got := st.look([]hosts.Host{web, db}, guests); got != "web=100 db=101 " {
		t.Fatalf("first look: %s", got)
	}
	want := []string{
		"IBRAMENU|link a Linux server to its Proxmox guest|web|ok: it has a network hardware address of web (100)",
		"IBRAMENU|link a Linux server to its Proxmox guest|db|ok: it has a network hardware address of db (101)",
	}
	if got := st.audit(); !slices.Equal(got, want) {
		t.Errorf("audit log: %q", got)
	}

	// The server "db" is taken over and also reports the address of "web".
	// Nothing changes: it stays what it was, and so does "web".
	db = server(2, "db", macDB, macWeb)
	if got := st.look([]hosts.Host{web, db}, guests); got != "web=100 db=101 " {
		t.Errorf("a server that adds a neighbour's address: %s", got)
	}
	// It reports only the neighbour's address. It is no guest now, and
	// asks: nothing is acted on for it, and "web" is still guest 100.
	db = server(2, "db", macWeb)
	if got := st.look([]hosts.Host{web, db}, guests); got != "web=100 db?was 101:100(web) " {
		t.Errorf("a server that swaps to a neighbour's address: %s", got)
	}
	if got := st.audit(); len(got) != 2 {
		t.Errorf("looking wrote to the audit log: %q", got[2:])
	}
	// A new server that claims a guest which is taken is not linked either.
	rogue := server(3, "new", macWeb)
	if got := st.look([]hosts.Host{web, rogue}, guests); got != "web=100 new?100(web) " {
		t.Errorf("a new server that claims a linked guest: %s", got)
	}

	// The administrator says no, and is not asked about the two again.
	if err := st.s.Answer(t.Context(), "admin", rogue, 1, 100, false, guests); err != nil {
		t.Fatal(err)
	}
	if got := st.look([]hosts.Host{web, rogue}, guests); got != "web=100 new " {
		t.Errorf("after a no: %s", got)
	}
	// Back to its own address, the server is what it was without a word.
	db = server(2, "db", macDB)
	if got := st.look([]hosts.Host{web, db}, guests); got != "web=100 db=101 " {
		t.Errorf("a server that matches its saved guest again: %s", got)
	}
}

func TestAnAdministratorsYesMovesTheLink(t *testing.T) {
	st := newSite(t)
	guests := []proxmox.GuestAddresses{guest(100, "web", macWeb)}
	old := server(1, "web", macWeb)
	if got := st.look([]hosts.Host{old}, guests); got != "web=100 " {
		t.Fatal(got)
	}
	// The guest was restored as guest 105 with new addresses, and the
	// server inside it is the same one.
	guests = []proxmox.GuestAddresses{guest(105, "web-restored", macCopy)}
	moved := server(1, "web", macCopy)
	if got := st.look([]hosts.Host{moved}, guests); got != "web?was 100:105 " {
		t.Fatalf("a server in another guest: %s", got)
	}
	// A yes for a guest that the server doesn't match is refused.
	if err := st.s.Answer(t.Context(), "admin", moved, 1, 100, true, guests); !errors.Is(err, ErrNoMatch) {
		t.Errorf("yes to a guest it doesn't match: %v", err)
	}
	if err := st.s.Answer(t.Context(), "admin", moved, 1, 105, true, guests); err != nil {
		t.Fatal(err)
	}
	if got := st.look([]hosts.Host{moved}, guests); got != "web=105 " {
		t.Errorf("after a yes: %s", got)
	}
	if got := st.audit(); got[len(got)-1] != "admin|link a Linux server to its Proxmox guest|web|ok: now web-restored (105)" {
		t.Errorf("audit log: %q", got)
	}

	// A yes for a guest that another server holds takes it from that one.
	other := server(2, "copy", macCopy)
	if got := st.look([]hosts.Host{moved, other}, guests); got != "web=105 copy?105(web) " {
		t.Fatal(got)
	}
	if err := st.s.Answer(t.Context(), "admin", other, 1, 105, true, guests); err != nil {
		t.Fatal(err)
	}
	if got := st.look([]hosts.Host{moved, other}, guests); got != "web?105(copy) copy=105 " {
		t.Errorf("after the guest went to the other server: %s", got)
	}
}

func TestWhatIsNotClearIsNotSaved(t *testing.T) {
	st := newSite(t)
	// A server with the addresses of two guests, and two servers with the
	// address of one: IBRAMENU can't tell, so it asks.
	guests := []proxmox.GuestAddresses{guest(100, "web", macWeb), guest(101, "db", macDB), guest(102, "copy", macCopy)}
	list := []hosts.Host{server(1, "both", macWeb, macDB), server(2, "first", macCopy), server(3, "second", macCopy)}
	if got := st.look(list, guests); got != "both?100101 first?102 second?102 " {
		t.Errorf("unclear matches: %s", got)
	}
	// A template is nobody's machine, and a server that is offline
	// doesn't ask.
	template := guest(900, "template", macWeb)
	template.Guest.Template = true
	away := server(1, "both", macWeb, macDB)
	away.Connected = false
	if got := st.look([]hosts.Host{away, server(2, "first", macWeb)}, []proxmox.GuestAddresses{template}); got != "both first " {
		t.Errorf("a template and an offline server: %s", got)
	}
	if got := st.audit(); len(got) != 0 {
		t.Errorf("audit log: %q", got)
	}
}

func TestForgettingStartsOverAndRemovingAServerRemovesItsLink(t *testing.T) {
	st := newSite(t)
	guests := []proxmox.GuestAddresses{guest(100, "web", macWeb), guest(101, "db", macDB)}
	both := server(1, "both", macWeb, macDB)
	if err := st.s.Answer(t.Context(), "admin", both, 1, 100, false, guests); err != nil {
		t.Fatal(err)
	}
	// One guest is left after the no. It still takes a yes: the server
	// claimed two.
	if got := st.look([]hosts.Host{both}, guests); got != "both?101 " {
		t.Fatalf("after a no to one of two: %s", got)
	}
	if err := st.s.Forget(t.Context(), "admin", both); err != nil {
		t.Fatal(err)
	}
	if got := st.look([]hosts.Host{both}, guests); got != "both?100101 " {
		t.Errorf("after forgetting: %s", got)
	}
	plain := server(2, "web", macWeb)
	if got := st.look([]hosts.Host{plain}, guests); got != "web=100 " {
		t.Fatal(got)
	}
	if _, err := st.db.Exec("DELETE FROM linux_hosts WHERE id = 2"); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := st.db.QueryRow("SELECT count(*) FROM linux_guest_links").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d links are left after their server was removed (error %v)", left, err)
	}
}
