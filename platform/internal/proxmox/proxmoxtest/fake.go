// Package proxmoxtest is a fake Proxmox VE server for tests.
package proxmoxtest

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
)

// The token that the fake server accepts.
const (
	TokenID = "ibramenu@pve!ibramenu"
	Secret  = "12345678-90ab-cdef-1234-567890abcdef"
)

// Server is a fake Proxmox server with a certificate that no system trusts,
// like a new installation of Proxmox.
type Server struct {
	*httptest.Server
	// Rights is the answer of /access/permissions: path -> right -> passed on.
	// Change it before the request you want to test.
	Rights any
	// Resources is the answer of /cluster/resources.
	Resources any
	// BackupJobs and NotBackedUp are the answers of /cluster/backup and
	// /cluster/backup-info/not-backed-up. NoBackupRights makes both answer
	// that the token may not read them.
	BackupJobs, NotBackedUp any
	NoBackupRights          bool
	// Requests counts the requests that carried the right token.
	Requests atomic.Int64
}

// ReadOnly is what the PVEAuditor role on / gives a token.
func ReadOnly() map[string]map[string]int {
	return map[string]map[string]int{
		"/":     {"Sys.Audit": 1, "VM.Audit": 1, "Datastore.Audit": 1},
		"/vms":  {"VM.Audit": 1},
		"/pool": {"Pool.Audit": 1},
	}
}

// Cluster is a small cluster in the form Proxmox VE 8 reports it: two nodes,
// one of them off, with guests and storage. Guests on a node that is off have
// the status "unknown" and no numbers.
func Cluster() []map[string]any {
	const gib = 1 << 30
	return []map[string]any{
		{"type": "storage", "id": "storage/pve2/local", "node": "pve2", "storage": "local", "plugintype": "dir", "status": "unknown", "shared": 0},
		{"type": "lxc", "id": "lxc/201", "vmid": 201, "node": "pve1", "name": "pihole", "status": "running", "template": 0,
			"cpu": 0.004, "maxcpu": 1, "mem": 96 << 20, "maxmem": 512 << 20, "disk": 1 * gib, "maxdisk": 8 * gib, "uptime": 86400 * 12},
		{"type": "qemu", "id": "qemu/100", "vmid": 100, "node": "pve1", "name": "docker", "status": "running", "template": 0,
			"cpu": 0.125, "maxcpu": 4, "mem": 5 * gib, "maxmem": 8 * gib, "disk": 0, "maxdisk": 64 * gib, "uptime": 3600 * 30},
		{"type": "qemu", "id": "qemu/101", "vmid": 101, "node": "pve1", "name": "windows-test", "status": "stopped", "template": 0,
			"cpu": 0, "maxcpu": 2, "mem": 0, "maxmem": 4 * gib, "disk": 0, "maxdisk": 80 * gib, "uptime": 0},
		{"type": "qemu", "id": "qemu/9000", "vmid": 9000, "node": "pve1", "name": "debian-13-template", "status": "stopped", "template": 1,
			"cpu": 0, "maxcpu": 2, "mem": 0, "maxmem": 2 * gib, "disk": 0, "maxdisk": 8 * gib, "uptime": 0},
		{"type": "lxc", "id": "lxc/202", "vmid": 202, "node": "pve2", "status": "unknown"},
		{"type": "node", "id": "node/pve2", "node": "pve2", "status": "offline"},
		{"type": "node", "id": "node/pve1", "node": "pve1", "status": "online", "cpu": 0.07, "maxcpu": 8,
			"mem": 12 * gib, "maxmem": 32 * gib, "disk": 9 * gib, "maxdisk": 94 * gib, "uptime": 86400*40 + 7200},
		{"type": "storage", "id": "storage/pve1/local", "node": "pve1", "storage": "local", "plugintype": "dir", "status": "available",
			"shared": 0, "disk": 9 * gib, "maxdisk": 94 * gib},
		{"type": "storage", "id": "storage/pve1/backups", "node": "pve1", "storage": "backups", "plugintype": "nfs", "status": "available",
			"shared": 1, "disk": 700 * gib, "maxdisk": 2000 * gib},
		{"type": "storage", "id": "storage/pve2/backups", "node": "pve2", "storage": "backups", "plugintype": "nfs", "status": "unknown", "shared": 1},
		{"type": "sdn", "id": "sdn/pve1/localnetwork", "node": "pve1", "sdn": "localnetwork", "status": "ok"},
	}
}

// BackupJobs are two jobs for the guests of Cluster: a nightly one, and one
// that is turned off. Proxmox leaves "enabled" out when a job is on.
func BackupJobs() []map[string]any {
	return []map[string]any{
		{"id": "backup-2b5e1c7a-91d0", "type": "vzdump", "schedule": "sun 04:00", "storage": "backups", "mode": "snapshot",
			"vmid": "101,9000", "enabled": 0},
		{"id": "backup-0a1f3c2d-77e4", "type": "vzdump", "schedule": "02:30", "storage": "backups", "mode": "snapshot",
			"all": 1, "exclude": "101,202", "next-run": 1798511400, "notes-template": "{{guestname}}"},
	}
}

// NotBackedUp are the guests of Cluster that no job covers, as Proxmox lists them.
func NotBackedUp() []map[string]any {
	return []map[string]any{
		{"vmid": 101, "name": "windows-test", "type": "qemu"},
		{"vmid": 202, "type": "lxc"},
	}
}

// New starts a fake server. Stop it with Close.
func New() *Server {
	s := &Server{Rights: ReadOnly(), Resources: Cluster(), BackupJobs: BackupJobs(), NotBackedUp: NotBackedUp()}
	mux := http.NewServeMux()
	answer := func(path string, data func() any) {
		mux.HandleFunc("GET /api2/json"+path, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "PVEAPIToken="+TokenID+"="+Secret {
				http.Error(w, "authentication failure", http.StatusUnauthorized)
				return
			}
			if s.NoBackupRights && strings.HasPrefix(path, "/cluster/backup") {
				http.Error(w, "Permission check failed (/, Sys.Audit)", http.StatusForbidden)
				return
			}
			s.Requests.Add(1)
			json.NewEncoder(w).Encode(map[string]any{"data": data()})
		})
	}
	answer("/version", func() any {
		return map[string]string{"version": "8.4.1", "release": "8.4", "repoid": "2a5fa54a8503f96d"}
	})
	answer("/access/permissions", func() any { return s.Rights })
	answer("/cluster/resources", func() any { return s.Resources })
	answer("/cluster/backup", func() any { return s.BackupJobs })
	answer("/cluster/backup-info/not-backed-up", func() any { return s.NotBackedUp })
	s.Server = httptest.NewTLSServer(mux)
	return s
}

// Address is what a person would type to reach the server.
func (s *Server) Address() string { return strings.TrimPrefix(s.URL, "https://") }

// Fingerprint is the SHA-256 fingerprint of the server's certificate.
func (s *Server) Fingerprint() string {
	sum := sha256.Sum256(s.Certificate().Raw)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}
