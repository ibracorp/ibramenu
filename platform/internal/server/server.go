// Package server answers the web interface and its API.
package server

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/alerts"
	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/backup"
	"github.com/ibracorp/ibramenu/platform/internal/diagnostics"
	"github.com/ibracorp/ibramenu/platform/internal/guestlink"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/overview"
	"github.com/ibracorp/ibramenu/platform/internal/pbs"
	"github.com/ibracorp/ibramenu/platform/internal/provision"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/schedule"
	"github.com/ibracorp/ibramenu/platform/internal/updates"
	"github.com/ibracorp/ibramenu/platform/internal/usage"
)

type server struct {
	version string
	db      *sql.DB
	auth    *auth.Service
	proxmox *proxmox.Service
	// backupServers reads Proxmox Backup Servers.
	backupServers *pbs.Service
	hosts         *hosts.Service
	create        *provision.Service
	// schedules runs maintenance at planned times.
	schedules *schedule.Service
	// alerts tells people when something needs attention.
	alerts *alerts.Service
	// usage reads the week of usage that the graphs show.
	usage *usage.Service
	// overview gathers what the home page shows.
	overview *overview.Service
	// agentPort is the port number that agents call. Empty: turned off.
	agentPort string
	// guests remembers the guests of all Proxmox servers, to say which
	// Linux server is which guest.
	guests guestIndex
	// self reads the machine that IBRAMENU runs on. Nil: the real one.
	self func() machine
	// backupPaths is where this installation keeps its data, and restart
	// starts IBRAMENU again after a restore. Without restart there are no backups.
	backupPaths backup.Paths
	restart     func()
	// scheduled makes backups to a folder on chosen days. Nil: not here.
	scheduled *backup.Scheduler
	// updates knows whether a newer IBRAMENU has been released. Nil: the
	// owner turned the check off, or this is a demo.
	updates *updates.Checker
	// setup is how IBRAMENU was started, for the diagnostics file.
	setup diagnostics.Setup
	// wrongSignIns keeps wrong passwords from filling the audit log, and
	// refusals does the same for requests that a role may not make.
	wrongSignIns wrongSignIns
	refusals     refusals
	// links remembers which Proxmox guest each Linux server is.
	links *guestlink.Service
	// routes is every address of the API that needs a signed-in user, with
	// the least role that may use it.
	routes []route
}

// New returns the handler for the whole site. files is the built web interface.
// agentPort is the port number that the agents of Linux servers call, or
// empty if that port is turned off.
func New(version string, db *sql.DB, authService *auth.Service, proxmoxService *proxmox.Service,
	hostService *hosts.Service, createService *provision.Service, schedules *schedule.Service, alertService *alerts.Service, agentPort string, files fs.FS, options ...Option) http.Handler {
	_, handler := build(version, db, authService, proxmoxService, hostService, createService, schedules, alertService, agentPort, files, options...)
	return handler
}

// build is New, and also returns the server behind the handler, for tests.
func build(version string, db *sql.DB, authService *auth.Service, proxmoxService *proxmox.Service,
	hostService *hosts.Service, createService *provision.Service, schedules *schedule.Service, alertService *alerts.Service, agentPort string, files fs.FS, options ...Option) (*server, http.Handler) {
	s := &server{version: version, db: db, auth: authService, proxmox: proxmoxService, hosts: hostService, create: createService,
		schedules: schedules, alerts: alertService, agentPort: agentPort,
		// It keeps its tokens the way the Proxmox servers do, with the same key.
		backupServers: pbs.NewService(db, proxmoxService.Secrets())}
	// Reading the history only needs the database. What writes it runs beside the server.
	s.usage = usage.New(db)
	s.overview = overview.New(hostService, proxmoxService, schedules)
	s.links = guestlink.New(db)
	// A rollback or a stop-mode backup of the guest that IBRAMENU runs in is
	// refused wherever it is asked for, also by a workflow.
	proxmoxService.OwnGuest = s.ownGuest
	proxmoxService.Installing = s.installingGuest
	for _, option := range options {
		option(s)
	}

	// Everything in the API needs a signed-in user, except what is listed below
	// it. Each address names the least role that may use it: see route. A few
	// of them look closer at what is asked: see adminOnly.
	private := http.NewServeMux()
	s.route(private, auth.Viewer, "GET /api/v1/overview", s.getOverview)
	s.route(private, auth.Viewer, "GET /api/v1/account", s.account)
	s.route(private, auth.Viewer, "POST /api/v1/account/password", s.changePassword)
	s.route(private, auth.Viewer, "POST /api/v1/account/two-factor/setup", s.startTwoFactor)
	s.route(private, auth.Viewer, "POST /api/v1/account/two-factor", s.turnOnTwoFactor)
	s.route(private, auth.Viewer, "POST /api/v1/account/two-factor/off", s.turnOffTwoFactor)
	s.route(private, auth.Viewer, "POST /api/v1/account/recovery-codes", s.newRecoveryCodes)
	s.route(private, auth.Viewer, "GET /api/v1/tour", s.getTour)
	s.route(private, auth.Viewer, "PUT /api/v1/tour", s.setTour)
	s.route(private, auth.Admin, "GET /api/v1/people", s.listPeople)
	s.route(private, auth.Admin, "POST /api/v1/people", s.addPerson)
	s.route(private, auth.Admin, "PUT /api/v1/people/{id}/role", s.setPersonRole)
	s.route(private, auth.Admin, "POST /api/v1/people/{id}/password", s.resetPerson)
	s.route(private, auth.Admin, "POST /api/v1/people/{id}/remove", s.removePerson)
	s.route(private, auth.Admin, "GET /api/v1/backup", s.backupInfo)
	s.route(private, auth.Admin, "POST /api/v1/backup", s.downloadBackup)
	s.route(private, auth.Admin, "PUT /api/v1/backup/schedule", s.saveBackupPlan)
	s.route(private, auth.Admin, "POST /api/v1/backup/schedule/run", s.backUpNow)
	s.route(private, auth.Admin, "GET /api/v1/backup/saved/{name}", s.savedBackup)
	s.route(private, auth.Admin, "POST /api/v1/restore", s.restore)
	s.route(private, auth.Viewer, "GET /api/v1/proxmox", s.listProxmox)
	s.route(private, auth.Admin, "POST /api/v1/proxmox", s.addProxmox)
	s.route(private, auth.Admin, "POST /api/v1/proxmox/setup-command", s.setupCommand)
	s.route(private, auth.Admin, "PUT /api/v1/proxmox/{id}/setup-code", s.useSetupCode)
	s.route(private, auth.Admin, "DELETE /api/v1/proxmox/{id}", s.removeProxmox)
	s.route(private, auth.Viewer, "GET /api/v1/proxmox/{id}/inventory", s.proxmoxInventory)
	s.route(private, auth.Admin, "PUT /api/v1/proxmox/{id}/action-token", s.setActionToken)
	s.route(private, auth.Admin, "DELETE /api/v1/proxmox/{id}/action-token", s.removeActionToken)
	s.route(private, auth.Operator, "POST /api/v1/proxmox/{id}/guests/{guest}/actions", s.actOnGuest)
	s.route(private, auth.Viewer, "GET /api/v1/proxmox/{id}/guests/{guest}/snapshots", s.guestSnapshots)
	s.route(private, auth.Viewer, "GET /api/v1/proxmox/{id}/guests/{guest}/backups", s.guestBackups)
	s.route(private, auth.Admin, "POST /api/v1/proxmox/{id}/guests/{guest}/restore", s.restoreBackup)
	s.route(private, auth.Admin, "GET /api/v1/proxmox/{id}/guests/{guest}/size", s.guestSize)
	s.route(private, auth.Admin, "POST /api/v1/proxmox/{id}/guests/{guest}/size", s.resizeGuest)
	s.route(private, auth.Viewer, "GET /api/v1/proxmox/{id}/jobs", s.proxmoxJobs)
	s.route(private, auth.Operator, "POST /api/v1/proxmox/{id}/jobs/{job}/stop", s.stopProxmoxJob)
	s.route(private, auth.Admin, "GET /api/v1/proxmox/{id}/certificate", s.proxmoxCertificate)
	s.route(private, auth.Admin, "POST /api/v1/proxmox/{id}/certificate", s.confirmProxmoxCertificate)
	s.route(private, auth.Viewer, "GET /api/v1/proxmox/{id}/usage", s.proxmoxUsage)
	s.route(private, auth.Admin, "PUT /api/v1/proxmox/{id}/create-token", s.setCreateToken)
	s.route(private, auth.Admin, "DELETE /api/v1/proxmox/{id}/create-token", s.removeCreateToken)
	s.route(private, auth.Admin, "GET /api/v1/proxmox/{id}/create-options", s.createOptions)
	s.route(private, auth.Admin, "GET /api/v1/proxmox/{id}/nodes/{node}/templates", s.templateCatalogue)
	s.route(private, auth.Admin, "POST /api/v1/proxmox/{id}/nodes/{node}/templates", s.downloadTemplate)
	s.route(private, auth.Viewer, "GET /api/v1/backup-servers", s.listBackupServers)
	s.route(private, auth.Admin, "POST /api/v1/backup-servers", s.addBackupServer)
	s.route(private, auth.Admin, "DELETE /api/v1/backup-servers/{id}", s.removeBackupServer)
	s.route(private, auth.Admin, "GET /api/v1/backup-servers/{id}/certificate", s.backupServerCertificate)
	s.route(private, auth.Admin, "POST /api/v1/backup-servers/{id}/certificate", s.confirmBackupServerCertificate)
	s.route(private, auth.Viewer, "GET /api/v1/backup-servers/{id}/overview", s.backupServerOverview)
	s.route(private, auth.Viewer, "GET /api/v1/backup-servers/{id}/datastores/{store}/backups", s.backupServerContents)
	s.route(private, auth.Viewer, "GET /api/v1/create-runs", s.createRuns)
	s.route(private, auth.Admin, "POST /api/v1/create-runs", s.startCreateRun)
	s.route(private, auth.Admin, "POST /api/v1/create-runs/{id}/retry", s.retryCreateRun)
	s.route(private, auth.Admin, "POST /api/v1/create-runs/{id}/stop", s.stopCreateRun)
	s.route(private, auth.Admin, "POST /api/v1/create-runs/{id}/remove", s.removeCreateRun)
	s.route(private, auth.Admin, "POST /api/v1/create-runs/{id}/keep", s.keepCreateRun)
	s.route(private, auth.Admin, "POST /api/v1/create-runs/{id}/address", s.addressCreateRun)
	s.route(private, auth.Viewer, "GET /api/v1/activity/jobs", s.jobHistory)
	s.route(private, auth.Viewer, "GET /api/v1/activity/host-jobs", s.hostJobHistory)
	s.route(private, auth.Viewer, "GET /api/v1/activity/audit", s.auditLog)
	s.route(private, auth.Viewer, "GET /api/v1/hosts", s.listHosts)
	s.route(private, auth.Admin, "POST /api/v1/hosts/codes", s.newHostCode)
	s.route(private, auth.Admin, "DELETE /api/v1/hosts/{id}", s.removeHost)
	s.route(private, auth.Admin, "POST /api/v1/hosts/{id}/guest-link", s.answerGuestLink)
	s.route(private, auth.Admin, "DELETE /api/v1/hosts/{id}/guest-link", s.forgetGuestLink)
	s.route(private, auth.Viewer, "GET /api/v1/hosts/{id}/services", s.hostServices)
	s.route(private, auth.Viewer, "GET /api/v1/hosts/{id}/services/{unit}/log", s.hostServiceLog)
	s.route(private, auth.Operator, "POST /api/v1/hosts/{id}/services/{unit}/restart", s.restartHostService)
	s.route(private, auth.Operator, "POST /api/v1/hosts/{id}/power", s.powerHost)
	s.route(private, auth.Viewer, "GET /api/v1/hosts/{id}/updates", s.hostUpdates)
	s.route(private, auth.Operator, "POST /api/v1/hosts/{id}/updates/fetch", s.fetchHostLists)
	s.route(private, auth.Operator, "POST /api/v1/hosts/{id}/updates/install", s.installHostUpdates)
	s.route(private, auth.Operator, "POST /api/v1/hosts/{id}/updates/finish", s.finishHostInstall)
	s.route(private, auth.Viewer, "GET /api/v1/hosts/{id}/jobs", s.hostJobs)
	s.route(private, auth.Viewer, "GET /api/v1/hosts/{id}/usage", s.hostUsage)
	s.route(private, auth.Admin, "POST /api/v1/hosts/{id}/agent/update", s.updateHostAgent)
	s.route(private, auth.Admin, "POST /api/v1/hosts/agent-updates", s.updateAgents)
	s.route(private, auth.Admin, "POST /api/v1/hosts/agent-updates/stop", s.stopAgentUpdates)
	s.route(private, auth.Viewer, "GET /api/v1/hosts/{id}/docker", s.hostDocker)
	s.route(private, auth.Viewer, "GET /api/v1/hosts/{id}/docker/images", s.hostDockerImages)
	s.route(private, auth.Viewer, "GET /api/v1/hosts/{id}/docker/networks", s.hostDockerNetworks)
	s.route(private, auth.Viewer, "GET /api/v1/hosts/{id}/docker/volumes", s.hostDockerVolumes)
	s.route(private, auth.Viewer, "GET /api/v1/hosts/{id}/docker/image-updates", s.hostDockerImageCheck)
	s.route(private, auth.Viewer, "GET /api/v1/hosts/{id}/docker/containers/{container}", s.hostDockerContainer)
	s.route(private, auth.Viewer, "GET /api/v1/hosts/{id}/docker/containers/{container}/log", s.hostDockerLog)
	s.route(private, auth.Operator, "POST /api/v1/hosts/{id}/docker/containers/{container}/actions", s.actOnHostContainer)
	s.route(private, auth.Operator, "POST /api/v1/hosts/{id}/docker/projects/{project}/actions", s.actOnHostProject)
	s.route(private, auth.Operator, "POST /api/v1/hosts/{id}/docker/projects/{project}/update", s.updateHostProject)
	s.route(private, auth.Operator, "POST /api/v1/hosts/{id}/docker/images/remove", s.removeHostImages)
	s.route(private, auth.Viewer, "GET /api/v1/catalogue", s.appCatalogue)
	s.route(private, auth.Viewer, "GET /api/v1/hosts/{id}/apps", s.hostApps)
	s.route(private, auth.Viewer, "GET /api/v1/hosts/{id}/apps/progress", s.hostAppProgress)
	s.route(private, auth.Operator, "POST /api/v1/hosts/{id}/apps/{app}/plan", s.planHostApp)
	s.route(private, auth.Operator, "POST /api/v1/hosts/{id}/apps/{app}/apply", s.applyHostApp)
	s.route(private, auth.Admin, "POST /api/v1/hosts/{id}/apps/{app}/remove", s.removeHostApp)
	s.route(private, auth.Operator, "POST /api/v1/hosts/{id}/apps/{app}/undo", s.undoHostApp)
	s.route(private, auth.Admin, "POST /api/v1/hosts/{id}/apps/{app}/points/{point}/remove", s.removeHostAppPoint)
	s.route(private, auth.Viewer, "GET /api/v1/hosts/{id}/app-sets", s.hostAppSet)
	s.route(private, auth.Admin, "POST /api/v1/hosts/{id}/app-sets", s.startHostAppSet)
	s.route(private, auth.Admin, "POST /api/v1/hosts/{id}/app-sets/{set}/stop", s.stopHostAppSet)
	s.route(private, auth.Viewer, "GET /api/v1/patch-runs", s.patchRuns)
	s.route(private, auth.Operator, "POST /api/v1/patch-runs", s.startPatchRun)
	s.route(private, auth.Operator, "POST /api/v1/patch-runs/{id}/stop", s.stopPatchRun)
	s.route(private, auth.Viewer, "GET /api/v1/schedules", s.listSchedules)
	s.route(private, auth.Admin, "POST /api/v1/schedules", s.saveSchedule)
	s.route(private, auth.Admin, "PUT /api/v1/schedules/{id}", s.saveSchedule)
	s.route(private, auth.Admin, "DELETE /api/v1/schedules/{id}", s.removeSchedule)
	s.route(private, auth.Admin, "POST /api/v1/schedules/{id}/enabled", s.switchSchedule)
	s.route(private, auth.Operator, "POST /api/v1/schedules/{id}/run", s.runSchedule)
	s.route(private, auth.Viewer, "GET /api/v1/schedule-runs/{id}", s.scheduleRun)
	s.route(private, auth.Viewer, "GET /api/v1/alerts", s.listAlerts)
	s.route(private, auth.Admin, "POST /api/v1/alerts/channels", s.saveAlertChannel)
	s.route(private, auth.Admin, "PUT /api/v1/alerts/channels/{id}", s.saveAlertChannel)
	s.route(private, auth.Admin, "DELETE /api/v1/alerts/channels/{id}", s.removeAlertChannel)
	s.route(private, auth.Admin, "POST /api/v1/alerts/channels/{id}/test", s.testAlertChannel)
	s.route(private, auth.Admin, "GET /api/v1/diagnostics", s.getDiagnostics)
	s.route(private, auth.Admin, "POST /api/v1/alerts/telegram-chats", s.telegramChats)
	s.route(private, auth.Admin, "PUT /api/v1/alerts/settings", s.saveAlertSettings)
	s.route(private, auth.Admin, "POST /api/v1/alerts/summary", s.sendSummaryNow)
	private.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, problem{"Not found."})
	})

	mux := http.NewServeMux()
	mux.Handle("/api/", s.signedInOnly(private))
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("GET /api/v1/session", s.getSession)
	mux.HandleFunc("POST /api/v1/setup", s.setUp)
	mux.HandleFunc("POST /api/v1/setup/restore", s.restoreAtSetup)
	mux.HandleFunc("POST /api/v1/session", s.signIn)
	mux.HandleFunc("DELETE /api/v1/session", s.signOut)
	mux.Handle("/", webInterface(files))

	// Refuse changes that another website asks for in this person's browser.
	return s, secure(http.NewCrossOriginProtection().Handler(mux))
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.db.PingContext(r.Context()); err != nil {
		slog.Error("the database does not answer", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "database unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// webInterface serves the built files. Any other address gets the start page,
// because the pages of the interface have addresses of their own.
func webInterface(files fs.FS) http.Handler {
	fileServer := http.FileServerFS(files)
	packed := pack(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if strings.HasPrefix(name, "assets/") {
			if info, err := fs.Stat(files, name); err != nil || info.IsDir() {
				http.NotFound(w, r)
				return
			}
			// The names of these files change with their contents.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			// Either answer may be kept for a browser that asks the other way.
			w.Header().Set("Vary", "Accept-Encoding")
			if small, ok := packed[name]; ok && acceptsGzip(r) {
				w.Header().Set("Content-Encoding", "gzip")
				w.Header().Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
				http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(small))
				return
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		// The icons and what a phone reads to install IBRAMENU as an app. Their
		// names stay the same, so the browser asks each time whether they changed.
		if info, err := fs.Stat(files, name); err == nil && !info.IsDir() && name != "index.html" && !strings.Contains(name, "/") {
			w.Header().Set("Cache-Control", "no-cache")
			if path.Ext(name) == ".webmanifest" {
				w.Header().Set("Content-Type", "application/manifest+json")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		page, err := fs.ReadFile(files, "index.html")
		if err != nil {
			http.Error(w, "The web interface has not been built. Run: make build", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
}

// pack compresses the scripts and styles of the web interface once, when
// IBRAMENU starts. They are about a third of their size that way, which
// someone on a slow connection to their homelab notices.
func pack(files fs.FS) map[string][]byte {
	packed := map[string][]byte{}
	names, _ := fs.Glob(files, "assets/*")
	for _, name := range names {
		switch path.Ext(name) {
		case ".js", ".css", ".svg":
		default:
			continue // pictures and fonts are compressed already
		}
		raw, err := fs.ReadFile(files, name)
		if err != nil {
			continue
		}
		var small bytes.Buffer
		writer, _ := gzip.NewWriterLevel(&small, gzip.BestCompression)
		if _, err := writer.Write(raw); err != nil || writer.Close() != nil || small.Len() >= len(raw) {
			continue
		}
		packed[name] = small.Bytes()
	}
	return packed
}

// acceptsGzip reports whether the browser said it can read gzip.
func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		coding, quality, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(strings.TrimSpace(coding), "gzip") && strings.TrimSpace(quality) != "q=0" {
			return true
		}
	}
	return false
}

// secure adds headers that limit what a page in the browser may do.
func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Warn("could not send an answer", "error", err)
	}
}
