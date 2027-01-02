package demo

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
)

// Everything in this file is made up. The addresses are from the ranges
// that are set aside for examples.

const gib = 1 << 30

func mac(guest int) string { return fmt.Sprintf("bc:24:11:00:%02x:%02x", guest>>8&0xff, guest&0xff) }

// cluster fills the stand-in Proxmox server: two nodes with guests, storage,
// snapshots, backups and a nightly backup job.
func cluster(s *proxmoxtest.Server) {
	now := time.Now()
	day := int64(86400)
	night := now.Truncate(24*time.Hour).Unix() + 2*3600 + 1800 // 02:30 UTC today
	if night > now.Unix() {
		night -= day
	}
	guest := func(kind string, id int, node, name, status string, cpu float64, cpus int, memory, maxMemory float64, disk int, upDays int) map[string]any {
		g := map[string]any{"type": kind, "id": fmt.Sprintf("%s/%d", kind, id), "vmid": id, "node": node, "name": name, "status": status,
			"template": 0, "cpu": cpu, "maxcpu": cpus, "mem": int64(memory * gib), "maxmem": int64(maxMemory * gib), "disk": 0,
			"maxdisk": int64(disk) * gib, "uptime": upDays*86400 + id*37}
		if kind == "lxc" {
			g["disk"] = int64(disk) * gib / 5
		}
		return g
	}
	node := func(name string, cpu float64, cpus int, memory, maxMemory int64) map[string]any {
		return map[string]any{"type": "node", "id": "node/" + name, "node": name, "status": "online", "cpu": cpu, "maxcpu": cpus,
			"mem": memory * gib, "maxmem": maxMemory * gib, "disk": 9 * gib, "maxdisk": 94 * gib, "uptime": 41*86400 + 7200}
	}
	storage := func(nodeName, name, kind, content string, shared int, used, total int64) map[string]any {
		return map[string]any{"type": "storage", "id": "storage/" + nodeName + "/" + name, "node": nodeName, "storage": name,
			"plugintype": kind, "status": "available", "shared": shared, "disk": used * gib, "maxdisk": total * gib, "content": content}
	}
	template := guest("qemu", 9000, "pve1", "debian-13-template", "stopped", 0, 2, 0, 2, 8, 0)
	template["template"], template["uptime"] = 1, 0
	windows := guest("qemu", 103, "pve1", "windows-lab", "stopped", 0, 4, 0, 8, 80, 0)
	windows["uptime"] = 0
	s.Version = "9.3.1"
	// Updates of Proxmox itself, which IBRAMENU shows and never installs.
	s.Updates = map[string][]map[string]any{"pve1": {
		proxmoxtest.Update("pve-manager", "9.3.1", "9.3.2"),
		proxmoxtest.Update("proxmox-kernel-6.17", "6.17.4-1", "6.17.4-2"),
		proxmoxtest.Update("qemu-server", "9.1.6", "9.1.7"),
		proxmoxtest.Update("pve-container", "6.1.2", "6.1.3"),
		proxmoxtest.Update("libpve-storage-perl", "9.1.3", "9.1.4"),
		proxmoxtest.Update("openssl", "3.5.4-1~deb13u1", "3.5.4-1~deb13u2"),
	}}
	s.Resources = []map[string]any{
		node("pve1", 0.14, 16, 38, 64),
		node("pve2", 0.06, 8, 11, 32),
		guest("qemu", 100, "pve1", "web", "running", 0.12, 4, 5.1, 8, 64, 12),
		guest("qemu", 101, "pve1", "media", "running", 0.31, 6, 9.8, 16, 120, 12),
		guest("qemu", 102, "pve2", "home-assistant", "running", 0.04, 2, 1.9, 4, 32, 41),
		windows,
		guest("lxc", 200, "pve2", "dns", "running", 0.004, 1, 0.09, 0.5, 8, 41),
		guest("lxc", 201, "pve1", "proxy", "running", 0.01, 1, 0.2, 1, 8, 12),
		template,
		storage("pve1", "local", "dir", "iso,vztmpl,rootdir,images", 0, 31, 94),
		storage("pve2", "local", "dir", "iso,vztmpl,rootdir,images", 0, 12, 94),
		storage("pve1", "tank", "zfspool", "rootdir,images", 0, 412, 930),
		storage("pve1", "backups", "nfs", "backup", 1, 1310, 4000),
		storage("pve2", "backups", "nfs", "backup", 1, 1310, 4000),
	}
	// Tags, as people set them in Proxmox.
	for _, resource := range s.Resources.([]map[string]any) {
		if tags, ok := map[any]string{100: "apps;prod", 101: "apps;media;prod", 102: "home;prod", 103: "lab", 200: "network;prod", 201: "network;prod"}[resource["vmid"]]; ok {
			resource["tags"] = tags
		}
	}
	s.BackupJobs = []map[string]any{
		{"id": "backup-0a1f3c2d-77e4", "type": "vzdump", "schedule": "02:30", "storage": "backups", "mode": "snapshot",
			"all": 1, "exclude": "103", "next-run": night + day, "notes-template": "{{guestname}}"},
	}
	s.Configs[100] = map[string]any{"name": "web", "net0": "virtio=" + mac(100) + ",bridge=vmbr0,firewall=1"}
	s.Configs[101] = map[string]any{"name": "media", "net0": "virtio=" + mac(101) + ",bridge=vmbr0,firewall=1"}
	s.Configs[102] = map[string]any{"name": "home-assistant", "net0": "virtio=" + mac(102) + ",bridge=vmbr0"}
	s.Configs[103] = map[string]any{"name": "windows-lab", "net0": "e1000=" + mac(103) + ",bridge=vmbr0"}
	s.Configs[200] = map[string]any{"hostname": "dns", "net0": "name=eth0,bridge=vmbr0,hwaddr=" + mac(200) + ",ip=dhcp,type=veth"}
	s.Configs[201] = map[string]any{"hostname": "proxy", "net0": "name=eth0,bridge=vmbr0,hwaddr=" + mac(201) + ",ip=dhcp,type=veth"}
	// The sizes that the Proxmox page lets an administrator change.
	for id, size := range map[int][3]int{100: {4, 8192, 64}, 101: {6, 16384, 120}, 102: {2, 4096, 32}, 103: {4, 8192, 80}} {
		s.Configs[id]["cores"], s.Configs[id]["sockets"], s.Configs[id]["memory"] = size[0], 1, strconv.Itoa(size[1])
		s.Configs[id]["scsi0"] = fmt.Sprintf("tank:vm-%d-disk-0,iothread=1,size=%dG", id, size[2])
		s.Configs[id]["boot"] = "order=scsi0"
	}
	for id, memory := range map[int]int{200: 512, 201: 1024} {
		s.Configs[id]["cores"], s.Configs[id]["memory"], s.Configs[id]["swap"] = 1, memory, 512
		s.Configs[id]["rootfs"] = fmt.Sprintf("tank:subvol-%d-disk-0,size=8G", id)
	}
	s.Snapshots = map[int][]proxmoxtest.Snapshot{
		100: {{Name: "before-upgrade", Description: "Before Docker 29", Time: now.Unix() - 9*day}, {Name: "clean-install", Time: now.Unix() - 120*day}},
		101: {{Name: "before-library-move", Description: "Films moved to the new disk", Time: now.Unix() - 30*day}},
		102: {{Name: "before-2026-12", Description: "Before the December release", Time: now.Unix() - 20*day}},
	}
	// The container dns is on storage that takes no snapshots, so that the
	// demo shows what IBRAMENU says about it and a workflow's backup instead.
	s.NoSnapshots = map[int]bool{200: true}
	s.Backups = nil
	sizes := map[int]int64{100: 21 * gib, 101: 48 * gib, 102: 9 * gib, 200: 700 << 20, 201: 900 << 20}
	names := map[int]string{100: "web", 101: "media", 102: "home-assistant", 200: "dns", 201: "proxy"}
	for id, size := range sizes {
		for ago := int64(0); ago < 3; ago++ {
			s.Backups = append(s.Backups, proxmoxtest.Backup{Storage: "backups", GuestID: id, Time: night - ago*day + int64(id), Size: size - ago*(size/90), Notes: names[id]})
		}
	}
	s.Addresses = map[int]string{}
	// Long enough to see a guest start, short enough not to wait.
	s.TaskTime = 3 * time.Second
}

// machines makes the three Linux servers, each in its own folder under dir.
func machines(dir, version string) ([]*machine, error) {
	system := func(name, osName, id, osVersion, kernel, virtualization string, guest, cpus int, load float64, memory, used, disk, diskUsed float64) ops.SystemFacts {
		return ops.SystemFacts{Hostname: name, OS: osName, OSID: id, OSVersion: osVersion, Kernel: kernel, Arch: "amd64",
			Virtualization: virtualization, CPUs: cpus, Load1: load, MemoryTotal: int64(memory * gib), MemoryUsed: int64(used * gib),
			DiskTotal: int64(disk * gib), DiskUsed: int64(diskUsed * gib), MACs: []string{mac(guest)},
			Disks: []ops.Disk{{Mount: "/", Type: "ext4", Total: int64(disk * gib), Used: int64(diskUsed * gib), Files: int64(disk * 65536), FilesUsed: int64(diskUsed * 21000)}}}
	}
	manage := policy.Policy{System: "manage", Services: "manage", Docker: "manage"}
	common := []ops.Service{
		service("cron.service", "Regular background program processing daemon"),
		service("ibramenu-agent.service", "IBRAMENU agent"),
		service("ssh.service", "OpenBSD Secure Shell server"),
		service("systemd-journald.service", "Journal Service"),
		service("systemd-timesyncd.service", "Network Time Synchronization"),
		service("unattended-upgrades.service", "Unattended Upgrades Shutdown"),
	}
	with := func(more ...ops.Service) []ops.Service { return append(append([]ops.Service{}, more...), common...) }

	// web: a Docker server with apps from the catalogue.
	web, err := newMachine(filepath.Join(dir, "web"), version,
		system("web", "Debian GNU/Linux 13 (trixie)", "debian", "13", "6.12.57+deb13-amd64", "kvm", 100, 4, 0.42, 8, 5.1, 64, 27),
		manage, 12*24*time.Hour, "192.0.2.21")
	if err != nil {
		return nil, err
	}
	web.services = with(service("containerd.service", "containerd container runtime"), service("docker.service", "Docker Application Container Engine"))
	for _, app := range []string{"linkwarden", "uptime-kuma", "vaultwarden", "homarr"} {
		if err := web.installApp(app, nil); err != nil {
			return nil, err
		}
	}
	web.age(5)
	// The registry is said to have a newer image under this name.
	for _, b := range web.docker.boxes {
		if b.Project == "uptime-kuma" {
			web.docker.outdated[b.Image] = "sha256:" + digestOf("newer", b.Image)
		}
	}

	// Earlier updates left images behind that nothing uses.
	longAgo := time.Now().Add(-40 * 24 * time.Hour).Unix()
	web.docker.spare = []ops.Image{
		{ID: "sha256:" + digestOf("image", "uptime-kuma-old"), Tags: []string{"louislam/uptime-kuma:1.23.15"}, Size: 432 << 20, Created: longAgo, KeptFor: "uptime-kuma"},
		{ID: "sha256:" + digestOf("image", "caddy-old"), Tags: []string{"caddy:2.9"}, Size: 48 << 20, Created: longAgo - 30*86400},
		{ID: "sha256:" + digestOf("image", "postgres-old"), Tags: []string{"postgres:16"}, Size: 438 << 20, Created: longAgo - 90*86400},
		{ID: "sha256:" + digestOf("image", "left-over"), Size: 214 << 20, Created: longAgo - 12*86400},
	}

	// media: updates are pending, a service has failed, and IBRAMENU 2
	// left an app behind that can be taken over.
	mediaPolicy := manage
	mediaPolicy.AppAccess = []string{"host-network", "device:/dev/dri"}
	mediaFacts := system("media", "Ubuntu 24.04.3 LTS", "ubuntu", "24.04", "6.8.0-88-generic", "kvm", 101, 6, 1.86, 16, 9.8, 120, 71)
	// Its films and series are on a disk of their own.
	mediaFacts.Disks = append(mediaFacts.Disks, ops.Disk{Mount: "/srv/media", Type: "xfs", Total: 2000 * gib, Used: 1460 * gib, Files: 209715200, FilesUsed: 48211})
	media, err := newMachine(filepath.Join(dir, "media"), version, mediaFacts,
		mediaPolicy, 12*24*time.Hour, "192.0.2.22")
	if err != nil {
		return nil, err
	}
	smbd := service("smbd.service", "Samba SMB Daemon")
	smbd.Active, smbd.Sub = "failed", "failed"
	media.services = with(service("containerd.service", "containerd container runtime"), service("docker.service", "Docker Application Container Engine"), smbd)
	media.updates = []ops.Update{
		{Name: "curl", Current: "8.5.0-2ubuntu10.6", New: "8.5.0-2ubuntu10.7", Security: true},
		{Name: "libcurl4t64", Current: "8.5.0-2ubuntu10.6", New: "8.5.0-2ubuntu10.7", Security: true},
		{Name: "docker-ce", Current: "5:29.1.2-1~ubuntu.24.04~noble", New: "5:29.1.3-1~ubuntu.24.04~noble"},
		{Name: "docker-ce-cli", Current: "5:29.1.2-1~ubuntu.24.04~noble", New: "5:29.1.3-1~ubuntu.24.04~noble"},
		{Name: "linux-image-generic", Current: "6.8.0-88.89", New: "6.8.0-90.91"},
		{Name: "python3-urllib3", Current: "2.0.7-1ubuntu0.2", New: "2.0.7-1ubuntu0.3"},
		{Name: "tzdata", Current: "2025b-0ubuntu0.24.04.1", New: "2025c-0ubuntu0.24.04"},
	}
	for _, app := range []string{"jellyfin", "sonarr", "radarr", "prowlarr"} {
		if err := media.installApp(app, nil); err != nil {
			return nil, err
		}
	}
	// Radarr was installed by an earlier IBRAMENU, so it has an update ready.
	if err := older(filepath.Join(dir, "media"), "radarr", "7.0.4"); err != nil {
		return nil, err
	}
	// What IBRAMENU 2 wrote for Tautulli, with its container.
	old := filepath.Join(dir, "media", "opt/appdata/tautulli")
	if err := os.MkdirAll(old, 0o755); err != nil {
		return nil, err
	}
	compose := "services:\n  tautulli:\n    image: linuxserver/tautulli:2.15.2\n    container_name: tautulli\n" +
		"    volumes:\n      - \"./:/config\"\n    ports:\n      - \"${PORTE}:8181\"\n    restart: unless-stopped\n"
	if err := os.WriteFile(filepath.Join(old, "compose.yaml"), []byte(compose), 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(old, ".env"), []byte("PORTE=8181\n"), 0o644); err != nil {
		return nil, err
	}
	if err := media.docker.up("tautulli", old, "", "", discard{}, time.Now()); err != nil {
		return nil, err
	}
	media.age(11)

	// An earlier update left media waiting for a reboot, which the Linux
	// servers page offers through Proxmox.
	media.reboot = true

	// dns: a small container that IBRAMENU may only look at in part.
	dns, err := newMachine(filepath.Join(dir, "dns"), version,
		system("dns", "Debian GNU/Linux 13 (trixie)", "debian", "13", "6.17.2-1-pve", "lxc", 200, 1, 0.03, 0.5, 0.09, 8, 1.4),
		policy.Policy{System: "manage", Services: "read-only", Docker: "off"}, 41*24*time.Hour, "192.0.2.53")
	if err != nil {
		return nil, err
	}
	dns.services = with(service("unbound.service", "Unbound DNS server"))
	dns.updates = []ops.Update{{Name: "unbound", Current: "1.22.0-2", New: "1.22.0-2+deb13u1", Security: true},
		{Name: "libunbound8", Current: "1.22.0-2", New: "1.22.0-2+deb13u1", Security: true}}
	return []*machine{web, media, dns}, nil
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
