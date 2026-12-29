// Package usage keeps a week of how busy the servers were, for the graphs:
// processor, memory and disk of Proxmox nodes, guests and storage, and of
// Linux servers.
//
// It asks nothing new of a server. Every five minutes it writes down what
// IBRAMENU reads anyway: one inventory of each Proxmox server, and the facts
// that each agent sends. Each measurement is three small numbers, so a week
// of one server is about 2,000 short rows in the database.
package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

const (
	// Every is how far apart the measurements are.
	Every = 5 * time.Minute
	// Keep is how long a measurement is kept.
	Keep = 7 * 24 * time.Hour
	// coarse is how far apart the points of a week's graph are. Each is the
	// average of the measurements in that time.
	coarse = 30 * time.Minute
	// firstAfter is how long after the start the first measurement is taken,
	// so that the agents have connected again.
	firstAfter = 45 * time.Second
	// fresh is how old the facts about a Linux server may be to count.
	fresh = 4 * time.Minute
	// perServer is how long one Proxmox server gets to answer.
	perServer = 20 * time.Second
)

// The kinds of thing that are measured.
const (
	Node    = "node"
	Guest   = "guest"
	Storage = "storage"
	Linux   = "linux"
)

// Unknown stands for a value that isn't known or doesn't apply.
var Unknown = math.NaN()

// Reading is one thing measured at one moment. Each value is a part, where 1
// is all of it, or Unknown.
type Reading struct {
	Kind string
	// Owner is the Proxmox connection, or the Linux server.
	Owner int64
	// Ref tells the things of one owner apart. Empty for a Linux server.
	Ref  string
	Name string
	// CPU is the part of the processors in use. For a Linux server it is the
	// load average for each processor, which can be more than 1.
	CPU, Memory, Disk float64
}

// LinuxServers is what the measuring needs from the Linux servers.
type LinuxServers interface {
	List(ctx context.Context) ([]hosts.Host, error)
}

// ProxmoxServers is what the measuring needs from the Proxmox connections.
// It only reads.
type ProxmoxServers interface {
	List(ctx context.Context) ([]proxmox.Connection, error)
	Inventory(ctx context.Context, id int64) (proxmox.Inventory, error)
}

// Service writes the measurements down and reads them for the graphs.
type Service struct {
	db  *sql.DB
	now func() time.Time
}

// New returns a Service.
func New(db *sql.DB) *Service { return &Service{db: db, now: time.Now} }

// Run measures every five minutes, on the five minutes, until ctx ends.
func (s *Service) Run(ctx context.Context, linux LinuxServers, servers ProxmoxServers) {
	wait := firstAfter
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if err := s.Sample(ctx, linux, servers); err != nil && ctx.Err() == nil {
			slog.Error("the usage of the servers could not be written down", "error", err)
		}
		now := s.now()
		wait = now.Truncate(Every).Add(Every).Sub(now)
	}
}

// part returns used/total, or Unknown without a total.
func part(used, total float64) float64 {
	if total <= 0 || used < 0 {
		return Unknown
	}
	return used / total
}

// StorageRef is the Ref of a storage. node is empty for shared storage.
func StorageRef(name, node string) string { return name + "/" + node }

// Collect reads how busy everything is right now. known lists the owners
// that exist, by kind of owner: what belonged to another one can be forgotten.
// A server that doesn't answer is left out, which shows as a gap in its graph.
func Collect(ctx context.Context, linux LinuxServers, servers ProxmoxServers, now time.Time) (readings []Reading, linuxIDs, proxmoxIDs []int64, err error) {
	list, err := linux.List(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, host := range list {
		linuxIDs = append(linuxIDs, host.ID)
		facts := host.Facts
		if !host.Connected || facts == nil || host.Problem != "" || now.Sub(time.Unix(host.FactsAt, 0)) > fresh {
			continue
		}
		readings = append(readings, Reading{Kind: Linux, Owner: host.ID, Name: host.Name,
			CPU:    part(facts.Load1, float64(facts.CPUs)),
			Memory: part(float64(facts.MemoryUsed), float64(facts.MemoryTotal)),
			Disk:   part(float64(facts.DiskUsed), float64(facts.DiskTotal))})
	}

	connections, err := servers.List(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, connection := range connections {
		proxmoxIDs = append(proxmoxIDs, connection.ID)
		one, cancel := context.WithTimeout(ctx, perServer)
		inventory, err := servers.Inventory(one, connection.ID)
		cancel()
		if err != nil {
			continue
		}
		for _, node := range inventory.Nodes {
			if node.Online {
				readings = append(readings, Reading{Kind: Node, Owner: connection.ID, Ref: node.Name, Name: node.Name,
					CPU: node.CPU, Memory: part(float64(node.Memory), float64(node.MaxMemory)), Disk: Unknown})
			}
		}
		for _, guest := range inventory.Guests {
			if guest.Template || guest.Status != "running" {
				continue
			}
			name := guest.Name
			if name == "" {
				name = strconv.Itoa(guest.ID)
			}
			readings = append(readings, Reading{Kind: Guest, Owner: connection.ID, Ref: strconv.Itoa(guest.ID), Name: name,
				CPU: guest.CPU, Memory: part(float64(guest.Memory), float64(guest.MaxMemory)), Disk: Unknown})
		}
		for _, place := range inventory.Storage {
			if place.Active && place.Total > 0 {
				readings = append(readings, Reading{Kind: Storage, Owner: connection.ID, Ref: StorageRef(place.Name, place.Node), Name: place.Name,
					CPU: Unknown, Memory: Unknown, Disk: part(float64(place.Used), float64(place.Total))})
			}
		}
	}
	return readings, linuxIDs, proxmoxIDs, nil
}

// Sample measures everything once and writes it down. It also forgets what
// is older than a week, and what belonged to a server that was removed.
func (s *Service) Sample(ctx context.Context, linux LinuxServers, servers ProxmoxServers) error {
	now := s.now()
	readings, linuxIDs, proxmoxIDs, err := Collect(ctx, linux, servers, now)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := record(ctx, tx, now, readings); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM usage_samples WHERE at < ?", now.Add(-Keep).Unix()); err != nil {
		return err
	}
	// A server that is added later can get the number of one that was removed.
	if _, err := tx.ExecContext(ctx, "DELETE FROM usage_series WHERE kind = ? AND owner NOT IN ("+ids(linuxIDs)+")", Linux); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM usage_series WHERE kind <> ? AND owner NOT IN ("+ids(proxmoxIDs)+")", Linux); err != nil {
		return err
	}
	// A guest or a storage that is gone, once its last measurement is too old.
	if _, err := tx.ExecContext(ctx, "DELETE FROM usage_series WHERE NOT EXISTS (SELECT 1 FROM usage_samples WHERE series = usage_series.id)"); err != nil {
		return err
	}
	return tx.Commit()
}

// ids writes numbers for a list in SQL.
func ids(list []int64) string {
	text := make([]string, len(list))
	for i, id := range list {
		text[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(text, ", ")
}

// Record writes down what was measured at each of the given times, oldest
// first, all or nothing. The demo fills its week with it.
func (s *Service) Record(ctx context.Context, times []time.Time, at func(time.Time) []Reading) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	w, err := newWriter(ctx, tx)
	if err != nil {
		return err
	}
	defer w.insert.Close()
	for _, moment := range times {
		if err := w.write(ctx, moment, at(moment)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// thousandths writes a part as the database keeps it.
func thousandths(part float64) sql.NullInt64 {
	if math.IsNaN(part) || math.IsInf(part, 0) || part < 0 {
		return sql.NullInt64{}
	}
	// A load of a hundred for each processor is more than any graph needs.
	return sql.NullInt64{Int64: int64(math.Round(min(part, 100) * 1000)), Valid: true}
}

// writer writes measurements inside one transaction. It looks each series
// up once, so that a week of them is written quickly.
type writer struct {
	tx     *sql.Tx
	insert *sql.Stmt
	series map[[3]string]int64
}

func newWriter(ctx context.Context, tx *sql.Tx) (*writer, error) {
	insert, err := tx.PrepareContext(ctx, "INSERT OR REPLACE INTO usage_samples (series, at, cpu, memory, disk) VALUES (?, ?, ?, ?, ?)")
	if err != nil {
		return nil, err
	}
	return &writer{tx: tx, insert: insert, series: map[[3]string]int64{}}, nil
}

func (w *writer) write(ctx context.Context, at time.Time, readings []Reading) error {
	moment := at.Truncate(Every).Unix()
	for _, r := range readings {
		cpu, memory, disk := thousandths(r.CPU), thousandths(r.Memory), thousandths(r.Disk)
		if !cpu.Valid && !memory.Valid && !disk.Valid {
			continue
		}
		key := [3]string{r.Kind, strconv.FormatInt(r.Owner, 10), r.Ref}
		series, known := w.series[key]
		if !known {
			err := w.tx.QueryRowContext(ctx, `INSERT INTO usage_series (kind, owner, ref, name) VALUES (?, ?, ?, ?)
				ON CONFLICT (kind, owner, ref) DO UPDATE SET name = excluded.name RETURNING id`, r.Kind, r.Owner, r.Ref, r.Name).Scan(&series)
			if err != nil {
				return err
			}
			w.series[key] = series
		}
		if _, err := w.insert.ExecContext(ctx, series, moment, cpu, memory, disk); err != nil {
			return err
		}
	}
	return nil
}

func record(ctx context.Context, tx *sql.Tx, at time.Time, readings []Reading) error {
	w, err := newWriter(ctx, tx)
	if err != nil {
		return err
	}
	defer w.insert.Close()
	return w.write(ctx, at, readings)
}

// Query says which graphs are wanted.
type Query struct {
	Kind  string
	Owner int64
	// Ref chooses one thing of the owner. Empty: all of that kind.
	Ref string
	// Hours is how far back: 24 or 168.
	Hours int
}

// ErrRange is returned for a number of hours that isn't offered.
var ErrRange = errors.New("the graphs cover 24 hours or 7 days")

// History is the answer to a Query.
type History struct {
	// From and To are Unix times: the graph covers this time.
	From int64 `json:"from"`
	To   int64 `json:"to"`
	// Step is how many seconds apart the points are. Where two points are
	// further apart, nothing was measured in between.
	Step   int64    `json:"step"`
	Series []Series `json:"series"`
}

// Series is the history of one thing.
type Series struct {
	Kind   string  `json:"kind"`
	Ref    string  `json:"ref"`
	Name   string  `json:"name"`
	Points []Point `json:"points"`
}

// Point is one moment. In JSON it is [time, cpu, memory, disk], where each
// value is a part (1 is all of it) or null.
type Point struct {
	At                int64
	CPU, Memory, Disk sql.NullFloat64
}

func (p Point) MarshalJSON() ([]byte, error) {
	value := func(v sql.NullFloat64) any {
		if !v.Valid {
			return nil
		}
		return math.Round(v.Float64) / 1000
	}
	return json.Marshal([]any{p.At, value(p.CPU), value(p.Memory), value(p.Disk)})
}

// Read returns the history for the graphs, oldest point first. A day comes
// as it was measured. A week comes as half-hour averages.
func (s *Service) Read(ctx context.Context, q Query) (History, error) {
	step := Every
	switch q.Hours {
	case 24:
	case 168:
		step = coarse
	default:
		return History{}, ErrRange
	}
	now := s.now()
	from := now.Add(-time.Duration(q.Hours) * time.Hour).Truncate(step)
	history := History{From: from.Unix(), To: now.Unix(), Step: int64(step.Seconds()), Series: []Series{}}
	seconds := history.Step
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.kind, s.ref, s.name, (p.at / ?) * ? AS moment, avg(p.cpu), avg(p.memory), avg(p.disk)
		FROM usage_series s JOIN usage_samples p ON p.series = s.id
		WHERE s.kind = ? AND s.owner = ? AND (? = '' OR s.ref = ?) AND p.at >= ?
		GROUP BY s.id, moment ORDER BY s.name COLLATE NOCASE, s.id, moment`,
		seconds, seconds, q.Kind, q.Owner, q.Ref, q.Ref, history.From)
	if err != nil {
		return History{}, err
	}
	defer rows.Close()
	last := int64(-1)
	for rows.Next() {
		var id int64
		var series Series
		var point Point
		if err := rows.Scan(&id, &series.Kind, &series.Ref, &series.Name, &point.At, &point.CPU, &point.Memory, &point.Disk); err != nil {
			return History{}, err
		}
		if id != last {
			history.Series = append(history.Series, series)
			last = id
		}
		current := &history.Series[len(history.Series)-1]
		current.Points = append(current.Points, point)
	}
	if err := rows.Err(); err != nil {
		return History{}, fmt.Errorf("read the usage: %w", err)
	}
	return history, nil
}
