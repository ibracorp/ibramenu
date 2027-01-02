package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/alerts"
	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/backup"
	"github.com/ibracorp/ibramenu/platform/internal/guestlink"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/pbs"
	"github.com/ibracorp/ibramenu/platform/internal/provision"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/store"
	"github.com/ibracorp/ibramenu/platform/internal/updates"
)

const sessionCookie = "ibramenu_session"

// session is what the web interface knows about the person using it.
type session struct {
	// State is "setup", "signed-out" or "signed-in". The answer to a sign-in
	// can also be "code-needed": the password was right, and the two-factor
	// code is missing.
	State string `json:"state"`
	// Name and Version are only filled in for someone who is signed in.
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
	// Role is "admin", "operator" or "viewer". The web interface uses it to
	// leave out what the person may not do; the server decides on its own.
	Role auth.Role `json:"role,omitempty"`
	// Tour is "new" while the first look around still opens for this person,
	// and "guide" while the home page lists what is left to set up. It is
	// left out once they are done with both, which is the usual case.
	Tour string `json:"tour,omitempty"`
	// Update is a newer version of IBRAMENU that has been released, for
	// administrators: they are the ones who can install it. It is left out
	// when there is none, or when the check is turned off.
	Update *updates.Release `json:"update,omitempty"`
	// SignOutAfter is after how many minutes without the person doing
	// anything they are signed out. Left out when that is turned off.
	SignOutAfter int `json:"signOutAfter,omitempty"`
}

// sessionOf is the answer for someone who is signed in.
func (s *server) sessionOf(r *http.Request, user auth.User) session {
	answer := session{State: "signed-in", Name: user.Name, Version: s.version, Role: user.Role}
	// Signing in must not fail because of the tour.
	if state, err := s.auth.Tour(r.Context(), user); err != nil {
		slog.Warn("could not read how far someone is with the tour", "error", err)
	} else if state != auth.TourDone {
		answer.Tour = state
	}
	answer.SignOutAfter = int(s.auth.IdleLimit() / time.Minute)
	if newer, ok := s.updates.Newer(); ok && user.Role.Allows(auth.Admin) {
		answer.Update = &newer
	}
	return answer
}

func (s *server) getSession(w http.ResponseWriter, r *http.Request) {
	user, ok, err := s.user(r)
	switch {
	case err != nil:
		writeError(w, r, err)
	case ok:
		// Someone who signed in over plain HTTP, before this IBRAMENU used
		// HTTPS, has a cookie that their browser also sends unencrypted, for
		// example when they open an old bookmark. Over HTTPS it is sent
		// again here, marked so that it only ever travels encrypted. The
		// session itself still ends when it would have.
		if c, err := r.Cookie(sessionCookie); err == nil {
			if again := cookie(r, c.Value, int(auth.SessionLength.Seconds())); again.Secure {
				http.SetCookie(w, again)
			}
		}
		writeJSON(w, http.StatusOK, s.sessionOf(r, user))
	case s.auth.SetupCode() != "":
		writeJSON(w, http.StatusOK, session{State: "setup"})
	default:
		writeJSON(w, http.StatusOK, session{State: "signed-out"})
	}
}

func (s *server) setUp(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code, Name, Password string }
	if !readJSON(w, r, &in) {
		return
	}
	user, token, err := s.auth.SetUp(r.Context(), r.RemoteAddr, in.Code, in.Name, in.Password)
	s.signedIn(w, r, user, token, err)
}

func (s *server) signIn(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name, Password, Code string }
	if !readJSON(w, r, &in) {
		return
	}
	user, token, err := s.auth.SignIn(r.Context(), r.RemoteAddr, in.Name, in.Password, in.Code)
	var wrong auth.WrongPassword
	switch {
	case errors.Is(err, auth.ErrCodeNeeded):
		// The password was right. The web interface asks for the code and sends both again.
		writeJSON(w, http.StatusOK, session{State: "code-needed"})
		return
	case errors.Is(err, auth.ErrWrongTwoFactor):
		// Worth a trace: whoever tried this knows the password.
		s.record(r, strings.TrimSpace(in.Name), "sign in", "IBRAMENU", "refused: wrong two-factor code, from "+callerOf(r))
	case errors.As(err, &wrong):
		s.recordWrongPassword(r, wrong)
		if wrong.Guessing {
			s.guessing(r, wrong.Account)
		}
	}
	s.signedIn(w, r, user, token, err)
}

// callerOf is the address a request came from, without its port.
func callerOf(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// wrongSignIns limits how many wrong passwords are written to the audit
// log. Anyone who can open the sign-in page can cause such a line, and the
// log is not theirs to fill: past the limit, one line says that more
// follow, and the rest is only in the server's log until the time is up.
type wrongSignIns struct {
	mu    sync.Mutex
	since time.Time
	count int
}

const (
	wrongSignInsListed = 30
	wrongSignInsEvery  = 10 * time.Minute
)

// next reports whether the next wrong password is listed, and whether it
// is the first one that is not.
func (w *wrongSignIns) next(now time.Time) (listed, first bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if now.Sub(w.since) >= wrongSignInsEvery {
		w.since, w.count = now, 0
	}
	w.count++
	return w.count <= wrongSignInsListed, w.count == wrongSignInsListed+1
}

// recordWrongPassword puts a wrong password at sign-in into the audit log,
// so that the Activity page shows that someone is guessing, and from where.
// The name is the account's own. A name without an account is not kept:
// people type their password into the wrong box.
func (s *server) recordWrongPassword(r *http.Request, wrong auth.WrongPassword) {
	listed, first := s.wrongSignIns.next(time.Now())
	switch {
	case listed && wrong.Account != "":
		s.record(r, wrong.Account, "sign in", "IBRAMENU", "refused: wrong password, from "+callerOf(r))
	case listed:
		s.record(r, "unknown", "sign in", "IBRAMENU", "refused: no account has the name that was typed, from "+callerOf(r))
	case first:
		s.record(r, "unknown", "sign in", "IBRAMENU", fmt.Sprintf("refused: more than %d wrong passwords in %d minutes. The rest is in the server's log for now.",
			wrongSignInsListed, int(wrongSignInsEvery/time.Minute)))
	}
}

// guessing says, once for each bout of it, that someone is guessing the
// password of an account: in the audit log whatever else is listed there,
// and to the places that alerts go to.
func (s *server) guessing(r *http.Request, account string) {
	s.record(r, account, "sign in", "IBRAMENU", "refused: many wrong passwords for this account in the last hour. Tries from addresses that never signed in to it are now held back.")
	s.alerts.Raise(r.Context(), alerts.Event{Kind: alerts.SignIn, Level: alerts.Problem, Title: "Someone may be guessing the password of " + account,
		Lines: []string{
			"This account got many wrong passwords in the last hour, the latest from " + callerOf(r) + ".",
			"Tries from addresses that never signed in to it are now held back to one a minute. Signing in from where you did before works as usual.",
			"If this wasn't you: the Activity page lists where the tries come from. Give the account a long password and two-factor codes, and don't leave IBRAMENU open to the internet.",
		}})
}

func (s *server) signedIn(w http.ResponseWriter, r *http.Request, user auth.User, token string, err error) {
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.record(r, user.Name, "sign in", "IBRAMENU", "ok")
	http.SetCookie(w, cookie(r, token, int(auth.SessionLength.Seconds())))
	writeJSON(w, http.StatusOK, s.sessionOf(r, user))
}

func (s *server) signOut(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := s.auth.SignOut(r.Context(), c.Value); err != nil {
			writeError(w, r, err)
			return
		}
	}
	http.SetCookie(w, cookie(r, "", -1))
	writeJSON(w, http.StatusOK, session{State: "signed-out"})
}

// signedInOnly protects everything in the API that is not public.
func (s *server) signedInOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, ok, err := s.user(r); err != nil {
			writeError(w, r, err)
		} else if !ok {
			writeJSON(w, http.StatusUnauthorized, problem{"Sign in first."})
		} else {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, user)))
		}
	})
}

type userKey struct{}

// signedInUser returns who makes a request that passed signedInOnly.
func signedInUser(r *http.Request) auth.User {
	user, _ := r.Context().Value(userKey{}).(auth.User)
	return user
}

// record adds a line to the audit log: who did what, to which system, and the result.
func (s *server) record(r *http.Request, user, action, target, result string) {
	slog.Info("audit", "user", user, "action", action, "target", target, "result", result, "address", r.RemoteAddr)
	// The request may be over before this is saved, so it gets time of its own.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	if err := store.Record(ctx, s.db, user, action, target, result); err != nil {
		slog.Error("the audit log could not be written", "error", err)
	}
}

func (s *server) user(r *http.Request) (auth.User, bool, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return auth.User{}, false, nil
	}
	return s.auth.Session(r.Context(), c.Value, personActed(r))
}

// activeHeader is how the web interface says that the person clicked, typed
// or moved since its last request.
const activeHeader = "X-Ibramenu-Active"

// personActed reports whether a request shows that a person is there. A
// request that changes something does, and so does one that the web
// interface marks. The pages also ask by themselves every few seconds, for
// as long as they are open: those must not keep someone signed in who
// walked away (IBRAMENU_SIGN_OUT_AFTER_MINUTES).
func personActed(r *http.Request) bool {
	return r.Method != http.MethodGet && r.Method != http.MethodHead || r.Header.Get(activeHeader) == "1"
}

func cookie(r *http.Request, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true, // scripts in the page cannot read it
		SameSite: http.SameSiteStrictMode,
		// A reverse proxy with HTTPS says so in this header. If someone else
		// sends it, the only effect is on their own cookie.
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	}
}

// problem is the answer when something went wrong. Error is shown to the person.
type problem struct {
	Error string `json:"error"`
}

func readJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, problem{"The request must be JSON."})
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{"Couldn't read the request."})
		return false
	}
	return true
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var wait auth.TooManyAttempts
	if scheduleProblem(w, err) || alertProblem(w, err) {
		return
	}
	switch {
	case errors.As(err, &wait):
		slog.Warn("too many wrong attempts", "address", r.RemoteAddr)
		writeJSON(w, http.StatusTooManyRequests, problem{err.Error()})
	case errors.Is(err, auth.ErrWrongCode), errors.Is(err, auth.ErrWrongPassword), errors.Is(err, auth.ErrNotConfirmed),
		errors.Is(err, auth.ErrWrongTwoFactor):
		slog.Warn("someone gave a wrong password or code", "address", r.RemoteAddr)
		writeJSON(w, http.StatusForbidden, problem{err.Error()})
	case errors.Is(err, auth.ErrNoUser):
		writeJSON(w, http.StatusNotFound, problem{err.Error()})
	case errors.Is(err, auth.ErrNameTaken), errors.Is(err, auth.ErrLastAdmin), errors.Is(err, auth.ErrOwnRole),
		errors.Is(err, auth.ErrOwnRemove), errors.Is(err, auth.ErrOwnReset):
		writeJSON(w, http.StatusConflict, problem{err.Error()})
	case errors.Is(err, auth.ErrName), errors.Is(err, auth.ErrPassword), errors.Is(err, auth.ErrSamePassword), errors.Is(err, auth.ErrRole),
		errors.Is(err, auth.ErrTour):
		writeJSON(w, http.StatusUnprocessableEntity, problem{err.Error()})
	case errors.Is(err, proxmox.ErrNotFound), errors.Is(err, hosts.ErrNotFound), errors.Is(err, proxmox.ErrNoGuest), errors.Is(err, proxmox.ErrNoSnapshot),
		errors.Is(err, pbs.ErrNotFound), errors.Is(err, pbs.ErrNoStore), errors.Is(err, proxmox.ErrNoJob):
		writeJSON(w, http.StatusNotFound, problem{err.Error()})
	case errors.Is(err, proxmox.ErrBusy), errors.Is(err, proxmox.ErrRunning), errors.Is(err, proxmox.ErrNotRunning),
		errors.Is(err, proxmox.ErrSnapshotExists), errors.As(err, new(proxmox.CantSnapshot)),
		errors.Is(err, proxmox.ErrOwnRollback), errors.Is(err, proxmox.ErrOwnStopBackup), errors.As(err, new(proxmox.InstallRunning)),
		errors.Is(err, proxmox.ErrJobEnded), errors.Is(err, proxmox.ErrJobStarting), errors.Is(err, proxmox.ErrCertSame), errors.Is(err, proxmox.ErrCertMoved):
		writeJSON(w, http.StatusConflict, problem{err.Error()})
	case errors.Is(err, hosts.ErrBusy), errors.Is(err, hosts.ErrPatchRunning), errors.Is(err, hosts.ErrPatchEnded),
		errors.Is(err, hosts.ErrAgentRunning), errors.Is(err, hosts.ErrAgentNone), errors.Is(err, hosts.ErrAgentEnded), errors.Is(err, hosts.ErrAgentPatch),
		errors.Is(err, hosts.ErrPatchAgents):
		writeJSON(w, http.StatusConflict, problem{err.Error()})
	case errors.As(err, new(hosts.NotAllowed)):
		writeJSON(w, http.StatusForbidden, problem{err.Error()})
	case errors.Is(err, hosts.ErrNotConnected), errors.Is(err, hosts.ErrNoAnswer):
		writeJSON(w, http.StatusBadGateway, problem{err.Error()})
	case errors.Is(err, provision.ErrNotFound):
		writeJSON(w, http.StatusNotFound, problem{err.Error()})
	case errors.Is(err, provision.ErrBusy), errors.Is(err, provision.ErrNotFailed), errors.Is(err, provision.ErrNotUnderWay), errors.Is(err, proxmox.ErrIDTaken):
		writeJSON(w, http.StatusConflict, problem{err.Error()})
	case errors.Is(err, backup.ErrTooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, problem{err.Error()})
	case backup.ForPerson(err):
		writeJSON(w, http.StatusUnprocessableEntity, problem{err.Error()})
	case provision.ForPerson(err):
		writeJSON(w, http.StatusUnprocessableEntity, problem{err.Error()})
	case errors.Is(err, pbs.ErrExists):
		writeJSON(w, http.StatusConflict, problem{err.Error()})
	case errors.Is(err, guestlink.ErrNoMatch):
		writeJSON(w, http.StatusConflict, problem{err.Error()})
	case proxmox.ForPerson(err), hosts.ForPerson(err), pbs.ForPerson(err), guestlink.ForPerson(err):
		writeJSON(w, http.StatusUnprocessableEntity, problem{err.Error()})
	case errors.Is(err, auth.ErrAlreadySetUp), errors.Is(err, auth.ErrTwoFactorOn), errors.Is(err, auth.ErrTwoFactorOff),
		errors.Is(err, auth.ErrNoSetup):
		writeJSON(w, http.StatusConflict, problem{err.Error()})
	default:
		// The details may be private, so they only go to the log.
		slog.Error("a request failed", "path", r.URL.Path, "error", err)
		writeJSON(w, http.StatusInternalServerError, problem{"Something went wrong. The server's log has the details."})
	}
}
