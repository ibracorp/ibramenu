package proxmoxtest

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The third token that the fake server accepts. It may create guests.
const (
	CreateTokenID = "ibramenu-create@pve!create"
	CreateSecret  = "0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0"
)

// Creator is what the role that IBRAMENU suggests for creating guests gives a token.
func Creator() map[string]map[string]int {
	return map[string]map[string]int{
		"/vms": {"VM.Allocate": 1, "VM.Clone": 1, "VM.Config.CPU": 1, "VM.Config.Memory": 1, "VM.Config.Disk": 1, "VM.Config.Network": 1,
			"VM.Config.Options": 1, "VM.Config.Cloudinit": 1, "VM.PowerMgmt": 1, "VM.Backup": 1, "VM.Audit": 1},
		"/storage":   {"Datastore.AllocateSpace": 1, "Datastore.Audit": 1},
		"/sdn/zones": {"SDN.Use": 1},
	}
}

// Appliances is a short piece of the list of container templates that Proxmox
// offers for download, in the form of /nodes/{node}/aplinfo.
func Appliances() []map[string]any {
	one := func(section, os, version, file, headline string) map[string]any {
		return map[string]any{"template": file, "type": "lxc", "package": strings.SplitN(file, "_", 2)[0], "os": os, "version": version,
			"section": section, "headline": headline, "architecture": "amd64", "source": "https://www.proxmox.com",
			"location": "http://download.proxmox.com/images/" + section + "/" + file, "sha512sum": strings.Repeat("0", 128)}
	}
	return []map[string]any{
		one("turnkeylinux", "debian-12", "18.1-1", "debian-12-turnkey-nextcloud_18.1-1_amd64.tar.gz", "TurnKey Nextcloud"),
		one("system", "ubuntu-24.04", "24.04-2", "ubuntu-24.04-standard_24.04-2_amd64.tar.zst", "Ubuntu 24.04 Noble (standard)"),
		one("system", "debian-13", "13.1-2", "debian-13-standard_13.1-2_amd64.tar.zst", "Debian 13 Trixie (standard)"),
		one("system", "debian-12", "12.12-1", "debian-12-standard_12.12-1_amd64.tar.zst", "Debian 12 Bookworm (standard)"),
		one("system", "alpine-3.22", "20250617", "alpine-3.22-default_20250617_amd64.tar.xz", "LXC default image for alpine 3.22 (20250617)"),
		one("system", "rockylinux-10", "20251001", "rockylinux-10-default_20251001_amd64.tar.xz", "LXC default image for rockylinux 10 (20251001)"),
		one("mail", "debian-12", "9.0-1", "proxmox-mail-gateway-9.0-standard_9.0-1_amd64.tar.zst", "Proxmox Mail Gateway 9.0"),
		{"template": "pve-web-news", "type": "news", "package": "pve-web-news"},
	}
}

// WithTemplateDownload gives the create token the privilege to download
// container templates, as the setup command does when asked.
func (s *Server) WithTemplateDownload() {
	s.mu.Lock()
	defer s.mu.Unlock()
	rights := Creator()
	rights["/storage"]["Datastore.AllocateTemplate"] = 1
	s.CreateRights = rights
}

// applyPending makes the settings that waited for a restart the settings of
// a guest, and shows them in its line of the list of everything. Callers
// hold s.mu.
func (s *Server) applyPending(id int, resource map[string]any) {
	waiting := s.Pending[id]
	if len(waiting) == 0 {
		return
	}
	delete(s.Pending, id)
	config := maps.Clone(s.Configs[id])
	maps.Copy(config, waiting)
	s.Configs[id] = config
	if cores, err := strconv.Atoi(fmt.Sprint(waiting["cores"])); err == nil {
		resource["maxcpu"] = cores
	}
	if memory, err := strconv.Atoi(fmt.Sprint(waiting["memory"])); err == nil {
		resource["maxmem"] = int64(memory) << 20
	}
}

// Settings returns the changes to the processor and memory of guests that
// the server was asked for, oldest first. They are not tasks: Proxmox makes
// them at once.
func (s *Server) Settings() []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.settings)
}

// createTokenMay reports whether CreateRights has a right on any path.
func (s *Server) createTokenMay(right string) bool {
	paths, _ := s.CreateRights.(map[string]map[string]int)
	for _, rights := range paths {
		if rights[right] != 0 {
			return true
		}
	}
	return false
}

// templateConfig is the template 9000 of Cluster: a Debian cloud image
// with a Cloud-Init drive.
func templateConfig() map[string]any {
	return map[string]any{"name": "debian-13-template", "template": 1, "cores": 2, "sockets": 1, "memory": "2048",
		"net0": "virtio,bridge=vmbr0", "scsi0": "local:9000/base-9000-disk-0.qcow2,size=8G",
		"ide2": "local:cloudinit,media=cdrom", "boot": "order=scsi0;ide2", "scsihw": "virtio-scsi-single"}
}

// backupOf finds a backup by the name Proxmox gives it, and the guest that
// it is a backup of. Callers hold s.mu.
func (s *Server) backupOf(volume string) (*Backup, map[string]any) {
	for _, backup := range s.Backups {
		if s.volume(backup) == volume {
			_, guest := s.guestOf(backup.GuestID)
			return &backup, guest
		}
	}
	return nil, nil
}

// volume is the name Proxmox gives a backup. Callers hold s.mu.
func (s *Server) volume(backup Backup) string {
	kind, format := "qemu", "vma.zst"
	if _, guest := s.guestOf(backup.GuestID); guest != nil && guest["type"] == "lxc" {
		kind, format = "lxc", "tar.zst"
	}
	return fmt.Sprintf("%s:backup/vzdump-%s-%d-%s.%s", backup.Storage, kind, backup.GuestID,
		time.Unix(backup.Time, 0).UTC().Format("2006_01_02-15_04_05"), format)
}

// guestOf finds a guest in Resources. Callers hold s.mu.
func (s *Server) guestOf(id int) (int, map[string]any) {
	resources, _ := s.Resources.([]map[string]any)
	for i, resource := range resources {
		if resource["vmid"] == id {
			return i, resource
		}
	}
	return -1, nil
}

// addCreate adds what the create token can ask for.
func (s *Server) addCreate(mux *http.ServeMux, token func(http.ResponseWriter, *http.Request) string, send func(http.ResponseWriter, any)) {
	s.CreateRights = Creator()
	s.Bridges = []string{"vmbr0", "vmbr1"}
	s.Templates = []string{"debian-13-standard_13.1-2_amd64.tar.zst", "ubuntu-24.04-standard_24.04-2_amd64.tar.zst"}
	if s.Configs == nil {
		s.Configs = map[int]map[string]any{}
	}
	s.Configs[9000] = templateConfig()

	s.Appliances = Appliances()
	// refuse answers like Proxmox when a right is missing.
	refuse := func(w http.ResponseWriter, path, right string) {
		w.WriteHeader(http.StatusForbidden)
		json.NewEncoder(w).Encode(map[string]any{"data": nil, "message": "Permission check failed (" + path + ", " + right + ")\n"})
	}
	decline := func(w http.ResponseWriter, reason string) {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]any{"data": nil, "message": reason + "\n"})
	}
	// begin checks the token and its rights. It returns false if it answered.
	begin := func(w http.ResponseWriter, r *http.Request, path string, rights ...string) bool {
		who := token(w, r)
		if who == "" {
			return false
		}
		for _, right := range rights {
			if who != "create" || !s.createTokenMay(right) {
				refuse(w, path, right)
				return false
			}
		}
		if s.DeclineActions != "" {
			decline(w, s.DeclineActions)
			return false
		}
		return true
	}
	// start adds a task and answers with its name. Callers hold s.mu.
	start := func(w http.ResponseWriter, r *http.Request, kind, action string, id int) *Task {
		r.ParseForm()
		task := &Task{Node: r.PathValue("node"), Kind: kind, Action: action, GuestID: id, started: time.Now(), Parameters: map[string]string{}}
		for name, values := range r.PostForm {
			task.Parameters[name] = values[0]
		}
		task.UPID = fmt.Sprintf("UPID:%s:%08X:%08X:%08X:%s:%d:%s:", task.Node, 4000+len(s.tasks), 123456, task.started.Unix(),
			map[string]string{"qemu": "qm", "lxc": "vz"}[kind]+action, id, CreateTokenID)
		s.tasks = append(s.tasks, task)
		send(w, task.UPID)
		return task
	}
	mac := func(id int) string { return fmt.Sprintf("BC:24:11:%02X:%02X:%02X", id>>16&0xff, id>>8&0xff, id&0xff) }

	mux.HandleFunc("GET /api2/json/cluster/nextid", func(w http.ResponseWriter, r *http.Request) {
		if token(w, r) != "read" {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		id := 100
		for ; ; id++ {
			if at, _ := s.guestOf(id); at < 0 {
				break
			}
		}
		send(w, strconv.Itoa(id)) // Proxmox answers with text
	})
	// Every user of Proxmox may read what can be downloaded.
	mux.HandleFunc("GET /api2/json/nodes/{node}/aplinfo", func(w http.ResponseWriter, r *http.Request) {
		if token(w, r) == "" {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		send(w, s.Appliances)
	})
	mux.HandleFunc("POST /api2/json/nodes/{node}/aplinfo", func(w http.ResponseWriter, r *http.Request) {
		if !begin(w, r, "/storage/"+r.PostFormValue("storage"), "Datastore.AllocateTemplate") {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, appliance := range s.Appliances {
			if appliance["template"] == r.PostFormValue("template") && appliance["type"] == "lxc" {
				start(w, r, "", "download", 0)
				return
			}
		}
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"data": nil, "errors": map[string]string{"template": "no such template"}})
	})
	mux.HandleFunc("GET /api2/json/nodes/{node}/network", func(w http.ResponseWriter, r *http.Request) {
		if token(w, r) != "read" {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		list := []map[string]any{}
		for _, bridge := range s.Bridges {
			list = append(list, map[string]any{"iface": bridge, "type": "bridge", "active": 1})
		}
		send(w, list)
	})
	mux.HandleFunc("GET /api2/json/nodes/{node}/qemu/{id}/agent/network-get-interfaces", func(w http.ResponseWriter, r *http.Request) {
		if token(w, r) != "read" {
			return
		}
		id, _ := strconv.Atoi(r.PathValue("id"))
		s.mu.Lock()
		defer s.mu.Unlock()
		address := s.Addresses[id]
		if address == "" {
			http.Error(w, `{"data":null,"message":"No QEMU guest agent configured\n"}`, http.StatusInternalServerError)
			return
		}
		send(w, map[string]any{"result": []map[string]any{
			{"name": "lo", "ip-addresses": []map[string]any{{"ip-address": "127.0.0.1", "ip-address-type": "ipv4"}}},
			{"name": "eth0", "ip-addresses": []map[string]any{
				{"ip-address": "fe80::1", "ip-address-type": "ipv6"}, {"ip-address": address, "ip-address-type": "ipv4"}}},
		}})
	})
	mux.HandleFunc("GET /api2/json/nodes/{node}/lxc/{id}/interfaces", func(w http.ResponseWriter, r *http.Request) {
		if token(w, r) != "read" {
			return
		}
		id, _ := strconv.Atoi(r.PathValue("id"))
		s.mu.Lock()
		defer s.mu.Unlock()
		list := []map[string]any{{"name": "lo", "inet": "127.0.0.1/8", "hwaddr": "00:00:00:00:00:00"}}
		if address := s.Addresses[id]; address != "" {
			list = append(list, map[string]any{"name": "eth0", "inet": address + "/24", "hwaddr": mac(id)})
		} else {
			list = append(list, map[string]any{"name": "eth0", "hwaddr": mac(id)})
		}
		send(w, list)
	})
	// restore starts the task that makes a new guest from a backup.
	restore := func(w http.ResponseWriter, r *http.Request, kind, volume string) {
		id, err := strconv.Atoi(r.PostFormValue("vmid"))
		s.mu.Lock()
		backup, from := s.backupOf(volume)
		s.mu.Unlock()
		switch {
		case err != nil || backup == nil:
			decline(w, "volume '"+volume+"' does not exist")
			return
		case from == nil || from["type"] != kind:
			decline(w, "unable to restore: the archive is not a backup of this kind of guest")
			return
		}
		// A backup of another guest can only be read with VM.Backup on that guest.
		if !begin(w, r, "/vms/"+strconv.Itoa(backup.GuestID), "VM.Backup") || !begin(w, r, "/vms/"+r.PostFormValue("vmid"), "VM.Allocate") ||
			!begin(w, r, "/storage/"+r.PostFormValue("storage"), "Datastore.AllocateSpace") {
			return
		}
		if s.Privileged[backup.GuestID] && !begin(w, r, "/", "Sys.Modify") {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if at, _ := s.guestOf(id); at >= 0 {
			decline(w, fmt.Sprintf("unable to restore %s %d - already existing on node '%s'", map[string]string{"qemu": "VM", "lxc": "CT"}[kind], id, r.PathValue("node")))
			return
		}
		task := start(w, r, kind, "restore", id)
		// The new guest is there, locked, while Proxmox copies its disks.
		copy := maps.Clone(from)
		copy["id"], copy["vmid"], copy["node"] = kind+"/"+strconv.Itoa(id), id, task.Node
		copy["status"], copy["cpu"], copy["mem"], copy["uptime"] = "stopped", 0, 0, 0
		resources, _ := s.Resources.([]map[string]any)
		s.Resources = append(resources, copy)
		config := maps.Clone(s.Configs[backup.GuestID])
		if config == nil {
			config = map[string]any{}
		}
		config["lock"] = "create"
		s.Configs[id] = config
	}
	mux.HandleFunc("POST /api2/json/nodes/{node}/qemu", func(w http.ResponseWriter, r *http.Request) {
		restore(w, r, "qemu", r.PostFormValue("archive"))
	})
	mux.HandleFunc("POST /api2/json/nodes/{node}/lxc", func(w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("restore") == "1" {
			restore(w, r, "lxc", r.PostFormValue("ostemplate"))
			return
		}
		id, err := strconv.Atoi(r.PostFormValue("vmid"))
		storage, _, _ := strings.Cut(r.PostFormValue("rootfs"), ":")
		bridge := regexp.MustCompile(`bridge=([^,]+)`).FindStringSubmatch(r.PostFormValue("net0"))
		if err != nil || bridge == nil || !begin(w, r, "/vms/"+r.PostFormValue("vmid"), "VM.Allocate") ||
			!begin(w, r, "/storage/"+storage, "Datastore.AllocateSpace") || !begin(w, r, "/sdn/zones/localnetwork/"+bridge[1], "SDN.Use") {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if at, _ := s.guestOf(id); at >= 0 {
			decline(w, fmt.Sprintf("CT %d already exists on node '%s'", id, r.PathValue("node")))
			return
		}
		task := start(w, r, "lxc", "create", id)
		p := task.Parameters
		cores, _ := strconv.Atoi(p["cores"])
		memory, _ := strconv.Atoi(p["memory"])
		resources, _ := s.Resources.([]map[string]any)
		s.Resources = append(resources, map[string]any{"type": "lxc", "id": "lxc/" + p["vmid"], "vmid": id, "node": task.Node, "name": p["hostname"],
			"status": "stopped", "template": 0, "cpu": 0, "maxcpu": cores, "mem": 0, "maxmem": memory << 20, "uptime": 0})
		s.Configs[id] = map[string]any{"hostname": p["hostname"], "description": p["description"], "cores": cores, "memory": memory,
			"rootfs": p["rootfs"] + "G", "net0": strings.Replace(p["net0"], "name=eth0,", "name=eth0,hwaddr="+mac(id)+",", 1),
			"unprivileged": 1, "features": p["features"], "ostype": "debian", "arch": "amd64", "lock": "create"}
	})
	guest := "/api2/json/nodes/{node}/{kind}/{id}"
	mux.HandleFunc("POST "+guest+"/clone", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PostFormValue("newid"))
		from, _ := strconv.Atoi(r.PathValue("id"))
		if err != nil || !begin(w, r, "/vms/"+r.PathValue("id"), "VM.Clone") || !begin(w, r, "/vms/"+r.PostFormValue("newid"), "VM.Allocate") ||
			!begin(w, r, "/storage/"+r.PostFormValue("storage"), "Datastore.AllocateSpace") || !begin(w, r, "/sdn/zones/localnetwork/vmbr0", "SDN.Use") {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		_, template := s.guestOf(from)
		if at, _ := s.guestOf(id); at >= 0 || template == nil {
			decline(w, fmt.Sprintf("unable to create VM %d: config file already exists", id))
			return
		}
		task := start(w, r, "qemu", "clone", id)
		config := maps.Clone(s.Configs[from])
		delete(config, "template")
		config["name"], config["description"], config["lock"] = task.Parameters["name"], task.Parameters["description"], "clone"
		// As Proxmox does: the card keeps its settings and gets an address of its own.
		card, _ := config["net0"].(string)
		model, rest, _ := strings.Cut(card, ",")
		if model, _, _ = strings.Cut(model, "="); model == "" {
			model, rest = "virtio", "bridge=vmbr0"
		}
		config["net0"] = model + "=" + mac(id) + "," + rest
		config["scsi0"] = fmt.Sprintf("%s:%d/vm-%d-disk-0.qcow2,size=8G", task.Parameters["storage"], id, id)
		s.Configs[id] = config
		resources, _ := s.Resources.([]map[string]any)
		s.Resources = append(resources, map[string]any{"type": "qemu", "id": "qemu/" + task.Parameters["newid"], "vmid": id, "node": task.Node,
			"name": task.Parameters["name"], "status": "stopped", "template": 0, "cpu": 0, "maxcpu": template["maxcpu"], "mem": 0,
			"maxmem": template["maxmem"], "uptime": 0})
	})
	// The right that each setting of a virtual machine needs.
	settings := map[string]string{"cores": "VM.Config.CPU", "memory": "VM.Config.Memory", "net0": "VM.Config.Network",
		"ipconfig0": "VM.Config.Network", "nameserver": "VM.Config.Network", "ciuser": "VM.Config.Cloudinit", "cipassword": "VM.Config.Cloudinit", "sshkeys": "VM.Config.Cloudinit",
		"onboot": "VM.Config.Options", "agent": "VM.Config.Options"}
	mux.HandleFunc("POST "+guest+"/config", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		r.ParseForm()
		for name := range r.PostForm {
			right, known := settings[name]
			if !known {
				decline(w, "Parameter verification failed. ("+name+")")
				return
			}
			if !begin(w, r, "/vms/"+r.PathValue("id"), right) {
				return
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.Configs[id] == nil {
			decline(w, "Configuration file does not exist")
			return
		}
		start(w, r, r.PathValue("kind"), "config", id)
	})
	// The change that Proxmox makes at once. A running virtual machine keeps
	// its processor and memory until it is restarted, a container does not.
	mux.HandleFunc("PUT "+guest+"/config", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		r.ParseForm()
		for name := range r.PostForm {
			right, known := map[string]string{"cores": "VM.Config.CPU", "memory": "VM.Config.Memory", "onboot": "VM.Config.Options"}[name]
			if !known {
				decline(w, "Parameter verification failed. ("+name+")")
				return
			}
			if !begin(w, r, "/vms/"+r.PathValue("id"), right) {
				return
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		at, resource := s.guestOf(id)
		if s.Configs[id] == nil || resource == nil {
			decline(w, "Configuration file does not exist")
			return
		}
		asked := map[string]string{"cores": r.PostFormValue("cores"), "memory": r.PostFormValue("memory")}
		if r.PostForm.Has("onboot") {
			asked["onboot"] = r.PostFormValue("onboot")
		}
		s.settings = append(s.settings, Task{Node: r.PathValue("node"), Kind: r.PathValue("kind"), Action: "set", GuestID: id, Parameters: asked})
		values := map[string]any{}
		for name := range r.PostForm {
			values[name] = r.PostFormValue(name)
		}
		if r.PathValue("kind") == "qemu" && resource["status"] == "running" {
			waiting := maps.Clone(s.Pending[id])
			if waiting == nil {
				waiting = map[string]any{}
			}
			maps.Copy(waiting, values)
			s.Pending[id] = waiting
		} else {
			s.Pending[id] = values
			changed := maps.Clone(resource)
			s.applyPending(id, changed)
			resources := s.Resources.([]map[string]any)
			s.Resources = append(append(append([]map[string]any{}, resources[:at]...), changed), resources[at+1:]...)
		}
		send(w, nil)
	})
	mux.HandleFunc("GET "+guest+"/pending", func(w http.ResponseWriter, r *http.Request) {
		if token(w, r) != "read" {
			return
		}
		id, _ := strconv.Atoi(r.PathValue("id"))
		s.mu.Lock()
		defer s.mu.Unlock()
		list := []map[string]any{}
		for name, value := range s.Configs[id] {
			entry := map[string]any{"key": name, "value": value}
			if waiting, found := s.Pending[id][name]; found {
				entry["pending"] = waiting
			}
			list = append(list, entry)
		}
		send(w, list)
	})
	mux.HandleFunc("PUT "+guest+"/resize", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		if !begin(w, r, "/vms/"+r.PathValue("id"), "VM.Config.Disk") {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, found := s.Configs[id][r.PostFormValue("disk")]; !found {
			decline(w, "disk does not exist")
			return
		}
		start(w, r, r.PathValue("kind"), "resize", id)
	})
	mux.HandleFunc("DELETE "+guest, func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		if !begin(w, r, "/vms/"+r.PathValue("id"), "VM.Allocate") {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		_, found := s.guestOf(id)
		switch {
		case found == nil:
			decline(w, "Configuration file does not exist")
		case found["status"] == "running":
			decline(w, fmt.Sprintf("unable to destroy guest %d: it is running", id))
		default:
			start(w, r, r.PathValue("kind"), "destroy", id)
		}
	})
}

// finishCreate ends a task that the create token started. It reports
// whether the task was one of those. Callers hold s.mu.
func (s *Server) finishCreate(task *Task, exit string) bool {
	at, _ := s.guestOf(task.GuestID)
	resources, _ := s.Resources.([]map[string]any)
	remove := func() {
		if at >= 0 {
			// A new list, because another request may be reading the old one.
			s.Resources = append(append([]map[string]any{}, resources[:at]...), resources[at+1:]...)
		}
		delete(s.Configs, task.GuestID)
	}
	change := func(with func(config map[string]any)) {
		if config := maps.Clone(s.Configs[task.GuestID]); config != nil {
			with(config)
			s.Configs[task.GuestID] = config
		}
	}
	switch task.Action {
	case "create", "clone", "restore":
		if exit != "OK" {
			remove() // Proxmox clears away what it had begun
		} else {
			change(func(config map[string]any) { delete(config, "lock") })
		}
	case "config":
		if exit == "OK" {
			change(func(config map[string]any) {
				for name, value := range task.Parameters {
					// As Proxmox does: a network card that is sent without a
					// hardware address is a new card with a new address.
					if model, rest, found := strings.Cut(value, ","); name == "net0" && found && !strings.Contains(model, "=") {
						s.newCards++
						value = fmt.Sprintf("%s=BC:24:11:00:%02X:%02X,%s", model, s.newCards, task.GuestID%256, rest)
					}
					config[name] = value
				}
			})
		}
	case "resize":
		if exit == "OK" {
			change(func(config map[string]any) {
				disk, _ := config[task.Parameters["disk"]].(string)
				config[task.Parameters["disk"]] = regexp.MustCompile(`size=\w+`).ReplaceAllString(disk, "size="+task.Parameters["size"])
			})
		}
	case "destroy":
		if exit == "OK" {
			remove()
		}
	default:
		return false
	}
	return true
}
