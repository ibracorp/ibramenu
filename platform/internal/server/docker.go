package server

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
)

// askHost answers with what a Linux server's agent says, now.
func (s *server) askHost(w http.ResponseWriter, r *http.Request, ask func(id int64) (any, error)) {
	id, err := hostID(r)
	if err == nil {
		var answer any
		if answer, err = ask(id); err == nil {
			writeJSON(w, http.StatusOK, answer)
			return
		}
	}
	writeError(w, r, err)
}

// hostDocker asks a Linux server what its Docker service runs.
func (s *server) hostDocker(w http.ResponseWriter, r *http.Request) {
	s.askHost(w, r, func(id int64) (any, error) { return s.hosts.Docker(r.Context(), id) })
}

func (s *server) hostDockerImages(w http.ResponseWriter, r *http.Request) {
	s.askHost(w, r, func(id int64) (any, error) { return s.hosts.DockerImages(r.Context(), id) })
}

func (s *server) hostDockerNetworks(w http.ResponseWriter, r *http.Request) {
	s.askHost(w, r, func(id int64) (any, error) { return s.hosts.DockerNetworks(r.Context(), id) })
}

func (s *server) hostDockerVolumes(w http.ResponseWriter, r *http.Request) {
	s.askHost(w, r, func(id int64) (any, error) { return s.hosts.DockerVolumes(r.Context(), id) })
}

// hostDockerImageCheck lets a Linux server ask the registries whether the
// images of its containers have changed. Nothing changes on the server.
func (s *server) hostDockerImageCheck(w http.ResponseWriter, r *http.Request) {
	s.askHost(w, r, func(id int64) (any, error) { return s.hosts.DockerImageCheck(r.Context(), id) })
}

func (s *server) hostDockerContainer(w http.ResponseWriter, r *http.Request) {
	s.askHost(w, r, func(id int64) (any, error) { return s.hosts.DockerContainer(r.Context(), id, r.PathValue("container")) })
}

func (s *server) hostDockerLog(w http.ResponseWriter, r *http.Request) {
	lines, err := strconv.Atoi(r.URL.Query().Get("lines"))
	if err != nil {
		lines = 200
	}
	s.askHost(w, r, func(id int64) (any, error) {
		return s.hosts.DockerLog(r.Context(), id, r.PathValue("container"), lines)
	})
}

// readBody reads a small JSON request with nothing in it but what is asked for.
func readBody(w http.ResponseWriter, r *http.Request, into any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{"Couldn't read the request."})
		return false
	}
	return true
}

// actOnHostContainer starts, stops or restarts one container.
func (s *server) actOnHostContainer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string `json:"action"`
	}
	if !readBody(w, r, &in) {
		return
	}
	s.changeHost(w, r, func(id int64, user string) (any, error) {
		return s.hosts.DockerContainerAct(r.Context(), id, user, r.PathValue("container"), in.Action)
	})
}

// actOnHostProject starts, stops or restarts the containers of one Compose project.
func (s *server) actOnHostProject(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string `json:"action"`
	}
	if !readBody(w, r, &in) {
		return
	}
	s.changeHost(w, r, func(id int64, user string) (any, error) {
		return s.hosts.DockerProjectAct(r.Context(), id, user, r.PathValue("project"), in.Action)
	})
}

// removeHostImages removes the images that the person chose from those
// that nothing on the server uses.
func (s *server) removeHostImages(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if !readBody(w, r, &in) {
		return
	}
	s.changeHost(w, r, func(id int64, user string) (any, error) {
		return s.hosts.DockerImagesRemove(r.Context(), id, user, in.IDs)
	})
}

// updateHostProject downloads the exact images that the person approved for
// one Compose project, and makes its containers again from them.
func (s *server) updateHostProject(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Images []ops.ApprovedImage `json:"images"`
	}
	if !readBody(w, r, &in) {
		return
	}
	s.changeHost(w, r, func(id int64, user string) (any, error) {
		return s.hosts.DockerProjectUpdate(r.Context(), id, user, r.PathValue("project"), in.Images)
	})
}
