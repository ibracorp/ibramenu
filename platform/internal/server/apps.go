package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
)

// appCatalogue lists the apps that this IBRAMENU can install.
func (s *server) appCatalogue(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"apps": hosts.Catalogue(), "bundles": hosts.Bundles()})
}

// hostAppSet returns the newest set of apps that was installed on a Linux
// server in one go, if there ever was one.
func (s *server) hostAppSet(w http.ResponseWriter, r *http.Request) {
	s.askHost(w, r, func(id int64) (any, error) {
		set, err := s.hosts.LatestAppSet(r.Context(), id)
		return map[string]any{"set": set}, err
	})
}

// startHostAppSet installs several apps on a Linux server, one after the
// other, each with its default settings and the recipe the person was shown.
func (s *server) startHostAppSet(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Apps []hosts.SetApp `json:"apps"`
	}
	if !readBody(w, r, &in) {
		return
	}
	s.changeHost(w, r, func(id int64, user string) (any, error) {
		return s.hosts.StartAppSet(r.Context(), id, user, in.Apps)
	})
}

// stopHostAppSet lets the app that is being installed finish and leaves the
// rest of the set alone.
func (s *server) stopHostAppSet(w http.ResponseWriter, r *http.Request) {
	set, err := strconv.ParseInt(r.PathValue("set"), 10, 64)
	if err != nil {
		writeError(w, r, hosts.ErrNotFound)
		return
	}
	s.askHost(w, r, func(id int64) (any, error) {
		return struct{}{}, s.hosts.StopAppSet(r.Context(), id, set, signedInUser(r).Name)
	})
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
		Mode     string            `json:"mode"`
		Values   map[string]string `json:"values"`
		SkipData bool              `json:"skipData"`
	}
	if !readBody(w, r, &in) {
		return
	}
	s.askHost(w, r, func(id int64) (any, error) {
		return s.hosts.AppPlan(r.Context(), id, r.PathValue("app"), in.Mode, in.Values, in.SkipData)
	})
}

// applyHostApp installs an app, updates it, or takes over an install of
// IBRAMENU 2, with the recipe that the person was shown.
func (s *server) applyHostApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mode     string            `json:"mode"`
		Recipe   string            `json:"recipe"`
		Values   map[string]string `json:"values"`
		SkipData bool              `json:"skipData"`
	}
	if !readBody(w, r, &in) {
		return
	}
	// An operator keeps apps up to date. Installing one, taking one over or
	// changing its settings decides what runs on the server, so that is for
	// administrators. An update without values keeps the settings as they are.
	if (in.Mode != ops.AppUpdate || len(in.Values) > 0) && !s.adminOnly(w, r, "install apps or change their settings") {
		return
	}
	s.changeHost(w, r, func(id int64, user string) (any, error) {
		return s.hosts.AppApply(r.Context(), id, user, r.PathValue("app"), in.Mode, in.Recipe, in.Values, in.SkipData)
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
	if in.DeleteData && !s.confirmed(w, r, in.Password) {
		return
	}
	s.changeHost(w, r, func(id int64, user string) (any, error) {
		return s.hosts.AppRemove(r.Context(), id, user, r.PathValue("app"), in.DeleteData)
	})
}

// confirmed checks the password again before a change to an app that
// cannot be taken back. It answers the request itself if the check fails.
func (s *server) confirmed(w http.ResponseWriter, r *http.Request, password string) bool {
	user := signedInUser(r)
	err := s.auth.Confirm(r.Context(), r.RemoteAddr, user, password)
	if err == nil {
		return true
	}
	// Someone at an open browser who guesses the password leaves a trace.
	if errors.Is(err, auth.ErrNotConfirmed) {
		s.record(r, user.Name, "confirm with password", "app "+r.PathValue("app"), "refused: "+err.Error())
	}
	writeError(w, r, err)
	return false
}

// undoHostApp puts an app back to a restore point. What the app saved
// since then goes with it, so that needs the password again.
func (s *server) undoHostApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Point    string `json:"point"`
		Password string `json:"password"`
	}
	if !readBody(w, r, &in) || !s.confirmed(w, r, in.Password) {
		return
	}
	s.changeHost(w, r, func(id int64, user string) (any, error) {
		return s.hosts.AppUndo(r.Context(), id, user, r.PathValue("app"), in.Point)
	})
}

// removeHostAppPoint deletes one restore point of an app. It is a backup
// that does not come back, so that needs the password again.
func (s *server) removeHostAppPoint(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if !readBody(w, r, &in) || !s.confirmed(w, r, in.Password) {
		return
	}
	s.changeHost(w, r, func(id int64, user string) (any, error) {
		return s.hosts.AppPointRemove(r.Context(), id, user, r.PathValue("app"), r.PathValue("point"))
	})
}
