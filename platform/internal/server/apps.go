package server

import (
	"errors"
	"net/http"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
)

// appCatalogue lists the apps that this IBRAMENU can install.
func (s *server) appCatalogue(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"apps": hosts.Catalogue()})
}

// hostApps asks a Linux server which apps it has.
func (s *server) hostApps(w http.ResponseWriter, r *http.Request) {
	s.askHost(w, r, func(id int64) (any, error) { return s.hosts.Apps(r.Context(), id) })
}

// hostAppProgress asks a Linux server how far its change to an app has come.
func (s *server) hostAppProgress(w http.ResponseWriter, r *http.Request) {
	s.askHost(w, r, func(id int64) (any, error) { return s.hosts.AppProgress(r.Context(), id) })
}

// planHostApp lets a Linux server check a change to an app and say what it
// would do. Nothing changes on the server.
func (s *server) planHostApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mode   string            `json:"mode"`
		Values map[string]string `json:"values"`
	}
	if !readBody(w, r, &in) {
		return
	}
	s.askHost(w, r, func(id int64) (any, error) {
		return s.hosts.AppPlan(r.Context(), id, r.PathValue("app"), in.Mode, in.Values)
	})
}

// applyHostApp installs an app, updates it, or takes over an install of
// IBRAMENU 2, with the recipe that the person was shown.
func (s *server) applyHostApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mode   string            `json:"mode"`
		Recipe string            `json:"recipe"`
		Values map[string]string `json:"values"`
	}
	if !readBody(w, r, &in) {
		return
	}
	s.changeHost(w, r, func(id int64, user string) (any, error) {
		return s.hosts.AppApply(r.Context(), id, user, r.PathValue("app"), in.Mode, in.Recipe, in.Values)
	})
}

// removeHostApp removes an app's containers. Deleting its data as well
// cannot be undone, so that needs the password again.
func (s *server) removeHostApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		DeleteData bool   `json:"deleteData"`
		Password   string `json:"password"`
	}
	if !readBody(w, r, &in) {
		return
	}
	user := signedInUser(r)
	if in.DeleteData {
		if err := s.auth.Confirm(r.Context(), r.RemoteAddr, user, in.Password); err != nil {
			// Someone at an open browser who guesses the password leaves a trace.
			if errors.Is(err, auth.ErrNotConfirmed) {
				s.record(r, user.Name, "confirm with password", "app "+r.PathValue("app"), "refused: "+err.Error())
			}
			writeError(w, r, err)
			return
		}
	}
	s.changeHost(w, r, func(id int64, user string) (any, error) {
		return s.hosts.AppRemove(r.Context(), id, user, r.PathValue("app"), in.DeleteData)
	})
}
