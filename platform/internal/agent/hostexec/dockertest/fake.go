// Package dockertest is a stand-in for the Docker service of a host, for tests.
package dockertest

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// The containers and image contents of the stand-in.
const (
	IDWeb = "aaaaaaaaaaaa1111111111111111111111111111111111111111111111111111"
	IDDB  = "bbbbbbbbbbbb2222222222222222222222222222222222222222222222222222"
	IDOne = "cccccccccccc3333333333333333333333333333333333333333333333333333"

	DigestOld = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	DigestNew = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
)

// Fake answers like a Docker service and notes what it was asked.
type Fake struct {
	mu    sync.Mutex
	asked []string
	// Remote is what the registry has for each image name.
	Remote map[string]string
	// State is the state of each container.
	State map[string]string
	// WebStatus is what the list says about the web container. Empty
	// means up and unhealthy.
	WebStatus string
	// Images is the list of images, if the usual two are not wanted.
	// Stuck names images that can't be removed, with Docker's reason, and
	// Removed is what was removed, in order.
	Images  []map[string]any
	Stuck   map[string]string
	Removed []string
	// TTY makes the containers have a terminal, so that logs come as plain text.
	TTY bool
	// Dir is the folder of the Compose project, and Socket is where to ask.
	Dir, Socket string
}

func (f *Fake) list() []map[string]any {
	project := map[string]string{
		"com.docker.compose.project":              "demo",
		"com.docker.compose.project.working_dir":  f.Dir,
		"com.docker.compose.project.config_files": filepath.Join(f.Dir, "compose.yaml"),
		"org.opencontainers.image.title":          "not a Compose label",
	}
	with := func(service string) map[string]string {
		labels := map[string]string{"com.docker.compose.service": service}
		for k, v := range project {
			labels[k] = v
		}
		return labels
	}
	networks := func(name string) map[string]any {
		return map[string]any{"Networks": map[string]any{name: map[string]any{"IPAddress": "172.20.0.2"}}}
	}
	webStatus := f.WebStatus
	if webStatus == "" {
		webStatus = "Up 3 hours (unhealthy)"
	}
	return []map[string]any{
		{"Id": IDWeb, "Names": []string{"/demo-web-1"}, "Image": "nginx:1.27", "ImageID": "sha256:web", "Created": 200,
			"State": f.State[IDWeb], "Status": webStatus, "Labels": with("web"), "NetworkSettings": networks("demo_default"),
			"Ports":  []map[string]any{{"IP": "0.0.0.0", "PrivatePort": 80, "PublicPort": 8080, "Type": "tcp"}, {"PrivatePort": 443, "Type": "tcp"}},
			"Mounts": []map[string]any{{"Type": "volume", "Name": "demo_data"}}},
		{"Id": IDDB, "Names": []string{"/demo-db-1"}, "Image": "postgres:17", "ImageID": "sha256:db", "Created": 100,
			"State": f.State[IDDB], "Status": "Up 3 hours", "Health": map[string]any{"Status": "healthy"}, "Labels": with("db"),
			"NetworkSettings": networks("demo_default")},
		{"Id": IDOne, "Names": []string{"/alone"}, "Image": "sha256:built", "ImageID": "sha256:built", "Created": 300,
			"State": f.State[IDOne], "Status": "Exited (1) 2 minutes ago", "Labels": map[string]string{}, "NetworkSettings": networks("bridge")},
	}
}

func frame(stream byte, text string) []byte {
	head := make([]byte, 8)
	head[0] = stream
	binary.BigEndian.PutUint32(head[4:], uint32(len(text)))
	return append(head, text...)
}

func (f *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, r.Method+" "+r.URL.RequestURI())
	reply := func(v any) { json.NewEncoder(w).Encode(v) }
	path := r.URL.Path
	switch {
	case path == "/info":
		reply(map[string]any{"ServerVersion": "27.3.1", "Driver": "overlay2", "DockerRootDir": "/var/lib/docker", "Containers": 3, "ContainersRunning": 2, "Images": 4})
	case path == "/containers/json":
		list := f.list()
		if strings.Contains(r.URL.Query().Get("filters"), "com.docker.compose.project=demo") {
			// One container too many, as a Docker service that filters badly would send.
			list = append(list[:2:2], list[2])
		}
		reply(list)
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "/images/"):
		name := strings.TrimPrefix(path, "/images/")
		if f.Stuck[name] != "" {
			w.WriteHeader(http.StatusConflict)
			reply(map[string]string{"message": f.Stuck[name]})
			return
		}
		f.Removed = append(f.Removed, name)
		reply([]map[string]string{{"Untagged": name}})
	case path == "/images/json" && f.Images != nil:
		reply(f.Images)
	case path == "/images/json":
		reply([]map[string]any{
			{"Id": "sha256:web", "RepoTags": []string{"nginx:1.27"}, "Size": 1000, "Created": 5},
			{"Id": "sha256:old", "RepoTags": []string{"<none>:<none>"}, "Size": 2000, "Created": 4},
		})
	case path == "/networks":
		reply([]map[string]any{{"Id": "n1", "Name": "demo_default", "Driver": "bridge", "IPAM": map[string]any{"Config": []map[string]any{{"Subnet": "172.20.0.0/16"}}}}})
	case path == "/volumes":
		reply(map[string]any{"Volumes": []map[string]any{{"Name": "demo_data", "Driver": "local", "Mountpoint": "/var/lib/docker/volumes/demo_data/_data"}}})
	case strings.HasPrefix(path, "/distribution/"):
		name := strings.TrimSuffix(strings.TrimPrefix(path, "/distribution/"), "/json")
		digest, ok := f.Remote[name]
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			reply(map[string]string{"message": "pull access denied"})
			return
		}
		reply(map[string]any{"Descriptor": map[string]string{"digest": digest}})
	case strings.HasPrefix(path, "/images/"):
		digests := map[string][]string{"sha256:web": {"nginx@" + DigestOld}, "sha256:db": {"postgres@" + DigestOld}, "sha256:built": {}}
		reply(map[string]any{"RepoDigests": digests[strings.TrimSuffix(strings.TrimPrefix(path, "/images/"), "/json")]})
	case strings.HasPrefix(path, "/containers/"):
		id, what, _ := strings.Cut(strings.TrimPrefix(path, "/containers/"), "/")
		// Docker also takes the start of an ID.
		for whole := range f.State {
			if strings.HasPrefix(whole, id) {
				id = whole
			}
		}
		state, known := f.State[id]
		if !known {
			w.WriteHeader(http.StatusNotFound)
			reply(map[string]string{"message": "No such container: " + id})
			return
		}
		switch what {
		case "json":
			names := map[string]string{IDWeb: "/demo-web-1", IDDB: "/demo-db-1", IDOne: "/alone"}
			images := map[string]string{IDWeb: "nginx:1.27", IDDB: "postgres:17", IDOne: "local/built:1"}
			reply(map[string]any{
				"Id": id, "Name": names[id], "Created": "2026-01-02T03:04:05.123456789Z", "Image": "sha256:web", "RestartCount": 7,
				"Path": "/bin/secret-command", "Args": []string{"--password=hunter2"},
				"State": map[string]any{"Status": state, "ExitCode": 137, "OOMKilled": true, "StartedAt": "2026-01-02T03:04:06Z", "FinishedAt": "0001-01-01T00:00:00Z",
					"Health": map[string]any{"Status": "unhealthy", "FailingStreak": 4, "Log": []map[string]any{{"Output": "old"}, {"Output": "connection refused\n"}}}},
				"Config": map[string]any{"Image": images[id], "Tty": f.TTY, "Env": []string{"DB_PASSWORD=hunter2"}, "Cmd": []string{"--token=hunter2"},
					"Labels": map[string]string{"com.docker.compose.project": "demo", "com.docker.compose.service": "web"}},
				"HostConfig": map[string]any{"Privileged": true, "NetworkMode": "demo_default", "RestartPolicy": map[string]any{"Name": "unless-stopped"}},
				"Mounts": []map[string]any{{"Type": "bind", "Source": "/var/run/docker.sock", "Destination": "/var/run/docker.sock", "RW": true},
					{"Type": "volume", "Name": "demo_data", "Source": "/var/lib/docker/volumes/demo_data/_data", "Destination": "/data", "RW": false}},
				"NetworkSettings": map[string]any{"Ports": map[string]any{"80/tcp": []map[string]string{{"HostIp": "0.0.0.0", "HostPort": "8080"}}, "443/tcp": nil},
					"Networks": map[string]any{"demo_default": map[string]any{"IPAddress": "172.20.0.2"}}},
			})
		case "logs":
			if f.TTY {
				fmt.Fprint(w, "plain line\n")
				return
			}
			w.Write(frame(1, "2026-01-02T03:04:05Z out line\n"))
			w.Write(frame(2, "2026-01-02T03:04:06Z error line\n"))
		case "start", "restart":
			f.State[id] = "running"
			w.WriteHeader(http.StatusNoContent)
		case "stop":
			if id == IDDB {
				w.WriteHeader(http.StatusInternalServerError)
				reply(map[string]string{"message": "cannot stop container"})
				return
			}
			f.State[id] = "exited"
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	default:
		w.WriteHeader(http.StatusNotFound)
		reply(map[string]string{"message": "page not found"})
	}
}

// Calls returns what the service was asked so far.
func (f *Fake) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.asked...)
}

// Start runs a stand-in on a socket in a new temporary folder, which also
// holds the Compose file of the project "demo". It has three containers:
// demo-web-1 (unhealthy, its image has an update), demo-db-1, and "alone",
// which is stopped and belongs to no project. stop ends it.
func Start() (fake *Fake, stop func(), err error) {
	// A short folder: the path of a socket has a low limit.
	dir, err := os.MkdirTemp("", "d")
	if err != nil {
		return nil, nil, err
	}
	fake = &Fake{Dir: dir, Socket: filepath.Join(dir, "docker.sock"),
		State:  map[string]string{IDWeb: "running", IDDB: "running", IDOne: "exited"},
		Remote: map[string]string{"nginx:1.27": DigestNew, "postgres:17": DigestOld}}
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte("services: {}\n"), 0o644); err != nil {
		return nil, nil, err
	}
	ln, err := net.Listen("unix", fake.Socket)
	if err != nil {
		return nil, nil, err
	}
	srv := &http.Server{Handler: fake}
	go srv.Serve(ln)
	return fake, func() { srv.Close(); os.RemoveAll(dir) }, nil
}

// StateOf returns the state of a container.
func (f *Fake) StateOf(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.State[id]
}

// SetState changes the state of a container, and what the list says about
// the web container.
func (f *Fake) SetState(id, state, webStatus string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.State[id] = state
	f.WebStatus = webStatus
}
