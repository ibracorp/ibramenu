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

// New starts a fake server. Stop it with Close.
func New() *Server {
	s := &Server{Rights: ReadOnly()}
	mux := http.NewServeMux()
	answer := func(path string, data func() any) {
		mux.HandleFunc("GET /api2/json"+path, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "PVEAPIToken="+TokenID+"="+Secret {
				http.Error(w, "authentication failure", http.StatusUnauthorized)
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
