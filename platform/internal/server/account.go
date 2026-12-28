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
		if errors.Is(err, auth.ErrNotConfirmed) {
			s.record(r, user.Name, "change password", "IBRAMENU", "refused: wrong password")
		}
		writeError(w, r, err)
		return
	}
	s.record(r, user.Name, "change password", "IBRAMENU", "ok")
	writeJSON(w, http.StatusOK, struct{}{})
}
