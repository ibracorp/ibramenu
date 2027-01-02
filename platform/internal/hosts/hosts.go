// Package hosts keeps the Linux servers that IBRAMENU manages through its
// agent: the codes they are added with, their keys, and what is known
// about them.
package hosts

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/release"
	"github.com/ibracorp/ibramenu/platform/internal/agent/trust"
	"github.com/ibracorp/ibramenu/platform/internal/guard"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
)

const (
	// CodeLife is how long a code for adding a server can be used.
	CodeLife = 15 * time.Minute
	// pollWait is how long the server keeps an agent's call open when it has
	// no work for it.
	pollWait = 25 * time.Second
	// factsLife is how old the facts about a server may get before they are
	// read again.
	factsLife = time.Minute
	// A request that an agent has not answered after this long is forgotten.
	requestLife = 5 * time.Minute

	// askWait is how long a person's question waits for an agent's answer.
	askWait = 20 * time.Second

	maxName    = 100 // characters
	maxProblem = 300 // characters
	keySetting = "agent_port_key"
	keyPurpose = "agent port key"
)

// These errors are written for the person.
var (
	ErrNotFound     = errors.New("That Linux server has been removed.")
	ErrNotConnected = errors.New("This server's agent is offline, so it can't be reached.")
	ErrNoAnswer     = errors.New("The server's agent didn't respond in time. Try again.")
	ErrUnit         = errors.New("That isn't a valid service name.")

	errCode     = errors.New("the code is wrong, used or expired")
	errTooMany  = errors.New("too many wrong codes, wait a minute")
	errEnrolled = errors.New("this key is already enrolled")
	errUnknown  = errors.New("this key is not enrolled")
	errRequest  = errors.New("no such request is waiting for this agent")
)

// Architectures are the kinds of processor that the agent is built for.
var Architectures = []string{"amd64", "arm64"}

// Host is a Linux server that runs the agent.
type Host struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Connected is true while the agent keeps calling.
	Connected bool `json:"connected"`
	// Unix times. LastSeen is 0 if the agent never called.
	LastSeen     int64  `json:"lastSeen"`
	EnrolledAt   int64  `json:"enrolledAt"`
	AgentVersion string `json:"agentVersion,omitempty"`
	// AgentNote says how the agent's last update of itself went, if it was undone.
	AgentNote string `json:"agentNote,omitempty"`
	// AgentUpdate is set when IBRAMENU hands out a newer signed agent.
	AgentUpdate *AgentUpdate `json:"agentUpdate,omitempty"`
	// Limits is what the server allows. Only root on that server can change it.
	Limits *ops.Limits `json:"limits,omitempty"`
	// Facts is what was last read about its system, at the time FactsAt.
	Facts   *ops.SystemFacts `json:"facts,omitempty"`
	FactsAt int64            `json:"factsAt,omitempty"`
	// Problem says why the facts could not be read.
	Problem string `json:"problem,omitempty"`
	// Guest is the Proxmox guest that this server is: the guest it was
	// linked to, while it still has one of the guest's hardware addresses.
	Guest *GuestRef `json:"guest,omitempty"`
	// PolicyProblem says why the server's policy file can't be used, in the
	// agent's words. The limits are then all "off".
	PolicyProblem string `json:"policyProblem,omitempty"`
	// TwoMachines is true while two running machines call with this
	// server's key, such as a guest and its clone. No change is sent then.
	TwoMachines bool `json:"twoMachines,omitempty"`
	// GuestQuestion is set when the server has a hardware address of a
	// guest that it is not linked to, and an administrator has to say
	// whether they are the same machine.
	GuestQuestion *LinkQuestion `json:"guestQuestion,omitempty"`
	// Self is true if IBRAMENU itself appears to run on this server, so
	// that a reboot or a shutdown also interrupts IBRAMENU.
	Self bool `json:"self,omitempty"`
}

// GuestRef names a guest on a connected Proxmox server.
type GuestRef struct {
	ConnectionID int64  `json:"connectionId"`
	Node         string `json:"node"`
	ID           int    `json:"id"`
	Kind         string `json:"kind"` // "vm" or "container"
	Name         string `json:"name"`
	// Status is what Proxmox calls the guest's state, such as "running" or
	// "stopped", as of the last look a few seconds ago.
	Status string `json:"status,omitempty"`
	// CanAct is true if the Proxmox server has an action token, so that
	// the guest can be started, shut down and restarted.
	CanAct bool `json:"canAct,omitempty"`
}

// LinkQuestion asks whether a server is one of the guests that it has a
// hardware address of.
type LinkQuestion struct {
	// Was is the guest that the server was linked to until now, if any.
	Was        *GuestRef       `json:"was,omitempty"`
	Candidates []LinkCandidate `json:"candidates"`
}

// LinkCandidate is a guest that a server may be.
type LinkCandidate struct {
	GuestRef
	// Server names the other Linux server that is linked to this guest now.
	Server string `json:"server,omitempty"`
}

// AgentPort describes where agents call, for the command that adds a server.
type AgentPort struct {
	// Port is the port number that IBRAMENU listens on for agents.
	Port string `json:"port"`
	// Pin is the fingerprint of the key that agents recognise this server by.
	Pin string `json:"pin"`
	// Architectures lists the kinds of processor that an agent program is at hand for.
	Architectures []string `json:"architectures"`
	// Releases says which signed version of the agent is at hand for a kind
	// of processor. An agent checks the signature itself before it updates.
	Releases map[string]string `json:"releases,omitempty"`
}

// request is something an agent was asked, or is about to be asked.
type request struct {
	id   string
	host int64
	req  ops.Request
	at   time.Time
	// reply gets the answer. It is nil for the facts, which are saved instead.
	reply chan ops.Result
}

// Service keeps the list of Linux servers.
type Service struct {
	db       *sql.DB
	box      *secrets.Box
	now      func() time.Time
	key      ed25519.PrivateKey
	pin      string
	agentDir string
	pollWait time.Duration
	// grace is how much longer than two calls an agent may stay silent
	// before its server counts as not connected.
	grace time.Duration
	// answer is how long a question waits for an agent's answer.
	answer time.Duration
	// How long a patch run lets a server settle, and wait for its health check.
	settle, health time.Duration
	// started is when this Service was made, which is when IBRAMENU
	// started. See reconnecting.
	started time.Time

	mu sync.Mutex
	// failures are the wrong codes of the last minute, with who sent each.
	failures []failure
	// queue holds, for each server, what its agent has not fetched yet.
	queue map[int64][]request
	// requests holds what agents have fetched and not answered yet.
	requests map[string]request
	// wake ends the waiting call of a server's agent when there is work.
	wake map[int64]chan struct{}
	// missing says since when a running change has been missing from what
	// its agent says it is working on.
	missing map[int64]time.Time

	// agentMu guards agentRun, the newest update of several agents.
	agentMu    sync.Mutex
	agentRun   *AgentRun
	agentTrial time.Duration

	// How often the work on a patch run, on the update of all agents and on
	// a set of apps crashed in a row.
	patchStrikes, agentStrikes, setStrikes guard.Strikes
}

// NewService returns a Service. It makes the key that agents recognise this
// server by, if there is none yet. agentDir holds the agent programs that
// new servers download.
func NewService(ctx context.Context, db *sql.DB, box *secrets.Box, agentDir string) (*Service, error) {
	s := &Service{db: db, box: box, now: time.Now, agentDir: agentDir, pollWait: pollWait, grace: 15 * time.Second, answer: askWait, settle: settleWait, health: healthWait, agentTrial: agentTrial,
		queue: map[int64][]request{}, requests: map[string]request{}, wake: map[int64]chan struct{}{}, missing: map[int64]time.Time{}}
	s.started = s.now()
	var saved string
	err := db.QueryRowContext(ctx, "SELECT value FROM settings WHERE name = ?", keySetting).Scan(&saved)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if s.key, err = trust.NewKey(); err != nil {
			return nil, err
		}
		text, err := trust.EncodeKey(s.key)
		if err != nil {
			return nil, err
		}
		// Encrypted, like every secret in the database.
		sealed := base64.StdEncoding.EncodeToString(box.Seal(text, keyPurpose))
		if _, err := db.ExecContext(ctx, "INSERT INTO settings (name, value) VALUES (?, ?)", keySetting, sealed); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		sealed, err := base64.StdEncoding.DecodeString(saved)
		if err != nil {
			return nil, errors.New("the saved key of the agent port is damaged")
		}
		text, err := box.Open(sealed, keyPurpose)
		if err != nil {
			return nil, err
		}
		if s.key, err = trust.DecodeKey(text); err != nil {
			return nil, err
		}
	}
	var err2 error
	s.pin, err2 = trust.Pin(s.key.Public())
	return s, err2
}

// TLSConfig is the encryption setting of the agent port.
func (s *Service) TLSConfig() (*tls.Config, error) {
	cert, err := trust.Certificate(s.key, "ibramenu")
	if err != nil {
		return nil, err
	}
	return trust.ServerConfig(cert), nil
}

// Port describes the agent port. port is the number it listens on.
func (s *Service) Port(port string) AgentPort {
	out := AgentPort{Port: port, Pin: s.pin, Architectures: []string{}}
	for _, arch := range Architectures {
		if info, err := os.Stat(s.agentFile(arch)); err == nil && info.Mode().IsRegular() {
			out.Architectures = append(out.Architectures, arch)
			// Only to show it: nothing is decided by what this file says.
			if signature, err := os.ReadFile(s.agentFile(arch) + ".sig"); err == nil && len(signature) < 64<<10 {
				if manifest, err := release.ReadManifest(signature); err == nil && manifest.Arch == arch {
					if _, err := release.Newer(manifest.Version, "0.0.0"); err == nil {
						if out.Releases == nil {
							out.Releases = map[string]string{}
						}
						out.Releases[arch] = manifest.Version
					}
				}
			}
		}
	}
	return out
}

func (s *Service) agentFile(arch string) string {
	return filepath.Join(s.agentDir, "ibramenu-agent-linux-"+arch)
}

func hashCode(code string) []byte {
	sum := sha256.Sum256([]byte(code))
	return sum[:]
}

// NewCode makes a single-use code for adding one server. Only its hash is saved.
func (s *Service) NewCode(ctx context.Context, user string) (code string, expires time.Time, err error) {
	code = rand.Text() // 26 letters and digits, about 130 bits
	now := s.now()
	expires = now.Add(CodeLife)
	if _, err = s.db.ExecContext(ctx, "DELETE FROM linux_host_codes WHERE expires_at < ?", now.Unix()); err != nil {
		return "", time.Time{}, err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO linux_host_codes (hash, expires_at, created_by) VALUES (?, ?, ?)",
		hashCode(code), expires.Unix(), user)
	return code, expires, err
}

// cleanName makes a name that a server gave itself safe to save and show.
func cleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	if runes := []rune(name); len(runes) > maxName {
		name = string(runes[:maxName])
	}
	if name == "" {
		return "unnamed"
	}
	return name
}

// cleanLine makes text from a server safe to save and show on one line,
// and cuts it to at most max characters.
func cleanLine(text string, max int) string {
	return cut(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(strings.ToValidUTF8(text, "\uFFFD"))), max)
}

// Wrong codes that are accepted in one minute: from one address, and from
// all addresses together.
const (
	maxWrongCodes      = 10
	maxWrongCodesInAll = 500
)

// failure is one wrong code, and the address that sent it.
type failure struct {
	at   time.Time
	from string
}

// sender names who a call came from, to count wrong codes. One device can
// use every address of an IPv6 network, so those count together.
func sender(address string) string {
	if port, err := netip.ParseAddrPort(address); err == nil {
		ip := port.Addr().Unmap().WithZone("")
		if ip.Is6() {
			if prefix, err := ip.Prefix(64); err == nil {
				return prefix.String()
			}
		}
		return ip.String()
	}
	return address
}

// enrol adds the server that holds the key with this fingerprint, if it
// presents a code that is valid. It returns who made the code.
func (s *Service) enrol(ctx context.Context, from, pin, code, name string) (Host, string, error) {
	now := s.now()
	from = sender(from)
	// Slow down guessing: at most ten wrong codes a minute from one
	// address. They are counted for each address, so that a stranger who
	// guesses cannot keep the owner from adding a server. The limit for
	// everyone together only keeps the list short.
	s.mu.Lock()
	recent := s.failures[:0]
	same := 0
	for _, f := range s.failures {
		if now.Sub(f.at) < time.Minute {
			recent = append(recent, f)
			if f.from == from {
				same++
			}
		}
	}
	s.failures = recent
	tooMany := same >= maxWrongCodes || len(recent) >= maxWrongCodesInAll
	s.mu.Unlock()
	if tooMany {
		return Host{}, "", errTooMany
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Host{}, "", err
	}
	defer tx.Rollback()
	var known int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM linux_hosts WHERE key_pin = ?", pin).Scan(&known); err != nil {
		return Host{}, "", err
	}
	if known > 0 {
		return Host{}, "", errEnrolled
	}
	var expires int64
	var user string
	// Used or not, a code is gone once someone presents it.
	err = tx.QueryRowContext(ctx, "DELETE FROM linux_host_codes WHERE hash = ? RETURNING expires_at, created_by", hashCode(code)).
		Scan(&expires, &user)
	if errors.Is(err, sql.ErrNoRows) || err == nil && now.Unix() > expires {
		if err == nil {
			err = tx.Commit()
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return Host{}, "", err
		}
		s.mu.Lock()
		s.failures = append(s.failures, failure{now, from})
		s.mu.Unlock()
		return Host{}, "", errCode
	}
	if err != nil {
		return Host{}, "", err
	}
	host := Host{Name: cleanName(name), EnrolledAt: now.Unix()}
	result, err := tx.ExecContext(ctx, "INSERT INTO linux_hosts (name, key_pin, enrolled_at, enrolled_by, enrol_code) VALUES (?, ?, ?, ?, ?)",
		host.Name, pin, host.EnrolledAt, user, hashCode(code))
	if err != nil {
		return Host{}, "", err
	}
	if host.ID, err = result.LastInsertId(); err != nil {
		return Host{}, "", err
	}
	return host, user, tx.Commit()
}

// List returns every Linux server, by name.
func (s *Service) List(ctx context.Context) ([]Host, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, enrolled_at, last_seen, agent_version, agent_note, limits, facts, facts_at, facts_problem, policy_problem, clash_at
		FROM linux_hosts ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Host{}
	now := s.now()
	releases := s.Port("").Releases
	for rows.Next() {
		var h Host
		var limits, facts string
		var clashAt int64
		if err := rows.Scan(&h.ID, &h.Name, &h.EnrolledAt, &h.LastSeen, &h.AgentVersion, &h.AgentNote, &limits, &facts, &h.FactsAt, &h.Problem, &h.PolicyProblem, &clashAt); err != nil {
			return nil, err
		}
		h.TwoMachines = clashes(clashAt, now)
		// An agent calls again as soon as a call ends, so two missed calls
		// mean that it is gone.
		h.Connected = h.LastSeen > 0 && now.Sub(time.Unix(h.LastSeen, 0)) < s.away()
		if limits != "" {
			h.Limits = new(ops.Limits)
			if json.Unmarshal([]byte(limits), h.Limits) != nil {
				h.Limits = nil
			}
		}
		if facts != "" {
			h.Facts = new(ops.SystemFacts)
			if json.Unmarshal([]byte(facts), h.Facts) != nil {
				h.Facts = nil
			}
		}
		h.AgentUpdate = agentUpdate(h, releases)
		list = append(list, h)
	}
	return list, rows.Err()
}

// Remove forgets a server and its key, so that its agent is no longer
// served. Nothing changes on the server itself. It returns the server's name.
func (s *Service) Remove(ctx context.Context, id int64) (string, error) {
	var name string
	err := s.db.QueryRowContext(ctx, "DELETE FROM linux_hosts WHERE id = ? RETURNING name", id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return name, err
}

// Refused is the answer of an agent that did not do what it was asked: its
// server's policy forbids it, or it failed there.
type Refused struct{ Text string }

func (e Refused) Error() string { return e.Text }

// ForPerson reports whether the text of an error is meant for the person.
func ForPerson(err error) bool {
	return errors.Is(err, ErrNotConnected) || errors.Is(err, ErrNoAnswer) || errors.Is(err, ErrUnit) || errors.As(err, new(Refused)) ||
		errors.Is(err, ErrBusy) || errors.Is(err, ErrPackages) || errors.Is(err, ErrTooLong) || errors.Is(err, ErrTooManyPkgs) || errors.As(err, new(NotAllowed)) ||
		errors.Is(err, ErrPatchRunning) || errors.Is(err, ErrPatchServers) || errors.Is(err, ErrPatchEnded) ||
		errors.Is(err, ErrAgentRunning) || errors.Is(err, ErrAgentNone) || errors.Is(err, ErrAgentEnded) || errors.Is(err, ErrAgentPatch) ||
		errors.Is(err, ErrPatchAgents)
}

// cut shortens text to at most max characters.
func cut(text string, max int) string {
	if runes := []rune(text); len(runes) > max {
		return string(runes[:max])
	}
	return text
}

// away is how long an agent may stay silent before its server counts as
// not connected.
func (s *Service) away() time.Duration { return 2*s.pollWait + s.grace }

// agentPause is the longest that an agent waits before it calls again
// after IBRAMENU didn't answer (internal/agent/link).
const agentPause = 5 * time.Minute

// startingUp reports whether IBRAMENU started so recently that agents may
// not have found it again yet.
func (s *Service) startingUp() bool {
	return !s.started.IsZero() && s.now().Sub(s.started) < s.away()+agentPause
}

// reconnecting reports whether a server should be given more time instead
// of being judged: IBRAMENU started a moment ago and the server's agent has
// not called since. What the database says about the server is then as old
// as the time IBRAMENU was off, so "offline" only means "not back yet".
// Everything that moves along by itself asks this before it fails a step
// for a server that doesn't answer.
func (s *Service) reconnecting(ctx context.Context, id int64) bool {
	if !s.startingUp() {
		return false
	}
	var lastSeen int64
	if err := s.db.QueryRowContext(ctx, "SELECT last_seen FROM linux_hosts WHERE id = ?", id).Scan(&lastSeen); err != nil {
		return false // removed, or unreadable: the usual rules say so
	}
	return lastSeen < s.started.Unix()
}

// Reconnecting reports whether IBRAMENU started a moment ago and a server
// that it knows has not called since. Until then a look at the servers
// would find them offline, whatever state they are in. Scheduled runs wait
// for it to be false. It is false at the latest five and a half minutes
// after the start.
func (s *Service) Reconnecting(ctx context.Context) bool {
	if !s.startingUp() {
		return false
	}
	var waiting int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM linux_hosts WHERE last_seen < ?", s.started.Unix()).Scan(&waiting); err != nil {
		return false
	}
	return waiting > 0
}

// ask sends one request to a server's agent and waits for its answer.
func (s *Service) ask(ctx context.Context, id int64, req ops.Request) (ops.Result, error) {
	var lastSeen int64
	err := s.db.QueryRowContext(ctx, "SELECT last_seen FROM linux_hosts WHERE id = ?", id).Scan(&lastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return ops.Result{}, ErrNotFound
	}
	if err != nil {
		return ops.Result{}, err
	}
	now := s.now()
	if now.Sub(time.Unix(lastSeen, 0)) >= s.away() {
		return ops.Result{}, ErrNotConnected
	}
	r := request{id: rand.Text(), host: id, req: req, at: now, reply: make(chan ops.Result, 1)}
	s.mu.Lock()
	s.queue[id] = append(s.queue[id], r)
	if wake, ok := s.wake[id]; ok {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	s.mu.Unlock()

	// A waiting agent is woken at once, so this is time for the work itself.
	// It is shorter than the time the web interface's server allows an answer.
	timer := time.NewTimer(s.answer)
	defer timer.Stop()
	select {
	case result := <-r.reply:
		return result, nil
	case <-timer.C:
		err = ErrNoAnswer
	case <-ctx.Done():
		err = ctx.Err()
	}
	// Nobody waits for the answer any more.
	s.mu.Lock()
	s.queue[id] = slices.DeleteFunc(s.queue[id], func(q request) bool { return q.id == r.id })
	delete(s.requests, r.id)
	s.mu.Unlock()
	return ops.Result{}, err
}

// askFor asks, and reads the answer into a typed value.
func (s *Service) askFor(ctx context.Context, id int64, op string, params, into any) error {
	req := ops.Request{Op: op}
	if params != nil {
		raw, err := json.Marshal(params)
		if err != nil {
			return err
		}
		req.Params = raw
	}
	result, err := s.ask(ctx, id, req)
	if err != nil {
		return err
	}
	if !result.OK {
		// The agent's words, kept short and without anything a terminal
		// or a page could take as more than text.
		text := cleanLine(result.Error, maxProblem)
		if result.Code == ops.CodeRefused {
			return Refused{"The server refused: " + text}
		}
		return Refused{"It failed on the server: " + text}
	}
	if err := json.Unmarshal(result.Data, into); err != nil {
		return Refused{"Couldn't read the agent's response."}
	}
	return nil
}

// Services asks a server for its systemd services. Failed ones come first.
func (s *Service) Services(ctx context.Context, id int64) ([]ops.Service, error) {
	var answer ops.ServiceList
	if err := s.askFor(ctx, id, ops.ServicesList, nil, &answer); err != nil {
		return nil, err
	}
	list := []ops.Service{}
	for _, service := range answer.Services {
		if !ops.ValidUnit(service.Unit) || len(list) == 2000 {
			continue
		}
		service.Description = cut(cleanName(service.Description), 200)
		service.Load, service.Active, service.Sub = cut(cleanName(service.Load), 40), cut(cleanName(service.Active), 40), cut(cleanName(service.Sub), 40)
		list = append(list, service)
	}
	slices.SortStableFunc(list, func(a, b ops.Service) int {
		if af, bf := a.Active == "failed", b.Active == "failed"; af != bf {
			if af {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Unit), strings.ToLower(b.Unit))
	})
	return list, nil
}

// ServiceLog asks a server for the latest log lines of one service.
func (s *Service) ServiceLog(ctx context.Context, id int64, unit string, lines int) (ops.ServiceLog, error) {
	request := ops.LogRequest{Unit: unit, Lines: min(max(lines, 1), ops.MaxLogLines)}
	if request.Validate() != nil {
		return ops.ServiceLog{}, ErrUnit
	}
	var answer ops.ServiceLog
	if err := s.askFor(ctx, id, ops.ServiceLogs, request, &answer); err != nil {
		return ops.ServiceLog{}, err
	}
	// Keep line breaks and tabs, and drop what a terminal would act on.
	text := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			return r
		}
		return -1
	}, strings.ToValidUTF8(answer.Text, "\uFFFD"))
	if len(text) > 256<<10 {
		text, answer.Cut = text[len(text)-(256<<10):], true
	}
	return ops.ServiceLog{Unit: unit, Text: text, Cut: answer.Cut}, nil
}
