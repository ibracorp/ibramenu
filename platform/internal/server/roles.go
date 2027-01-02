package server

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
)

// route is one address of the API and the least role that may use it.
type route struct {
	pattern string
	role    auth.Role
}

// route adds an address to the API. Every address says who may use it, so a
// new one can't be forgotten: a viewer looks, an operator also runs what is
// connected, and an administrator may do everything. The role is checked
// here, on the server, for every request. What the web interface hides is
// only there to be helpful.
func (s *server) route(mux *http.ServeMux, role auth.Role, pattern string, handler http.HandlerFunc) {
	s.routes = append(s.routes, route{pattern, role})
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if !signedInUser(r).Role.Allows(role) {
			s.forbid(w, r, "")
			return
		}
		handler(w, r)
	})
}

// adminOnly is for the few addresses where the request itself decides who
// may ask: an operator may take a snapshot but not delete one, and update an
// app but not install one. what names the refused part, such as "delete
// snapshots". It answers the request itself when the person may not.
func (s *server) adminOnly(w http.ResponseWriter, r *http.Request, what string) bool {
	if signedInUser(r).Role.Allows(auth.Admin) {
		return true
	}
	s.forbid(w, r, what)
	return false
}

// forbid answers someone whose role is not enough. A refused change leaves a trace: the
// web interface doesn't offer what a person may not do, so whoever gets here
// asked the server directly.
func (s *server) forbid(w http.ResponseWriter, r *http.Request, what string) {
	user := signedInUser(r)
	if r.Method != http.MethodGet {
		// The address is the person's own text, so only its start is kept:
		// the log is not a place to fill up.
		path := []rune(r.URL.Path)
		if len(path) > 200 {
			path = append(path[:200], '…')
		}
		switch listed, first := s.refusals.next(user.ID, time.Now()); {
		case listed:
			s.record(r, user.Name, "use "+r.Method+" "+string(path), "IBRAMENU", "refused: the account is "+user.Role.Word())
		case first:
			s.record(r, user.Name, "use what the account may not", "IBRAMENU", fmt.Sprintf("refused: more than %d refused requests in %d minutes. The rest is in the server's log for now.",
				refusalsListed, int(refusalsEvery/time.Minute)))
		default:
			slog.Info("a request was refused and not listed", "user", user.Name, "method", r.Method, "path", string(path), "address", r.RemoteAddr)
		}
	}
	message := "Your account is " + user.Role.Word() + ", so it can't do that. Ask an administrator."
	if what != "" {
		message = "Your account is " + user.Role.Word() + ", so it can't " + what + ". Ask an administrator."
	}
	writeJSON(w, http.StatusForbidden, problem{message})
}

// refusals limits how many refused requests of one account are written to
// the audit log. Every signed-in person can cause such a line, also a
// viewer, and the log is not theirs to fill and bury other lines in: past
// the limit, one line says that more follow, and the rest is only in the
// server's log until the time is up. Each account is counted by itself, so
// that one account can't hide what another does.
type refusals struct {
	mu     sync.Mutex
	counts map[int64]*refusalCount
}

type refusalCount struct {
	since time.Time
	count int
}

const (
	refusalsListed = 20
	refusalsEvery  = 10 * time.Minute
)

// next reports whether an account's next refused request is listed, and
// whether it is the first one that is not.
func (f *refusals) next(account int64, now time.Time) (listed, first bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.counts == nil {
		f.counts = map[int64]*refusalCount{}
	}
	c := f.counts[account]
	if c == nil || now.Sub(c.since) >= refusalsEvery {
		// Counts whose time is up go, so the list stays as short as the
		// number of accounts that were refused lately.
		for id, old := range f.counts {
			if now.Sub(old.since) >= refusalsEvery {
				delete(f.counts, id)
			}
		}
		c = &refusalCount{since: now}
		f.counts[account] = c
	}
	c.count++
	return c.count <= refusalsListed, c.count == refusalsListed+1
}

func (s *server) listPeople(w http.ResponseWriter, r *http.Request) {
	people, err := s.auth.People(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"people": people})
}

// confirmedFor checks the administrator's own password again before a
// change to the accounts, and their two-factor code if they use them, so
// that neither an open browser nor a stolen password alone can hand out
// access. It answers the request itself if the check fails.
func (s *server) confirmedFor(w http.ResponseWriter, r *http.Request, action, password, code string) bool {
	user := signedInUser(r)
	err := s.auth.ConfirmFully(r.Context(), r.RemoteAddr, user, password, code)
	if err == nil {
		return true
	}
	s.refused(r, user, action, err)
	writeError(w, r, err)
	return false
}

// addPerson creates an account for someone else.
func (s *server) addPerson(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name        string    `json:"name"`
		Role        auth.Role `json:"role"`
		NewPassword string    `json:"newPassword"`
		Password    string    `json:"password"`
		Code        string    `json:"code"`
	}
	if !readJSON(w, r, &in) || !s.confirmedFor(w, r, "add an account", in.Password, in.Code) {
		return
	}
	person, err := s.auth.AddPerson(r.Context(), in.Name, in.Role, in.NewPassword)
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.record(r, signedInUser(r).Name, "add an account", person.Name+" ("+string(person.Role)+")", "ok")
	writeJSON(w, http.StatusOK, person)
}

func personID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, auth.ErrNoUser
	}
	return id, nil
}

// setPersonRole changes what someone else may do.
func (s *server) setPersonRole(w http.ResponseWriter, r *http.Request) {
	id, err := personID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var in struct {
		Role     auth.Role `json:"role"`
		Password string    `json:"password"`
		Code     string    `json:"code"`
	}
	if !readJSON(w, r, &in) || !s.confirmedFor(w, r, "change a role", in.Password, in.Code) {
		return
	}
	person, err := s.auth.SetRole(r.Context(), signedInUser(r), id, in.Role)
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.record(r, signedInUser(r).Name, "change a role", person.Name+" ("+string(person.Role)+")", "ok")
	writeJSON(w, http.StatusOK, person)
}

// resetPerson gives someone else a new password, turns their two-factor
// codes off and signs them out.
func (s *server) resetPerson(w http.ResponseWriter, r *http.Request) {
	id, err := personID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var in struct {
		NewPassword string `json:"newPassword"`
		Password    string `json:"password"`
		Code        string `json:"code"`
	}
	if !readJSON(w, r, &in) || !s.confirmedFor(w, r, "reset a password", in.Password, in.Code) {
		return
	}
	name, err := s.auth.ResetPerson(r.Context(), signedInUser(r), id, in.NewPassword)
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.record(r, signedInUser(r).Name, "reset a password", name, "ok")
	writeJSON(w, http.StatusOK, struct{}{})
}

// removePerson deletes someone else's account.
func (s *server) removePerson(w http.ResponseWriter, r *http.Request) {
	id, err := personID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var in struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !readJSON(w, r, &in) || !s.confirmedFor(w, r, "remove an account", in.Password, in.Code) {
		return
	}
	name, err := s.auth.RemovePerson(r.Context(), signedInUser(r), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.record(r, signedInUser(r).Name, "remove an account", name, "ok")
	writeJSON(w, http.StatusOK, struct{}{})
}
