package hosts

import (
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/trust"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

//go:embed install.sh
var installScript []byte

// AgentHandler answers the agent port. It must be served with TLSConfig,
// and directly: a reverse proxy in front of it would end the encryption
// early, and neither side could check the other's key any more.
func (s *Service) AgentHandler() http.Handler {
	mux := http.NewServeMux()
	// Open to anyone who can reach the port: what an installer needs before
	// its server has a key. Neither holds a secret.
	mux.HandleFunc("GET /agent/v1/install.sh", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(installScript)
	})
	mux.HandleFunc("GET /agent/v1/agent/{arch}", s.download)
	mux.HandleFunc("GET /agent/v1/signature/{arch}", s.download)
	mux.HandleFunc("POST /agent/v1/enrol", s.handleEnrol)
	mux.HandleFunc("POST /agent/v1/poll", s.known(s.poll))
	mux.HandleFunc("POST /agent/v1/result", s.known(s.result))
	return mux
}

func answer(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(value)
}

func refuse(w http.ResponseWriter, code int, err error) {
	answer(w, code, map[string]string{"error": err.Error()})
}

func read(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(into); err != nil {
		refuse(w, http.StatusBadRequest, errors.New("the request could not be read"))
		return false
	}
	return true
}

// callerPin returns the fingerprint of the key that the caller proved it
// holds while the connection was set up. It is empty if it showed no key.
func callerPin(r *http.Request) string {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return ""
	}
	return trust.PinOfCert(r.TLS.PeerCertificates[0])
}

func (s *Service) download(w http.ResponseWriter, r *http.Request) {
	arch := r.PathValue("arch")
	if !slices.Contains(Architectures, arch) {
		http.Error(w, "IBRAMENU has no agent for this CPU architecture.", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	file := s.agentFile(arch)
	if strings.HasPrefix(r.URL.Path, "/agent/v1/signature/") {
		// The project's signature for that program. Agents check it
		// themselves before they update, so IBRAMENU only passes it on.
		file += ".sig"
	}
	http.ServeFile(w, r, file)
}

func (s *Service) handleEnrol(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code, Name string }
	if !read(w, r, &in) {
		return
	}
	pin := callerPin(r)
	if pin == "" {
		refuse(w, http.StatusUnauthorized, errors.New("no key was presented"))
		return
	}
	host, user, err := s.enrol(r.Context(), r.RemoteAddr, pin, in.Code, in.Name)
	switch {
	case errors.Is(err, errTooMany):
		refuse(w, http.StatusTooManyRequests, err)
	case errors.Is(err, errEnrolled):
		refuse(w, http.StatusConflict, err)
	case errors.Is(err, errCode):
		slog.Warn("a Linux server presented a wrong code", "address", r.RemoteAddr)
		refuse(w, http.StatusForbidden, err)
	case err != nil:
		slog.Error("a Linux server could not be added", "error", err)
		refuse(w, http.StatusInternalServerError, errors.New("the server could not save this host"))
	default:
		slog.Info("audit", "user", user, "action", "add Linux server", "target", host.Name, "result", "ok", "address", r.RemoteAddr)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer cancel()
		if err := store.Record(ctx, s.db, user, "add Linux server", host.Name, "ok"); err != nil {
			slog.Error("the audit log could not be written", "error", err)
		}
		answer(w, http.StatusOK, map[string]int64{"id": host.ID})
	}
}

// known wraps what only an agent with an enrolled key may call.
func (s *Service) known(next func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var id int64
		pin := callerPin(r)
		err := errUnknown
		if pin != "" {
			err = s.db.QueryRowContext(r.Context(), "SELECT id FROM linux_hosts WHERE key_pin = ?", pin).Scan(&id)
		}
		switch {
		case errors.Is(err, sql.ErrNoRows), errors.Is(err, errUnknown):
			refuse(w, http.StatusUnauthorized, errUnknown)
		case err != nil:
			slog.Error("an agent could not be looked up", "error", err)
			refuse(w, http.StatusInternalServerError, errors.New("the server could not look up this host"))
		default:
			next(w, r, id)
		}
	}
}

// poll is the call an agent makes for work. It also says that the agent is
// alive, which version it is, and what its server allows.
func (s *Service) poll(w http.ResponseWriter, r *http.Request, id int64) {
	var in struct {
		Version       string
		Limits        ops.Limits
		Note          string
		PolicyProblem string
		// Running is nil for an agent from before it reported its changes.
		Running *[]string
		Machine string
	}
	if !read(w, r, &in) {
		return
	}
	// What an agent says about itself is kept in a fixed form.
	for _, level := range []*string{&in.Limits.System, &in.Limits.Services, &in.Limits.Docker} {
		parsed, _ := ops.ParseLevel(*level)
		*level = parsed.String()
	}
	limits, _ := json.Marshal(in.Limits)
	if in.Version != "" {
		in.Version = cleanName(in.Version)
	}
	if in.Note != "" {
		in.Note = cut(strings.Join(strings.Fields(cleanOutput(in.Note, 2000)), " "), 400)
	}
	if in.PolicyProblem != "" {
		in.PolicyProblem = cleanLine(in.PolicyProblem, 400)
	}
	now := s.now()
	var factsAt int64
	var before, marks string
	var clashAt int64
	// The version and the marks are read and written in one go, so that
	// two machines that call at the same moment can't both miss each other.
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err == nil {
		defer tx.Rollback()
		err = tx.QueryRowContext(r.Context(), "SELECT agent_version, machine_marks, clash_at FROM linux_hosts WHERE id = ?", id).Scan(&before, &marks, &clashAt)
	}
	if err == nil {
		var clash bool
		if marks, clash = noteMark(marks, in.Machine, now); clash {
			clashAt = now.Unix()
		}
		err = tx.QueryRowContext(r.Context(),
			`UPDATE linux_hosts SET last_seen = ?, agent_version = ?, limits = ?, agent_note = ?, policy_problem = ?, machine_marks = ?, clash_at = ?
			WHERE id = ? RETURNING facts_at`,
			now.Unix(), in.Version, string(limits), in.Note, in.PolicyProblem, marks, clashAt, id).Scan(&factsAt)
	}
	if err == nil {
		err = tx.Commit()
	}
	if errors.Is(err, sql.ErrNoRows) {
		refuse(w, http.StatusUnauthorized, errUnknown) // removed a moment ago
		return
	}
	if r.Context().Err() != nil {
		return // the agent has gone
	}
	if err != nil {
		slog.Error("an agent's call could not be saved", "error", err)
		refuse(w, http.StatusServiceUnavailable, errors.New("the server could not save this call"))
		return
	}
	clashing := clashes(clashAt, now)
	if !clashing {
		s.endLost(r.Context(), id, in.Running, before, in.Version)
	}

	wake := make(chan struct{}, 1)
	s.mu.Lock()
	s.wake[id] = wake
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.wake[id] == wake {
			delete(s.wake, id)
		}
		s.mu.Unlock()
	}()
	// An agent that only wants to know whether it is still welcome, such as
	// a new version on trial, asks not to be kept waiting.
	hold := s.pollWait
	if r.URL.Query().Get("wait") == "0" {
		hold = 0
	}
	timer := time.NewTimer(hold)
	defer timer.Stop()
	for {
		s.mu.Lock()
		for old, r := range s.requests {
			if now.Sub(r.at) > requestLife {
				delete(s.requests, old)
			}
		}
		var next *request
		s.mu.Unlock()
		// A change that a person asked for comes first, then their questions.
		// While two machines share this key, neither gets a change: nobody
		// could say which of them it would land on.
		var job *request
		if !clashing {
			if job, err = s.nextJob(r.Context(), id); err != nil {
				slog.Error("the jobs of a Linux server could not be read", "error", err)
			}
		}
		if job != nil {
			answer(w, http.StatusOK, map[string]any{"id": job.id, "request": job.req})
			return
		}
		// An agent that has gone must not take a question with it: the
		// question stays for the agent's next call.
		if r.Context().Err() != nil {
			return
		}
		s.mu.Lock()
		if queue := s.queue[id]; len(queue) > 0 {
			// What a person is waiting for comes first.
			next, s.queue[id] = &queue[0], queue[1:]
		} else if now.Sub(time.Unix(factsAt, 0)) >= factsLife {
			next = &request{id: rand.Text(), host: id, req: ops.Request{Op: ops.SystemInfo}, at: now}
			// Do not ask again until this answer is due, even if it never comes.
			factsAt = now.Unix()
			if _, err := s.db.ExecContext(r.Context(), "UPDATE linux_hosts SET facts_at = ? WHERE id = ?", factsAt, id); err != nil {
				slog.Error("a Linux server could not be updated", "error", err)
			}
		}
		if next != nil {
			s.requests[next.id] = *next
		}
		s.mu.Unlock()
		if next != nil {
			answer(w, http.StatusOK, map[string]any{"id": next.id, "request": next.req})
			return
		}
		// Nothing to do: keep the call open for a while, so that the agent
		// is known to be there without calling over and over.
		select {
		case <-wake:
		case <-timer.C:
			w.WriteHeader(http.StatusNoContent)
			return
		case <-r.Context().Done():
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
}

// result takes an agent's answer to a request that was sent to it.
func (s *Service) result(w http.ResponseWriter, r *http.Request, id int64) {
	var in struct {
		ID     string
		Result ops.Result
	}
	if !read(w, r, &in) {
		return
	}
	s.mu.Lock()
	sent, ok := s.requests[in.ID]
	// An agent can only answer what it was asked itself.
	if ok = ok && sent.host == id; ok {
		delete(s.requests, in.ID)
	}
	s.mu.Unlock()
	if !ok {
		// Changes are saved, so their answers are also taken after a restart.
		if done, err := s.jobResult(r.Context(), id, in.ID, in.Result); err != nil {
			slog.Error("the answer of a Linux server could not be saved", "error", err)
			refuse(w, http.StatusInternalServerError, errors.New("the server could not save the answer"))
		} else if done {
			w.WriteHeader(http.StatusNoContent)
		} else {
			refuse(w, http.StatusNotFound, errRequest)
		}
		return
	}
	if sent.reply != nil {
		// Someone is waiting for this answer. They check what is in it.
		sent.reply <- in.Result
		w.WriteHeader(http.StatusNoContent)
		return
	}

	facts, problem := "", ""
	switch {
	case in.Result.OK:
		// Only the facts that IBRAMENU knows are kept, in its own form.
		var parsed ops.SystemFacts
		if err := json.Unmarshal(in.Result.Data, &parsed); err != nil {
			problem = "Couldn't read the agent's response."
			break
		}
		parsed.Hostname, parsed.OS = cleanName(parsed.Hostname), cleanName(parsed.OS)
		parsed.OSID, parsed.OSVersion = cleanName(parsed.OSID), cleanName(parsed.OSVersion)
		parsed.Kernel, parsed.Arch = cleanName(parsed.Kernel), cleanName(parsed.Arch)
		if parsed.Virtualization != "" {
			parsed.Virtualization = cleanName(parsed.Virtualization)
		}
		parsed.MACs = slices.DeleteFunc(parsed.MACs, func(mac string) bool { return !ops.ValidMAC(mac) })
		parsed.Disks = cleanDisks(parsed.Disks)
		if len(parsed.MACs) > ops.MaxMACs {
			parsed.MACs = parsed.MACs[:ops.MaxMACs]
		}
		raw, _ := json.Marshal(parsed)
		facts = string(raw)
	case in.Result.Code == ops.CodeRefused:
		// The server's own limit. The list shows it from the limits.
	default:
		problem = cleanName(in.Result.Error)
		if runes := []rune(problem); len(runes) > maxProblem {
			problem = string(runes[:maxProblem])
		}
	}
	if _, err := s.db.ExecContext(r.Context(), "UPDATE linux_hosts SET facts = ?, facts_at = ?, facts_problem = ? WHERE id = ?",
		facts, s.now().Unix(), problem, id); err != nil {
		slog.Error("a Linux server could not be updated", "error", err)
		refuse(w, http.StatusInternalServerError, errors.New("the server could not save the answer"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// cleanDisks keeps what an agent may say about its file systems: a short
// list of places with sizes that make sense.
func cleanDisks(disks []ops.Disk) []ops.Disk {
	var out []ops.Disk
	for _, d := range disks {
		mount := clean(d.Mount, 200)
		if len(out) == ops.MaxDisks || !strings.HasPrefix(mount, "/") || d.Total <= 0 || d.Used < 0 || d.Used > d.Total {
			continue
		}
		if d.Files <= 0 || d.FilesUsed < 0 || d.FilesUsed > d.Files {
			d.Files, d.FilesUsed = 0, 0
		}
		out = append(out, ops.Disk{Mount: mount, Type: clean(d.Type, 20), Total: d.Total, Used: d.Used, Files: d.Files, FilesUsed: d.FilesUsed})
	}
	return out
}
