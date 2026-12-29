package usage

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

type fakeLinux []hosts.Host

func (f fakeLinux) List(context.Context) ([]hosts.Host, error) { return f, nil }

// fakeProxmox maps a connection to its inventory. A nil inventory doesn't answer.
type fakeProxmox map[int64]*proxmox.Inventory

func (f fakeProxmox) List(context.Context) ([]proxmox.Connection, error) {
	var list []proxmox.Connection
	for id := range f {
		list = append(list, proxmox.Connection{ID: id})
	}
	return list, nil
}

func (f fakeProxmox) Inventory(_ context.Context, id int64) (proxmox.Inventory, error) {
	if f[id] == nil {
		return proxmox.Inventory{}, errors.New("no answer")
	}
	return *f[id], nil
}

var start = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

func newService(t *testing.T) (*Service, *time.Time) {
	t.Helper()
	db, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	now := start
	s := New(db)
	s.now = func() time.Time { return now }
	return s, &now
}

func linuxHost(id int64, name string, at time.Time, load float64) hosts.Host {
	return hosts.Host{ID: id, Name: name, Connected: true, FactsAt: at.Unix(), Facts: &ops.SystemFacts{
		CPUs: 4, Load1: load, MemoryTotal: 8 << 30, MemoryUsed: 2 << 30, DiskTotal: 100 << 30, DiskUsed: 40 << 30}}
}

func inventory() *proxmox.Inventory {
	return &proxmox.Inventory{
		Nodes: []proxmox.Node{
			{Name: "pve", Online: true, CPU: 0.25, Memory: 16 << 30, MaxMemory: 64 << 30},
			{Name: "pve2", Online: false},
		},
		Guests: []proxmox.Guest{
			{ID: 101, Name: "web", Status: "running", CPU: 0.5, Memory: 1 << 30, MaxMemory: 2 << 30},
			{ID: 102, Name: "off", Status: "stopped"},
			{ID: 9000, Name: "template", Status: "running", Template: true},
		},
		Storage: []proxmox.Storage{
			{Name: "local", Node: "pve", Active: true, Used: 30, Total: 100},
			{Name: "nas", Active: false, Used: 1, Total: 100},
		},
	}
}

// points returns one series as JSON, to compare with what the web interface gets.
func points(t *testing.T, s *Service, q Query) string {
	t.Helper()
	history, err := s.Read(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	if len(history.Series) != 1 {
		t.Fatalf("got %d series for %+v, want 1: %+v", len(history.Series), q, history.Series)
	}
	text, err := json.Marshal(history.Series[0])
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func TestSampleWritesWhatIsRunning(t *testing.T) {
	s, now := newService(t)
	linux := fakeLinux{
		linuxHost(1, "media", *now, 6), // more load than processors
		{ID: 2, Name: "gone", Connected: false, Facts: &ops.SystemFacts{CPUs: 1}, FactsAt: now.Unix()},
		linuxHost(3, "stale", now.Add(-10*time.Minute), 1),
	}
	servers := fakeProxmox{7: inventory(), 8: nil}
	if err := s.Sample(t.Context(), linux, servers); err != nil {
		t.Fatal(err)
	}
	at := "1798545600"
	for q, want := range map[Query]string{
		{Kind: Linux, Owner: 1, Hours: 24}:             `{"kind":"linux","ref":"","name":"media","points":[[` + at + `,1.5,0.25,0.4]]}`,
		{Kind: Node, Owner: 7, Hours: 24}:              `{"kind":"node","ref":"pve","name":"pve","points":[[` + at + `,0.25,0.25,null]]}`,
		{Kind: Guest, Owner: 7, Ref: "101", Hours: 24}: `{"kind":"guest","ref":"101","name":"web","points":[[` + at + `,0.5,0.5,null]]}`,
		{Kind: Storage, Owner: 7, Hours: 168}:          `{"kind":"storage","ref":"local/pve","name":"local","points":[[` + at + `,null,null,0.3]]}`,
	} {
		if got := points(t, s, q); got != want {
			t.Errorf("%+v:\n got %s\nwant %s", q, got, want)
		}
	}
	for _, q := range []Query{
		{Kind: Linux, Owner: 2, Hours: 24}, {Kind: Linux, Owner: 3, Hours: 24},
		{Kind: Guest, Owner: 7, Ref: "102", Hours: 24}, {Kind: Guest, Owner: 7, Ref: "9000", Hours: 24}, {Kind: Node, Owner: 8, Hours: 24},
	} {
		if history, err := s.Read(t.Context(), q); err != nil || len(history.Series) != 0 {
			t.Errorf("%+v: got %+v, %v; want nothing", q, history.Series, err)
		}
	}
	if _, err := s.Read(t.Context(), Query{Kind: Node, Owner: 7, Hours: 48}); !errors.Is(err, ErrRange) {
		t.Errorf("48 hours: got %v, want ErrRange", err)
	}
}

func TestAWeekIsAveragedAndOldRowsGo(t *testing.T) {
	s, now := newService(t)
	servers := fakeProxmox{}
	// Nine days, with a load that is 1 in the first half of each half hour
	// and 3 in the second.
	for i := range 9 * 24 * 12 {
		load := 4.0
		if i%6 >= 3 {
			load = 12
		}
		if err := s.Sample(t.Context(), fakeLinux{linuxHost(1, "media", *now, load)}, servers); err != nil {
			t.Fatal(err)
		}
		*now = now.Add(Every)
	}
	*now = now.Add(-Every)

	var rows, oldest int64
	if err := s.db.QueryRow("SELECT count(*), min(at) FROM usage_samples").Scan(&rows, &oldest); err != nil {
		t.Fatal(err)
	}
	if want := int64(7*24*12 + 1); rows != want || oldest != now.Add(-Keep).Unix() {
		t.Errorf("kept %d rows from %s, want %d from %s", rows, time.Unix(oldest, 0).UTC(), want, now.Add(-Keep))
	}

	week, err := s.Read(t.Context(), Query{Kind: Linux, Owner: 1, Hours: 168})
	if err != nil {
		t.Fatal(err)
	}
	got := week.Series[0].Points
	if week.Step != 1800 || len(got) != 7*48+1 {
		t.Fatalf("a week has %d points, %d seconds apart; want %d and 1800", len(got), week.Step, 7*48+1)
	}
	if p := got[10]; p.CPU.Float64 != 2000 || p.At%1800 != 0 {
		t.Errorf("a half hour averages to %+v, want a load of 2 for each processor", p)
	}
	day, err := s.Read(t.Context(), Query{Kind: Linux, Owner: 1, Hours: 24})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(day.Series[0].Points); day.Step != 300 || n != 24*12+1 {
		t.Errorf("a day has %d points, %d seconds apart; want %d and 300", n, day.Step, 24*12+1)
	}
}

func TestRemovedServersAreForgotten(t *testing.T) {
	s, now := newService(t)
	linux := fakeLinux{linuxHost(1, "media", *now, 1), linuxHost(2, "web", *now, 1)}
	if err := s.Sample(t.Context(), linux, fakeProxmox{7: inventory()}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(Every)
	// The Proxmox server doesn't answer this time: its history stays.
	if err := s.Sample(t.Context(), fakeLinux{linuxHost(2, "web", *now, 1)}, fakeProxmox{7: nil}); err != nil {
		t.Fatal(err)
	}
	count := func(where string) (n int) {
		t.Helper()
		if err := s.db.QueryRow("SELECT count(*) FROM usage_series WHERE " + where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count("kind = 'linux' AND owner = 1") != 0 || count("kind = 'linux' AND owner = 2") != 1 {
		t.Error("the removed Linux server was kept, or the other one was forgotten")
	}
	if count("owner = 7") != 3 {
		t.Errorf("a Proxmox server that doesn't answer has %d series, want 3", count("owner = 7"))
	}
	*now = now.Add(Every)
	if err := s.Sample(t.Context(), linux[1:], fakeProxmox{}); err != nil {
		t.Fatal(err)
	}
	var samples int
	if err := s.db.QueryRow("SELECT count(*) FROM usage_samples s JOIN usage_series u ON u.id = s.series WHERE u.kind <> 'linux'").Scan(&samples); err != nil {
		t.Fatal(err)
	}
	if count("owner = 7") != 0 || samples != 0 {
		t.Error("the removed Proxmox server was kept")
	}
}
