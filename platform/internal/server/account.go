package server

import (
	"errors"
	"net/http"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
)

// changePassword sets a new password for the person who is signed in. Their
// other sessions end, and this one stays.
func (s *server) changePassword(w http.ResponseWriter, r *http.Request) {
	var in struct{ Current, New string }
	if !readJSON(w, r, &in) {
		return
	}
	user := signedInUser(r)
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, problem{"Sign in first."})
		return
	}
	if err := s.auth.ChangePassword(r.Context(), r.RemoteAddr, user, c.Value, in.Current, in.New); err != nil {
		s.refused(r, user, "change password", err)
		writeError(w, r, err)
		return
	}
	s.record(r, user.Name, "change password", "IBRAMENU", "ok")
	writeJSON(w, http.StatusOK, struct{}{})
}

// account says whether the person who is signed in uses two-factor codes.
func (s *server) account(w http.ResponseWriter, r *http.Request) {
	account, err := s.auth.Account(r.Context(), signedInUser(r))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, account)
}

// startTwoFactor answers with the secret for the authenticator app. Nothing
// is turned on until turnOnTwoFactor has seen a code.
func (s *server) startTwoFactor(w http.ResponseWriter, r *http.Request) {
	var in struct{ Password string }
	if !readJSON(w, r, &in) {
		return
	}
	user := signedInUser(r)
	setup, err := s.auth.StartTwoFactor(r.Context(), r.RemoteAddr, user, in.Password)
	if err != nil {
		s.refused(r, user, "turn on two-factor codes", err)
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, setup)
}

// recoveryCodes is the only answer that ever holds the recovery codes.
type recoveryCodes struct {
	RecoveryCodes []string `json:"recoveryCodes"`
}

func (s *server) turnOnTwoFactor(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code string }
	if !readJSON(w, r, &in) {
		return
	}
	user := signedInUser(r)
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, problem{"Sign in first."})
		return
	}
	codes, err := s.auth.TurnOnTwoFactor(r.Context(), user, c.Value, in.Code)
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.record(r, user.Name, "turn on two-factor codes", "IBRAMENU", "ok")
	writeJSON(w, http.StatusOK, recoveryCodes{codes})
}

func (s *server) turnOffTwoFactor(w http.ResponseWriter, r *http.Request) {
	var in struct{ Password, Code string }
	if !readJSON(w, r, &in) {
		return
	}
	user := signedInUser(r)
	if err := s.auth.TurnOffTwoFactor(r.Context(), r.RemoteAddr, user, in.Password, in.Code); err != nil {
		s.refused(r, user, "turn off two-factor codes", err)
		writeError(w, r, err)
		return
	}
	s.record(r, user.Name, "turn off two-factor codes", "IBRAMENU", "ok")
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *server) newRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	var in struct{ Password, Code string }
	if !readJSON(w, r, &in) {
		return
	}
	user := signedInUser(r)
	codes, err := s.auth.NewRecoveryCodes(r.Context(), r.RemoteAddr, user, in.Password, in.Code)
	if err != nil {
		s.refused(r, user, "make new recovery codes", err)
		writeError(w, r, err)
		return
	}
	s.record(r, user.Name, "make new recovery codes", "IBRAMENU", "ok")
	writeJSON(w, http.StatusOK, recoveryCodes{codes})
}

// refused leaves a trace of someone at an open browser who guesses the
// password or the code.
func (s *server) refused(r *http.Request, user auth.User, action string, err error) {
	switch {
	case errors.Is(err, auth.ErrNotConfirmed):
		s.record(r, user.Name, action, "IBRAMENU", "refused: wrong password")
	case errors.Is(err, auth.ErrWrongTwoFactor):
		s.record(r, user.Name, action, "IBRAMENU", "refused: wrong two-factor code")
	}
}
