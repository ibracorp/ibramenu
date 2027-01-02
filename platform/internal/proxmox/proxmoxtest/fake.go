// Package proxmoxtest is a fake Proxmox VE server for tests.
package proxmoxtest

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The token that the fake server accepts.
const (
	TokenID = "ibramenu@pve!ibramenu"
	Secret  = "12345678-90ab-cdef-1234-567890abcdef"
)

// The second token that the fake server accepts. It may start and stop guests.
const (
	ActionTokenID = "ibramenu-actions@pve!actions"
	ActionSecret  = "abcdef12-3456-7890-abcd-ef1234567890"
)

// PowerOnly is what a role with only VM.PowerMgmt on /vms gives a token.
func PowerOnly() map[string]map[string]int {
	return map[string]map[string]int{"/vms": {"VM.PowerMgmt": 1}}
}

// Operator is what the role that IBRAMENU suggests gives a token: starting
// and stopping, and everything about snapshots.
func Operator() map[string]map[string]int {
	return map[string]map[string]int{
		"/vms":     {"VM.PowerMgmt": 1, "VM.Snapshot": 1, "VM.Snapshot.Rollback": 1, "VM.Backup": 1},
		"/storage": {"Datastore.AllocateSpace": 1},
	}
}

// Backup is a backup of a guest on a storage of the fake server.
type Backup struct {
	Storage string
	GuestID int
	Time    int64
	Size    int64
	Notes   string
}

// Snapshot is a snapshot of a guest on the fake server.
type Snapshot struct {
	Name, Description string
	Time              int64
}

// Task is something the fake server was asked to do.
type Task struct {
	UPID, Node, Kind, Action string
	GuestID                  int
	// Snapshot and Description are set for actions about snapshots.
	Snapshot, Description string
	// Parameters are what a backup was asked for with.
	Parameters map[string]string
	// Exit is empty while the task runs. "OK" means that it worked.
	Exit    string
	started time.Time
}

// Server is a fake Proxmox server with a certificate that no system trusts,
// like a new installation of Proxmox.
type Server struct {
	*httptest.Server
	// Version is the version of Proxmox VE that the server says it runs.
	// Empty means 8.4.1.
	Version string
	// Rights is the answer of /access/permissions: path -> right -> passed on.
	// Change it before the request you want to test.
	Rights any
	// Resources is the answer of /cluster/resources.
	Resources any
	// BackupJobs is the answer of /cluster/backup. NotBackedUp is the answer
	// of /cluster/backup-info/not-backed-up: leave it nil, and the server
	// works it out from Resources and BackupJobs the way Proxmox does, which
	// counts a job that is turned off. NoBackupRights makes both answer that
	// the token may not read them.
	BackupJobs, NotBackedUp any
	NoBackupRights          bool
	// ClusterTasks is the answer of /cluster/tasks: the tasks that ended
	// recently, newest first.
	ClusterTasks []map[string]any
	// Configs are the settings of each guest, by its ID, as far as a test
	// needs them: the network lines.
	Configs map[int]map[string]any
	// ActionRights is what /access/permissions answers to the action token.
	ActionRights any
	// DeclineActions makes the server answer every action with this reason.
	DeclineActions string
	// TaskTime is how long a task runs before it ends with "OK" by itself.
	// With 0, a task runs until Finish is called.
	TaskTime time.Duration
	// NoSnapshots are the guests, by ID, whose storage cannot take a snapshot.
	// Proxmox says so when it is asked, and a snapshot task for one fails.
	NoSnapshots map[int]bool
	// NoFeatureCheck makes the server refuse the question whether a guest
	// can take a snapshot, as a token without the privilege for it sees.
	NoFeatureCheck bool
	// Snapshots are the snapshots of each guest, by its ID. Tasks that end
	// with "OK" change them.
	Snapshots map[int][]Snapshot
	// Backups are the backups on all storage. A backup task that ends with
	// "OK" adds one.
	Backups []Backup
	// CreateRights is what /access/permissions answers to the create token.
	CreateRights any
	// Bridges are the networks of every node, and Templates the container
	// templates on the storage "local".
	Bridges, Templates []string
	// Appliances is the answer of /nodes/{node}/aplinfo: the container
	// templates that can be downloaded. A download that ends with "OK" adds
	// its template to Templates.
	Appliances []map[string]any
	// ReadSeesBackups lets the read-only token list backups, which Proxmox
	// does not allow.
	ReadSeesBackups bool
	// Privileged marks the containers, by their ID, whose backups only root
	// may restore.
	Privileged map[int]bool
	// Pending are the settings of running virtual machines that wait for a
	// restart, by the ID of the machine.
	Pending map[int]map[string]any
	// settings are the changes that were made at once: see Settings.
	settings []Task
	// Updates are the pending updates of each node, by its name, as the node's
	// own list has them. Like Proxmox, the server only shows them to a token
	// that can merely read from version 9.2.31 on: before that it wants
	// Sys.Modify. UpdatesBroken are the nodes that give no answer about them.
	Updates       map[string][]map[string]any
	UpdatesBroken map[string]bool
	// NodeTasks is each node's own history of tasks, by the node's name,
	// newest first: the answer of /nodes/{node}/tasks. A node without an
	// entry answers with its tasks in ClusterTasks. NodeTasksBroken are the
	// nodes that refuse the question.
	NodeTasks       map[string][]map[string]any
	NodeTasksBroken map[string]bool
	// Repositories says, by the node's name, which of Proxmox's standard
	// package repositories are turned on: "enterprise", "no-subscription",
	// "test". A node without an entry has only "no-subscription" on.
	// Subscriptions is the status of each node's subscription. Without an
	// entry it is "notfound", as on a node that never had one.
	Repositories  map[string]map[string]bool
	Subscriptions map[string]string
	// newCards counts the network cards that got a new hardware address.
	newCards int
	// Addresses are the addresses that running guests got from the network,
	// by their ID. A virtual machine with one runs the QEMU guest agent.
	Addresses map[int]string
	mu        sync.Mutex
	tasks     []*Task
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
		{"type": "lxc", "id": "lxc/201", "vmid": 201, "node": "pve1", "name": "pihole", "status": "running", "template": 0, "tags": "network",
			"cpu": 0.004, "maxcpu": 1, "mem": 96 << 20, "maxmem": 512 << 20, "disk": 1 * gib, "maxdisk": 8 * gib, "uptime": 86400 * 12},
		{"type": "qemu", "id": "qemu/100", "vmid": 100, "node": "pve1", "name": "docker", "status": "running", "template": 0, "tags": "prod;apps",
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
			"shared": 0, "disk": 9 * gib, "maxdisk": 94 * gib, "content": "iso,vztmpl,rootdir,images"},
		{"type": "storage", "id": "storage/pve1/backups", "node": "pve1", "storage": "backups", "plugintype": "nfs", "status": "available",
			"shared": 1, "disk": 700 * gib, "maxdisk": 2000 * gib, "content": "backup"},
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

// notBackedUp lists the guests that no backup job includes, the way Proxmox
// does (PVE/API2/Cluster/BackupInfo.pm and get_included_guests in
// PVE/VZDump.pm). Proxmox never looks at "enabled" there, so a guest that is
// only in a turned-off job is not listed. A job chooses its guests by pool
// if it names one, otherwise by its list, otherwise all but the excluded
// ones, and a job for one node leaves out the guests of the others.
func notBackedUp(resources, backupJobs any) []map[string]any {
	type entry struct {
		Type, Node, Name, Pool string
		VMID                   json.Number
	}
	type job struct {
		VMID, Exclude, Pool, Node string
		All                       json.Number
	}
	var guests []entry
	var jobs []job
	read := func(from, to any) {
		text, _ := json.Marshal(from)
		if err := json.Unmarshal(text, to); err != nil {
			panic("proxmoxtest: can't work out the guests without a backup job: " + err.Error())
		}
	}
	read(resources, &guests)
	read(backupJobs, &jobs)
	split := func(list string) []string {
		return strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ';' || r == ' ' })
	}
	list := []map[string]any{}
	for _, guest := range guests {
		if guest.Type != "qemu" && guest.Type != "lxc" {
			continue
		}
		id := guest.VMID.String()
		included := false
		for _, job := range jobs {
			if job.Node != "" && job.Node != guest.Node {
				continue
			}
			switch {
			case job.Pool != "":
				included = included || guest.Pool == job.Pool
			case job.VMID != "":
				included = included || slices.Contains(split(job.VMID), id)
			case job.All.String() != "" && job.All.String() != "0":
				included = included || !slices.Contains(split(job.Exclude), id)
			}
		}
		if !included {
			number, _ := guest.VMID.Int64()
			line := map[string]any{"vmid": number, "type": guest.Type}
			if guest.Name != "" {
				line["name"] = guest.Name
			}
			list = append(list, line)
		}
	}
	return list
}

// New starts a fake server. Stop it with Close.
func New() *Server {
	s := &Server{Rights: ReadOnly(), ActionRights: Operator(), Snapshots: map[int][]Snapshot{
		100: {{"before-upgrade", "Before Docker 29", 1798300000}, {"clean-install", "", 1790000000}},
	}, Backups: []Backup{
		{"backups", 100, 1798425000, 21 << 30, "docker"},
		{"backups", 100, 1798338600, 20 << 30, "docker"},
		{"backups", 201, 1798425000, 700 << 20, "pihole"},
	}, Resources: Cluster(), BackupJobs: BackupJobs(), Configs: map[int]map[string]any{
		100: {"name": "docker", "net0": "virtio=BC:24:11:2E:C5:4A,bridge=vmbr0,firewall=1", "net1": "virtio=BC:24:11:2E:C5:4B,bridge=vmbr1",
			"cores": 4, "sockets": 1, "memory": "8192", "scsi0": "local:100/vm-100-disk-0.qcow2,iothread=1,size=64G", "ide2": "none,media=cdrom",
			"boot": "order=scsi0;ide2"},
		101: {"name": "windows-test", "cores": 1, "sockets": 2, "memory": "4096", "sata0": "local:101/vm-101-disk-0.qcow2,size=80G"},
		201: {"hostname": "pihole", "net0": "name=eth0,bridge=vmbr0,hwaddr=BC:24:11:AA:BB:01,ip=dhcp,type=veth",
			"cores": 1, "memory": 512, "swap": 512, "rootfs": "local:201/vm-201-disk-0.raw,size=8G", "unprivileged": 1},
	}, Pending: map[int]map[string]any{}}
	mux := http.NewServeMux()
	// token says which of the two tokens a request carries: "read", "action" or "".
	token := func(w http.ResponseWriter, r *http.Request) string {
		switch r.Header.Get("Authorization") {
		case "PVEAPIToken=" + TokenID + "=" + Secret:
			s.Requests.Add(1)
			return "read"
		case "PVEAPIToken=" + ActionTokenID + "=" + ActionSecret:
			return "action"
		case "PVEAPIToken=" + CreateTokenID + "=" + CreateSecret:
			return "create"
		}
		http.Error(w, "authentication failure", http.StatusUnauthorized)
		return ""
	}
	send := func(w http.ResponseWriter, data any) { json.NewEncoder(w).Encode(map[string]any{"data": data}) }
	answer := func(path string, data func(token string) any) {
		mux.HandleFunc("GET /api2/json"+path, func(w http.ResponseWriter, r *http.Request) {
			who := token(w, r)
			if who == "" {
				return
			}
			// The action token has no right to read the inventory.
			if who == "action" && strings.HasPrefix(path, "/cluster") || s.NoBackupRights && strings.HasPrefix(path, "/cluster/backup") {
				http.Error(w, "Permission check failed (/, Sys.Audit)", http.StatusForbidden)
				return
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			send(w, data(who))
		})
	}
	answer("/version", func(string) any {
		version := s.Version
		if version == "" {
			version = "8.4.1"
		}
		release, _, _ := strings.Cut(version, ".")
		if parts := strings.SplitN(version, ".", 3); len(parts) >= 2 {
			release = parts[0] + "." + parts[1]
		}
		return map[string]string{"version": version, "release": release, "repoid": "2a5fa54a8503f96d"}
	})
	answer("/access/permissions", func(who string) any {
		if who == "action" {
			return s.ActionRights
		} else if who == "create" {
			return s.CreateRights
		}
		return s.Rights
	})
	answer("/cluster/resources", func(string) any { return s.Resources })
	answer("/cluster/backup", func(string) any { return s.BackupJobs })
	answer("/cluster/backup-info/not-backed-up", func(string) any {
		if s.NotBackedUp == nil {
			return notBackedUp(s.Resources, s.BackupJobs)
		}
		return s.NotBackedUp
	})
	answer("/cluster/tasks", func(string) any {
		if s.ClusterTasks == nil {
			return []map[string]any{}
		}
		return s.ClusterTasks
	})

	// act starts a task for a guest, if the action token has the right for it.
	act := func(action, right string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			who := token(w, r)
			if who == "" {
				return
			}
			id, err := strconv.Atoi(r.PathValue("id"))
			if err != nil || !(who == "action" && s.actionTokenMay(right) || who == "create" && s.createTokenMay(right)) {
				http.Error(w, "Permission check failed (/vms/"+r.PathValue("id")+", "+right+")", http.StatusForbidden)
				return
			}
			if s.DeclineActions != "" {
				w.WriteHeader(http.StatusInternalServerError)
				json.NewEncoder(w).Encode(map[string]any{"data": nil, "message": s.DeclineActions + "\n"})
				return
			}
			if action == "" {
				action = r.PathValue("action")
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			task := &Task{Node: r.PathValue("node"), Kind: r.PathValue("kind"), Action: action, GuestID: id, started: time.Now(),
				Snapshot: r.PathValue("snapshot"), Description: r.PostFormValue("description")}
			if action == "snapshot" {
				task.Snapshot = r.PostFormValue("snapname")
				if s.NoSnapshots[id] {
					task.Exit = "snapshot feature is not available"
				}
			}
			// The form of the names that Proxmox gives its tasks.
			task.UPID = fmt.Sprintf("UPID:%s:%08X:%08X:%08X:%s:%d:%s:", task.Node, 4000+len(s.tasks), 123456, task.started.Unix(),
				map[string]string{"qemu": "qm", "lxc": "vz"}[task.Kind]+task.Action, id, ActionTokenID)
			s.tasks = append(s.tasks, task)
			send(w, task.UPID)
		}
	}
	guest := "/api2/json/nodes/{node}/{kind}/{id}"
	mux.HandleFunc("POST "+guest+"/status/{action}", act("", "VM.PowerMgmt"))
	mux.HandleFunc("POST "+guest+"/snapshot", act("snapshot", "VM.Snapshot"))
	mux.HandleFunc("POST "+guest+"/snapshot/{snapshot}/rollback", act("rollback", "VM.Snapshot.Rollback"))
	mux.HandleFunc("DELETE "+guest+"/snapshot/{snapshot}", act("delete-snapshot", "VM.Snapshot"))
	mux.HandleFunc("POST /api2/json/nodes/{node}/vzdump", func(w http.ResponseWriter, r *http.Request) {
		who := token(w, r)
		if who == "" {
			return
		}
		id, err := strconv.Atoi(r.PostFormValue("vmid"))
		if who != "action" || err != nil || !s.actionTokenMay("VM.Backup") || !s.actionTokenMay("Datastore.AllocateSpace") {
			http.Error(w, "Permission check failed (/storage/"+r.PostFormValue("storage")+", Datastore.AllocateSpace)", http.StatusForbidden)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		task := &Task{Node: r.PathValue("node"), Action: "backup", GuestID: id, started: time.Now(), Parameters: map[string]string{}}
		for name, values := range r.PostForm {
			task.Parameters[name] = values[0]
		}
		task.UPID = fmt.Sprintf("UPID:%s:%08X:%08X:%08X:vzdump:%d:%s:", task.Node, 4000+len(s.tasks), 123456, task.started.Unix(), id, ActionTokenID)
		s.tasks = append(s.tasks, task)
		send(w, task.UPID)
	})
	mux.HandleFunc("GET /api2/json/nodes/{node}/storage/{storage}/content", func(w http.ResponseWriter, r *http.Request) {
		who := token(w, r)
		if who == "" {
			return
		}
		id, _ := strconv.Atoi(r.URL.Query().Get("vmid"))
		s.mu.Lock()
		defer s.mu.Unlock()
		// Like Proxmox, the list silently leaves out the backups of a guest
		// unless the token has VM.Backup on the guest and
		// Datastore.AllocateSpace on the storage. Reading alone is not enough.
		sees := who == "read" && s.ReadSeesBackups ||
			who == "action" && s.actionTokenMay("VM.Backup") && s.actionTokenMay("Datastore.AllocateSpace") ||
			who == "create" && s.createTokenMay("VM.Backup") && s.createTokenMay("Datastore.AllocateSpace")
		list := []map[string]any{}
		if r.URL.Query().Get("content") == "vztmpl" && r.PathValue("storage") == "local" {
			for _, name := range s.Templates {
				list = append(list, map[string]any{"volid": "local:vztmpl/" + name, "content": "vztmpl", "format": "tzst", "size": 130 << 20})
			}
		}
		for _, backup := range s.Backups {
			if sees && backup.Storage == r.PathValue("storage") && backup.GuestID == id && r.URL.Query().Get("content") == "backup" {
				volume := s.volume(backup)
				_, format, _ := strings.Cut(volume[strings.LastIndex(volume, "/"):], ".")
				list = append(list, map[string]any{"volid": volume,
					"content": "backup", "format": format, "vmid": id, "ctime": backup.Time, "size": backup.Size, "notes": backup.Notes})
			}
		}
		send(w, list)
	})
	mux.HandleFunc("GET "+guest+"/config", func(w http.ResponseWriter, r *http.Request) {
		if token(w, r) != "read" {
			return
		}
		id, _ := strconv.Atoi(r.PathValue("id"))
		s.mu.Lock()
		defer s.mu.Unlock()
		config, ok := s.Configs[id]
		if !ok {
			http.Error(w, "Configuration file does not exist", http.StatusInternalServerError)
			return
		}
		send(w, config)
	})
	mux.HandleFunc("GET "+guest+"/feature", func(w http.ResponseWriter, r *http.Request) {
		if token(w, r) != "read" {
			return
		}
		id, _ := strconv.Atoi(r.PathValue("id"))
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.NoFeatureCheck || r.URL.Query().Get("feature") != "snapshot" {
			http.Error(w, "Permission check failed", http.StatusForbidden)
			return
		}
		has := 1
		if s.NoSnapshots[id] {
			has = 0
		}
		send(w, map[string]any{"hasFeature": has, "nodes": []string{}})
	})
	mux.HandleFunc("GET "+guest+"/snapshot", func(w http.ResponseWriter, r *http.Request) {
		if token(w, r) != "read" {
			return
		}
		id, _ := strconv.Atoi(r.PathValue("id"))
		s.mu.Lock()
		defer s.mu.Unlock()
		// Proxmox lists the state of the guest now as "current".
		list := []map[string]any{{"name": "current", "description": "You are here!"}}
		for _, snapshot := range s.Snapshots[id] {
			list = append(list, map[string]any{"name": snapshot.Name, "description": snapshot.Description, "snaptime": snapshot.Time})
		}
		send(w, list)
	})
	mux.HandleFunc("GET /api2/json/nodes/{node}/tasks/{upid}/status", func(w http.ResponseWriter, r *http.Request) {
		if token(w, r) == "" {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, task := range s.tasks {
			if task.UPID != r.PathValue("upid") || task.Node != r.PathValue("node") {
				continue
			}
			if task.Exit == "" && s.TaskTime > 0 && time.Since(task.started) >= s.TaskTime {
				s.finish(task, "OK")
			}
			if task.Exit == "" {
				send(w, map[string]any{"upid": task.UPID, "status": "running"})
			} else {
				send(w, map[string]any{"upid": task.UPID, "status": "stopped", "exitstatus": task.Exit})
			}
			return
		}
		http.Error(w, "no such task", http.StatusInternalServerError)
	})
	// Like Proxmox: whoever started a task may stop it, and anyone else needs
	// Sys.Modify on the node. A task that has ended is left as it is.
	mux.HandleFunc("DELETE /api2/json/nodes/{node}/tasks/{upid}", func(w http.ResponseWriter, r *http.Request) {
		who := token(w, r)
		if who == "" {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		owner := map[string]string{"read": TokenID, "action": ActionTokenID, "create": CreateTokenID}[who]
		rights := map[string]any{"read": s.Rights, "action": s.ActionRights, "create": s.CreateRights}[who]
		for _, task := range s.tasks {
			if task.UPID != r.PathValue("upid") || task.Node != r.PathValue("node") {
				continue
			}
			if !strings.HasSuffix(task.UPID, ":"+owner+":") && !may(rights, "Sys.Modify") {
				http.Error(w, "Permission check failed (/nodes/"+task.Node+", Sys.Modify)", http.StatusForbidden)
				return
			}
			if task.Exit == "" {
				s.finish(task, "interrupted by signal")
			}
			send(w, nil)
			return
		}
		http.Error(w, "no such task", http.StatusBadRequest)
	})
	mux.HandleFunc("GET /api2/json/nodes/{node}/tasks", func(w http.ResponseWriter, r *http.Request) {
		if token(w, r) == "" {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		node := r.PathValue("node")
		if s.NodeTasksBroken[node] {
			http.Error(w, "No route to host", 595)
			return
		}
		all, own := s.NodeTasks[node]
		if !own {
			for _, task := range s.ClusterTasks {
				if task["node"] == node {
					all = append(all, task)
				}
			}
		}
		// The start of a task, or its end for a test that gives only that.
		began := func(task map[string]any) int64 {
			for _, name := range []string{"starttime", "endtime"} {
				if at, err := strconv.ParseInt(fmt.Sprint(task[name]), 10, 64); err == nil {
					return at
				}
			}
			return 0
		}
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
		if err != nil {
			limit = 50
		}
		list := []map[string]any{}
		for _, task := range all {
			if kind := r.URL.Query().Get("typefilter"); kind != "" && task["type"] != kind || began(task) < since {
				continue
			}
			// The history holds what has ended.
			if _, ended := task["endtime"]; ended && len(list) < limit {
				list = append(list, task)
			}
		}
		send(w, list)
	})
	mux.HandleFunc("GET /api2/json/nodes/{node}/apt/repositories", func(w http.ResponseWriter, r *http.Request) {
		if token(w, r) == "" {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		on, known := s.Repositories[r.PathValue("node")]
		if !known {
			on = map[string]bool{"no-subscription": true}
		}
		standard := []map[string]any{}
		for _, handle := range []string{"enterprise", "no-subscription", "test"} {
			one := map[string]any{"handle": handle, "name": handle}
			// Proxmox leaves the status out for a repository that is not set up.
			if status, set := on[handle]; set {
				one["status"] = status
			}
			standard = append(standard, one)
		}
		send(w, map[string]any{"files": []any{}, "errors": []any{}, "infos": []any{}, "digest": "0", "standard-repos": standard})
	})
	mux.HandleFunc("GET /api2/json/nodes/{node}/subscription", func(w http.ResponseWriter, r *http.Request) {
		if token(w, r) == "" {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		status := s.Subscriptions[r.PathValue("node")]
		if status == "" {
			status = "notfound"
		}
		send(w, map[string]any{"status": status, "message": "There is no subscription key"})
	})
	mux.HandleFunc("GET /api2/json/nodes", func(w http.ResponseWriter, r *http.Request) {
		if token(w, r) == "" {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		list := []map[string]any{}
		resources, _ := s.Resources.([]map[string]any)
		for _, resource := range resources {
			if resource["type"] == "node" {
				list = append(list, map[string]any{"node": resource["node"], "status": resource["status"], "type": "node"})
			}
		}
		send(w, list)
	})
	mux.HandleFunc("GET /api2/json/nodes/{node}/apt/update", func(w http.ResponseWriter, r *http.Request) {
		who := token(w, r)
		if who == "" {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		node := r.PathValue("node")
		rights := map[string]any{"read": s.Rights, "action": s.ActionRights, "create": s.CreateRights}[who]
		if !may(rights, "Sys.Modify") && !(s.auditorSeesUpdates() && may(rights, "Sys.Audit")) {
			http.Error(w, "Permission check failed (/nodes/"+node+", Sys.Modify)", http.StatusForbidden)
			return
		}
		if s.UpdatesBroken[node] {
			// What a node answers when it cannot reach the node that was asked about.
			http.Error(w, "No route to host", 595)
			return
		}
		list := s.Updates[node]
		if list == nil {
			list = []map[string]any{}
		}
		send(w, list)
	})
	s.addCreate(mux, token, send)
	s.Server = httptest.NewTLSServer(mux)
	return s
}

// may reports whether the answer of /access/permissions has a right on any path.
func may(rights any, right string) bool {
	paths, _ := rights.(map[string]map[string]int)
	for _, granted := range paths {
		if granted[right] != 0 {
			return true
		}
	}
	return false
}

// auditorSeesUpdates reports whether the server's version is 9.2.31 or
// later, from which Proxmox shows pending updates to a token with Sys.Audit.
func (s *Server) auditorSeesUpdates() bool {
	version := s.Version
	if version == "" {
		version = "8.4.1"
	}
	var major, minor, patch int
	fmt.Sscanf(version, "%d.%d.%d", &major, &minor, &patch)
	return major > 9 || major == 9 && (minor > 2 || minor == 2 && patch >= 31)
}

// Update is one pending update in the form Proxmox lists it.
func Update(name, from, to string) map[string]any {
	return map[string]any{"Package": name, "Title": name, "Description": name, "Origin": "Proxmox", "OldVersion": from, "Version": to,
		"Priority": "optional", "Section": "admin", "Arch": "amd64"}
}

// actionTokenMay reports whether ActionRights has a right on any path.
func (s *Server) actionTokenMay(right string) bool {
	paths, _ := s.ActionRights.(map[string]map[string]int)
	for _, rights := range paths {
		if rights[right] != 0 {
			return true
		}
	}
	return false
}

// SetClusterTasks replaces the answer of /cluster/tasks.
func (s *Server) SetClusterTasks(tasks []map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ClusterTasks = tasks
}

// Tasks returns a copy of everything the server was asked to do, oldest first.
func (s *Server) Tasks() []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	tasks := make([]Task, len(s.tasks))
	for i, task := range s.tasks {
		tasks[i] = *task
	}
	return tasks
}

// Finish ends the oldest task that still runs, with "OK" or with the reason
// why it failed.
func (s *Server) Finish(exit string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, task := range s.tasks {
		if task.Exit == "" {
			s.finish(task, exit)
			return
		}
	}
}

// finish ends a task. One that worked changes the status of its guest, if
// Resources is still the list that Cluster made.
func (s *Server) finish(task *Task, exit string) {
	task.Exit = exit
	if s.finishCreate(task, exit) {
		return
	}
	resources, ok := s.Resources.([]map[string]any)
	if exit != "OK" {
		return
	}
	switch task.Action {
	case "download":
		if !slices.Contains(s.Templates, task.Parameters["template"]) {
			s.Templates = append(slices.Clone(s.Templates), task.Parameters["template"])
		}
		return
	case "backup":
		s.Backups = append(s.Backups, Backup{task.Parameters["storage"], task.GuestID, task.started.Unix(), 1 << 30, ""})
		return
	case "snapshot":
		s.Snapshots[task.GuestID] = append(s.Snapshots[task.GuestID], Snapshot{task.Snapshot, task.Description, task.started.Unix()})
		return
	case "delete-snapshot":
		s.Snapshots[task.GuestID] = slices.DeleteFunc(s.Snapshots[task.GuestID], func(s Snapshot) bool { return s.Name == task.Snapshot })
		return
	}
	if !ok {
		return
	}
	for i, resource := range resources {
		if resource["vmid"] != task.GuestID {
			continue
		}
		// A new map, because another request may be reading the old one.
		changed := map[string]any{}
		for name, value := range resource {
			changed[name] = value
		}
		// Stopping or restarting a machine through Proxmox applies what waited for it.
		if task.Action == "stop" || task.Action == "shutdown" || task.Action == "reboot" {
			s.applyPending(task.GuestID, changed)
		}
		// A guest that is rolled back to a snapshot without memory is stopped.
		if task.Action == "stop" || task.Action == "shutdown" || task.Action == "rollback" {
			changed["status"], changed["cpu"], changed["mem"], changed["uptime"] = "stopped", 0, 0, 0
		} else {
			changed["status"], changed["uptime"] = "running", 1
		}
		resources[i] = changed
	}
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
