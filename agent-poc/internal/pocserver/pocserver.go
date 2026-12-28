// Package pocserver is a stand-in for the part of the IBRAMENU server that
// agents talk to. It keeps only what the proof of concept needs: single-use
// codes, the list of agents with their keys, and a queue of requests.
package pocserver

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/ibracorp/ibramenu/agent-poc/internal/ops"
	"github.com/ibracorp/ibramenu/agent-poc/internal/trust"
)

// Agent is one enrolled host.
type Agent struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Pin      string    `json:"pin"` // fingerprint of the agent's public key
	Revoked  bool      `json:"revoked"`
	LastSeen time.Time `json:"last_seen"`
	Version  string    `json:"version"`
	Level    string    `json:"level"`
}

// Job states.
const (
	Queued = "queued"
	Sent   = "sent"
	Done   = "done"
)

// Job is one request for one agent.
type Job struct {
	ID      string      `json:"id"`
	Agent   string      `json:"agent"`
	Request ops.Request `json:"request"`
	State   string      `json:"state"`
	Result  *ops.Result `json:"result,omitempty"`
}

type saved struct {
	Agents map[string]*Agent    `json:"agents"`
	Codes  map[string]time.Time `json:"codes"` // hash of the code, and when it expires
	Jobs   map[string]*Job      `json:"jobs"`
	Order  []string             `json:"order"`
}

// Server holds the state. Create one with Open.
type Server struct {
	CodeTTL  time.Duration
	PollWait time.Duration
	// ReleaseDir holds releases as <version>/binary, manifest.json, manifest.sig.
	ReleaseDir string

	mu       sync.Mutex
	path     string
	st       saved
	wake     map[string]chan struct{}
	failures []time.Time
}

// Open loads the state file in dir, or starts empty.
func Open(dir string) (*Server, error) {
	s := &Server{
		CodeTTL: 15 * time.Minute, PollWait: 20 * time.Second,
		ReleaseDir: filepath.Join(dir, "releases"),
		path:       filepath.Join(dir, "state.json"),
		wake:       map[string]chan struct{}{},
		st:         saved{Agents: map[string]*Agent{}, Codes: map[string]time.Time{}, Jobs: map[string]*Job{}},
	}
	raw, err := os.ReadFile(s.path)
	if err == nil {
		err = json.Unmarshal(raw, &s.st)
	} else if os.IsNotExist(err) {
		err = nil
	}
	return s, err
}

// save writes the state. Callers hold the lock.
func (s *Server) save() {
	raw, _ := json.MarshalIndent(s.st, "", " ")
	tmp := s.path + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		os.Rename(tmp, s.path)
	}
}

func random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
}

func hashCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// NewCode makes a single-use enrolment code. Only its hash is kept.
func (s *Server) NewCode() (string, time.Time) {
	code := random(15) // 120 bits
	expires := time.Now().Add(s.CodeTTL)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st.Codes[hashCode(code)] = expires
	s.save()
	return code, expires
}

// Revoke stops an agent from being served.
func (s *Server) Revoke(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.st.Agents[id]
	if ok {
		a.Revoked = true
		s.save()
		s.signal(id)
	}
	return ok
}

// Submit queues a request for an agent.
func (s *Server) Submit(agent string, req ops.Request) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.st.Agents[agent]; !ok {
		return "", false
	}
	id := random(10)
	s.st.Jobs[id] = &Job{ID: id, Agent: agent, Request: req, State: Queued}
	s.st.Order = append(s.st.Order, id)
	s.save()
	s.signal(agent)
	return id, true
}

func (s *Server) signal(agent string) {
	if ch, ok := s.wake[agent]; ok {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func readJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(into); err != nil && err != io.EOF {
		fail(w, http.StatusBadRequest, "the request is not valid JSON")
		return false
	}
	return true
}

// callerPin returns the fingerprint of the key the client proved it holds.
func callerPin(r *http.Request) string {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return ""
	}
	return trust.PinOfCert(r.TLS.PeerCertificates[0])
}

// known finds the agent that owns the caller's key. Callers hold the lock.
func (s *Server) known(pin string) *Agent {
	for _, a := range s.st.Agents {
		if trust.SamePin(a.Pin, pin) {
			return a
		}
	}
	return nil
}

// authed wraps a handler that only an enrolled, unrevoked agent may call.
func (s *Server) authed(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pin := callerPin(r)
		s.mu.Lock()
		a := s.known(pin)
		var id string
		var revoked bool
		if a != nil {
			id, revoked = a.ID, a.Revoked
		}
		s.mu.Unlock()
		switch {
		case pin == "" || a == nil:
			fail(w, http.StatusUnauthorized, "this key is not enrolled")
		case revoked:
			fail(w, http.StatusForbidden, "this agent was revoked")
		default:
			next(w, r, id)
		}
	}
}

// AgentHandler serves the agent port. It must run behind trust.ServerConfig.
func (s *Server) AgentHandler() http.Handler {
	mux := http.NewServeMux()
	// Public: what an installer needs before the host has a key. The real
	// server would offer the agent program and its install script here.
	mux.HandleFunc("GET /agent/v1/hello", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"service": "ibramenu agent port"})
	})
	mux.HandleFunc("POST /agent/v1/enrol", s.enrol)
	mux.HandleFunc("POST /agent/v1/poll", s.authed(s.poll))
	mux.HandleFunc("POST /agent/v1/result", s.authed(s.result))
	mux.HandleFunc("GET /agent/v1/release/{version}/{file}", s.authed(s.release))
	return mux
}

func (s *Server) enrol(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code, Name string }
	if !readJSON(w, r, &in) {
		return
	}
	pin := callerPin(r)
	if pin == "" {
		fail(w, http.StatusUnauthorized, "no key was presented")
		return
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	// Slow down guessing: at most ten wrong codes a minute, from anyone.
	recent := s.failures[:0]
	for _, t := range s.failures {
		if now.Sub(t) < time.Minute {
			recent = append(recent, t)
		}
	}
	s.failures = recent
	if len(s.failures) >= 10 {
		fail(w, http.StatusTooManyRequests, "too many wrong codes, wait a minute")
		return
	}
	if s.known(pin) != nil {
		fail(w, http.StatusConflict, "this key is already enrolled")
		return
	}
	h := hashCode(in.Code)
	expires, ok := s.st.Codes[h]
	// Used or not, a code is gone once someone presents it.
	delete(s.st.Codes, h)
	if !ok || now.After(expires) {
		s.failures = append(s.failures, now)
		s.save()
		fail(w, http.StatusForbidden, "the code is wrong, used or expired")
		return
	}
	if len(in.Name) > 100 {
		in.Name = in.Name[:100]
	}
	a := &Agent{ID: random(8), Name: in.Name, Pin: pin, LastSeen: now}
	s.st.Agents[a.ID] = a
	s.save()
	writeJSON(w, http.StatusOK, map[string]string{"id": a.ID})
}

func (s *Server) poll(w http.ResponseWriter, r *http.Request, id string) {
	var in struct{ Version, Level string }
	if !readJSON(w, r, &in) {
		return
	}
	s.mu.Lock()
	a := s.st.Agents[id]
	a.LastSeen, a.Version, a.Level = time.Now(), in.Version, in.Level
	ch, ok := s.wake[id]
	if !ok {
		ch = make(chan struct{}, 1)
		s.wake[id] = ch
	}
	s.mu.Unlock()

	deadline := time.After(s.PollWait)
	for {
		s.mu.Lock()
		if s.st.Agents[id].Revoked {
			s.mu.Unlock()
			fail(w, http.StatusForbidden, "this agent was revoked")
			return
		}
		for _, jid := range s.st.Order {
			j := s.st.Jobs[jid]
			if j.Agent == id && j.State == Queued {
				// A request is handed out once. If the answer never comes,
				// it stays "sent" for a person to look at: restarting a
				// service twice by accident is worse than asking again.
				j.State = Sent
				s.save()
				s.mu.Unlock()
				writeJSON(w, http.StatusOK, map[string]any{"id": j.ID, "request": j.Request})
				return
			}
		}
		s.mu.Unlock()
		select {
		case <-ch:
		case <-deadline:
			w.WriteHeader(http.StatusNoContent)
			return
		case <-r.Context().Done():
			return
		}
	}
}

func (s *Server) result(w http.ResponseWriter, r *http.Request, id string) {
	var in struct {
		ID     string
		Result ops.Result
	}
	if !readJSON(w, r, &in) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.st.Jobs[in.ID]
	// An agent can only answer a request that was sent to it.
	if !ok || j.Agent != id || j.State != Sent {
		fail(w, http.StatusNotFound, "no such request is waiting for this agent")
		return
	}
	j.State, j.Result = Done, &in.Result
	s.save()
	w.WriteHeader(http.StatusNoContent)
}

var (
	versionRE = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	files     = map[string]bool{"binary": true, "manifest.json": true, "manifest.sig": true}
)

func (s *Server) release(w http.ResponseWriter, r *http.Request, _ string) {
	version, file := r.PathValue("version"), r.PathValue("file")
	if !versionRE.MatchString(version) || !files[file] {
		fail(w, http.StatusNotFound, "no such release file")
		return
	}
	http.ServeFile(w, r, filepath.Join(s.ReleaseDir, version, file))
}

// AdminHandler is the control side. In the real server these are actions of
// a signed-in administrator. Here a test script calls them over a local
// socket that is never on the network.
func (s *Server) AdminHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /codes", func(w http.ResponseWriter, r *http.Request) {
		code, expires := s.NewCode()
		writeJSON(w, http.StatusOK, map[string]any{"code": code, "expires": expires})
	})
	mux.HandleFunc("GET /agents", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		writeJSON(w, http.StatusOK, s.st.Agents)
	})
	mux.HandleFunc("POST /agents/{id}/revoke", func(w http.ResponseWriter, r *http.Request) {
		if !s.Revoke(r.PathValue("id")) {
			fail(w, http.StatusNotFound, "no such agent")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /jobs", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Agent   string
			Request ops.Request
		}
		if !readJSON(w, r, &in) {
			return
		}
		id, ok := s.Submit(in.Agent, in.Request)
		if !ok {
			fail(w, http.StatusNotFound, "no such agent")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"id": id})
	})
	mux.HandleFunc("GET /jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		j, ok := s.st.Jobs[r.PathValue("id")]
		if !ok {
			fail(w, http.StatusNotFound, "no such request")
			return
		}
		writeJSON(w, http.StatusOK, j)
	})
	return mux
}
