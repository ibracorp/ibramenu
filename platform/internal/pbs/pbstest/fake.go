// Package pbstest is a fake Proxmox Backup Server for tests and the demo.
// Its answers have the form that the server's own source describes
// (pbs-api-types and src/api2 of proxmox-backup).
package pbstest

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
)

// The token that the fake server accepts.
const (
	TokenID = "ibramenu@pbs!ibramenu"
	Secret  = "0f3c9a52-7d1e-4b86-a2c4-5e6f7a8b9c0d"
)

// Audit is what the role Audit on the path / gives a token.
func Audit() map[string]map[string]bool {
	return map[string]map[string]bool{"/": {"Sys.Audit": true, "Datastore.Audit": true}}
}

// Store is a datastore of the fake server. Its fields are the server's own
// answers, so a test can give any of them.
type Store struct {
	Name, Comment, Maintenance string
	// Usage is this datastore's entry in /status/datastore-usage, without
	// its name.
	Usage map[string]any
	// GC is its entry in /admin/gc, without its name. Nil: not listed.
	GC map[string]any
	// Snapshots are its backups, by namespace. "" is the top.
	Snapshots map[string][]map[string]any
}

// Server is a fake Proxmox Backup Server with a certificate that no system
// trusts, like a new installation.
type Server struct {
	*httptest.Server
	mu sync.Mutex
	// Rights is the answer of /access/permissions.
	Rights any
	Stores []Store
	// VerifyJobs, PruneJobs and Tasks are the answers of /admin/verify,
	// /admin/prune and /nodes/localhost/tasks.
	VerifyJobs, PruneJobs, Tasks []map[string]any
	// Old makes the server answer like one from before namespaces and the
	// list of garbage collections.
	Old bool
	// NoTasks makes the server refuse to list tasks, as it does for a token
	// without Sys.Audit.
	NoTasks bool
	// Asked are the paths that were requested, with their queries.
	Asked []string
	// Changes counts the requests that were not GET. It must stay 0.
	Changes int
}

// New starts a fake server whose token has the role Audit and that has no
// datastores yet.
func New() *Server {
	s := &Server{Rights: Audit()}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(s.answer))
	return s
}

// Address is what a person would enter to connect this server.
func (s *Server) Address() string { return s.URL }

// Fingerprint is the SHA-256 fingerprint of the server's certificate.
func (s *Server) Fingerprint() string {
	sum := sha256.Sum256(s.Certificate().Raw)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

// Set changes the server while it runs.
func (s *Server) Set(change func(*Server)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(s)
}

// UPID makes the name of a task that started at a Unix time.
func UPID(kind, subject string, started int64) string {
	return fmt.Sprintf("UPID:pbs:000A1B2C:0003D4E5:0000002F:%08X:%s:%s:root@pam:", started, kind, strings.ReplaceAll(subject, ":", `\x3a`))
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/api2/json")
	asked := path
	if r.URL.RawQuery != "" {
		asked += "?" + r.URL.RawQuery
	}
	s.Asked = append(s.Asked, asked)
	if r.Method != http.MethodGet {
		s.Changes++
		http.Error(w, "the fake server changes nothing", http.StatusMethodNotAllowed)
		return
	}
	data := func(value any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"data": value})
	}
	list := func(items []map[string]any) []map[string]any {
		if items == nil {
			return []map[string]any{}
		}
		return items
	}
	// The version is the one thing that anybody may read.
	if path == "/version" {
		data(map[string]string{"version": "4.1.2", "release": "4.1", "repoid": "0123abcd"})
		return
	}
	if r.Header.Get("Authorization") != "PBSAPIToken="+TokenID+":"+Secret {
		http.Error(w, "authentication failed - invalid token", http.StatusUnauthorized)
		return
	}
	switch {
	case path == "/access/permissions":
		data(s.Rights)
	case path == "/status/datastore-usage":
		usages := []map[string]any{}
		for _, store := range s.Stores {
			usage := map[string]any{"store": store.Name}
			for key, value := range store.Usage {
				usage[key] = value
			}
			usages = append(usages, usage)
		}
		data(usages)
	case path == "/admin/datastore":
		stores := []map[string]any{}
		for _, store := range s.Stores {
			item := map[string]any{"store": store.Name}
			if store.Comment != "" {
				item["comment"] = store.Comment
			}
			if store.Maintenance != "" {
				item["maintenance"] = store.Maintenance
			}
			stores = append(stores, item)
		}
		data(stores)
	case path == "/admin/gc" && !s.Old:
		collections := []map[string]any{}
		for _, store := range s.Stores {
			if store.GC == nil {
				continue
			}
			gc := map[string]any{"store": store.Name}
			for key, value := range store.GC {
				gc[key] = value
			}
			collections = append(collections, gc)
		}
		data(collections)
	case path == "/admin/verify":
		data(list(s.VerifyJobs))
	case path == "/admin/prune":
		data(list(s.PruneJobs))
	case path == "/nodes/localhost/tasks":
		if s.NoTasks {
			http.Error(w, "permission check failed", http.StatusForbidden)
			return
		}
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		tasks := []map[string]any{}
		for _, task := range s.Tasks {
			if started, _ := task["starttime"].(int64); started >= since {
				tasks = append(tasks, task)
			}
		}
		data(tasks)
	case strings.HasPrefix(path, "/admin/datastore/"):
		name, part, _ := strings.Cut(strings.TrimPrefix(path, "/admin/datastore/"), "/")
		var store *Store
		for i := range s.Stores {
			if s.Stores[i].Name == name {
				store = &s.Stores[i]
			}
		}
		switch {
		case store == nil:
			http.Error(w, fmt.Sprintf("datastore '%s' doesn't exist", name), http.StatusBadRequest)
		case part == "namespace" && !s.Old:
			namespaces := []map[string]any{}
			for namespace := range store.Snapshots {
				namespaces = append(namespaces, map[string]any{"ns": namespace})
			}
			data(namespaces)
		case part == "snapshots":
			namespace := r.URL.Query().Get("ns")
			if namespace == "closed" {
				http.Error(w, "permission check failed", http.StatusForbidden)
				return
			}
			data(list(store.Snapshots[namespace]))
		default:
			http.Error(w, "Path not found.", http.StatusNotFound)
		}
	default:
		http.Error(w, "Path not found.", http.StatusNotFound)
	}
}
