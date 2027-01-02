package proxmox_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
)

func TestStopARunningBackup(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, true)
	if _, err := f.service.StopJob(t.Context(), 99, "Ada"); !errors.Is(err, proxmox.ErrNoJob) {
		t.Errorf("a job that does not exist: got %v, want ErrNoJob", err)
	}

	// Taking a snapshot is short, and stopping it halfway would leave a mess.
	job, err := f.service.Act(t.Context(), id, 100, proxmox.Order{Action: "snapshot", Snapshot: "before"}, "Ada")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.StopJob(t.Context(), job.ID, "Ada"); !errors.Is(err, proxmox.ErrNotStoppable) {
		t.Errorf("stop a snapshot: got %v, want ErrNotStoppable", err)
	}
	f.fake.Finish("OK")
	f.service.CheckJobs(t.Context())

	job, err = f.service.Act(t.Context(), id, 101, proxmox.Order{Action: "backup", Storage: "backups", Mode: "snapshot"}, "Ada")
	if err != nil {
		t.Fatal(err)
	}
	// A token that neither started the task nor may stop the tasks of others.
	f.fake.ActionRights = proxmoxtest.PowerOnly()
	stopped, err := f.service.StopJob(t.Context(), job.ID, "Grace")
	if err != nil || stopped.State != "running" || stopped.Detail != "Stop requested by Grace." {
		t.Fatalf("stop by the token that started it: %+v, %v", stopped, err)
	}
	if task := f.fake.Tasks()[1]; task.Exit != "interrupted by signal" {
		t.Errorf("Proxmox's task ended as %q", task.Exit)
	}
	// Asked twice, before IBRAMENU has looked at the task again: no harm.
	if _, err := f.service.StopJob(t.Context(), job.ID, "Grace"); err != nil {
		t.Errorf("a second stop: %v", err)
	}
	f.service.CheckJobs(t.Context())
	jobs, _ := f.service.Jobs(t.Context(), id)
	const detail = "Stopped by Grace. Proxmox removes the unfinished backup file, and starts the guest again if the backup had shut it down."
	if jobs[0].State != "stopped" || jobs[0].Detail != detail {
		t.Errorf("the job: %+v", jobs[0])
	}
	if _, err := f.service.StopJob(t.Context(), job.ID, "Grace"); !errors.Is(err, proxmox.ErrJobEnded) {
		t.Errorf("stop a job that has ended: got %v, want ErrJobEnded", err)
	}
	// The guest is free again.
	if _, err := f.service.Act(t.Context(), id, 101, proxmox.Order{Action: "start"}, "Ada"); err != nil {
		t.Errorf("start after the stopped backup: %v", err)
	}

	log := "\n" + strings.Join(f.auditLog(t), "\n") + "\n"
	for _, line := range []string{
		"Ada | stop a running action | take snapshot: pve vm 100 (docker) snapshot before | refused: " + proxmox.ErrNotStoppable.Error(),
		"Grace | stop a running action | back up guest: pve vm 101 (windows-test) to storage backups | refused: " + proxmox.ErrJobEnded.Error(),
		"Ada | back up guest | pve vm 101 (windows-test) to storage backups | stopped: " + detail,
	} {
		if n := strings.Count(log, "\n"+line+"\n"); n != 1 {
			t.Errorf("the audit log has this line %d times, want once: %s\n%s", n, line, log)
		}
	}
	if n := strings.Count(log, "Grace | stop a running action | back up guest: pve vm 101 (windows-test) to storage backups | requested\n"); n != 2 {
		t.Errorf("the audit log has the request %d times, want twice\n%s", n, log)
	}
}

func TestABackupThatFailsByItselfIsNotCalledStopped(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, true)
	if _, err := f.service.Act(t.Context(), id, 101, proxmox.Order{Action: "backup", Storage: "backups", Mode: "snapshot"}, "Ada"); err != nil {
		t.Fatal(err)
	}
	f.fake.Finish("interrupted by signal") // stopped in Proxmox itself
	f.service.CheckJobs(t.Context())
	if jobs, _ := f.service.Jobs(t.Context(), id); jobs[0].State != "failed" {
		t.Errorf("the job: %+v", jobs[0])
	}
}

func TestStopARestoreAndStartAtBoot(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, false)
	if _, err := f.service.SetCreateToken(t.Context(), id, proxmoxtest.CreateTokenID, proxmoxtest.CreateSecret, false); err != nil {
		t.Fatal(err)
	}
	const backup = "backups:backup/vzdump-qemu-100-2026_12_28-02_30_00.vma.zst"
	restore := func(newID int) proxmox.Job {
		t.Helper()
		job, err := f.service.Restore(t.Context(), id, 100, proxmox.RestoreOrder{Volume: backup, NewID: newID, Storage: "local"}, "Ada")
		if err != nil {
			t.Fatal(err)
		}
		return job
	}

	// Stopped halfway: the create token started it, so it stops it.
	job := restore(300)
	if _, err := f.service.StopJob(t.Context(), job.ID, "Ada"); err != nil {
		t.Fatal(err)
	}
	f.service.CheckJobs(t.Context())
	jobs, _ := f.service.Jobs(t.Context(), id)
	if jobs[0].State != "stopped" || !strings.HasPrefix(jobs[0].Detail, "Stopped by Ada. Proxmox removes the half-restored guest.") {
		t.Errorf("the stopped restore: %+v", jobs[0])
	}

	// The original does not start at boot: nothing to change, nothing said.
	restore(300)
	f.fake.Finish("OK")
	f.service.CheckJobs(t.Context())
	if jobs, _ = f.service.Jobs(t.Context(), id); jobs[0].State != "ok" || jobs[0].Detail != "" || len(f.fake.Settings()) != 0 {
		t.Errorf("a copy that does not start at boot: %+v, settings %+v", jobs[0], f.fake.Settings())
	}

	// The original starts at boot, and so would its copy.
	f.fake.Configs[100]["onboot"] = 1
	restore(301)
	f.fake.Finish("OK")
	f.service.CheckJobs(t.Context())
	jobs, _ = f.service.Jobs(t.Context(), id)
	if jobs[0].State != "ok" || !strings.HasPrefix(jobs[0].Detail, "\"Start at boot\" is turned off for the copy") {
		t.Errorf("a copy that would start at boot: %+v", jobs[0])
	}
	settings := f.fake.Settings()
	if len(settings) != 1 || settings[0].GuestID != 301 || settings[0].Parameters["onboot"] != "0" {
		t.Errorf("Proxmox was asked to set %+v", settings)
	}

	// A create token that may not change options: the person is told what to do.
	rights := proxmoxtest.Creator()
	delete(rights["/vms"], "VM.Config.Options")
	f.fake.CreateRights = rights
	restore(302)
	f.fake.Finish("OK")
	f.service.CheckJobs(t.Context())
	jobs, _ = f.service.Jobs(t.Context(), id)
	if jobs[0].State != "ok" || !strings.HasPrefix(jobs[0].Detail, "The copy still starts at boot like the original") || !strings.Contains(jobs[0].Detail, "Turn off \"Start at boot\"") {
		t.Errorf("a copy whose setting could not be changed: %+v", jobs[0])
	}
}

func TestConfirmANewCertificate(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, true)
	real := f.fake.Fingerprint()
	seen, err := f.service.SeenCertificate(t.Context(), id)
	if err != nil || seen.Changed || seen.Trusted || seen.Fingerprint != real {
		t.Fatalf("a certificate that did not change: %+v, %v", seen, err)
	}
	if _, err := f.service.ConfirmCertificate(t.Context(), id, real); !errors.Is(err, proxmox.ErrCertSame) {
		t.Errorf("confirm what is already confirmed: got %v, want ErrCertSame", err)
	}

	// As if the server had shown another certificate when it was added.
	old := "00" + real[2:]
	if old == real {
		old = "FF" + real[2:]
	}
	if _, err := f.db.Exec("UPDATE proxmox_connections SET fingerprint = ?", old); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Inventory(t.Context(), id); !errors.Is(err, proxmox.ErrCertChanged) {
		t.Fatalf("reading with the old certificate: got %v, want ErrCertChanged", err)
	}
	connections, err := f.service.List(t.Context())
	if err != nil || len(connections) != 1 || !connections[0].CertChanged {
		t.Errorf("the list does not say that the certificate changed: %+v, %v", connections, err)
	}
	before := f.fake.Requests.Load()
	seen, err = f.service.SeenCertificate(t.Context(), id)
	if err != nil || !seen.Changed || seen.Fingerprint != real || seen.Was != old {
		t.Errorf("a certificate that changed: %+v, %v", seen, err)
	}
	for name, confirmed := range map[string]string{"the old one": old, "nothing": "", "no fingerprint": "yes"} {
		if _, err := f.service.ConfirmCertificate(t.Context(), id, confirmed); err == nil {
			t.Errorf("confirming %s was accepted", name)
		}
	}
	if f.fake.Requests.Load() != before {
		t.Error("the token was sent before the certificate was confirmed")
	}

	c, err := f.service.ConfirmCertificate(t.Context(), id, strings.ToLower(real))
	if err != nil || c.Fingerprint != real {
		t.Fatalf("confirm: %+v, %v", c, err)
	}
	// The connection works again, with the tokens it had.
	if _, err := f.service.Inventory(t.Context(), id); err != nil {
		t.Errorf("reading after confirming: %v", err)
	}
	if _, err := f.service.Act(t.Context(), id, 101, proxmox.Order{Action: "start"}, "Ada"); err != nil {
		t.Errorf("an action after confirming: %v", err)
	}
	if connections, _ = f.service.List(t.Context()); connections[0].CertChanged {
		t.Error("the list still says that the certificate changed")
	}
	if _, err := f.service.SeenCertificate(t.Context(), id+1); !errors.Is(err, proxmox.ErrNotFound) {
		t.Errorf("a connection that does not exist: %v", err)
	}
}

func TestANodeThatCannotCheckForUpdates(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, false)
	f.fake.Version = "9.3.1"
	read := func() proxmox.NodeUpdates {
		t.Helper()
		got, err := f.service.NodeUpdates(t.Context(), id)
		if err != nil || len(got) != 1 {
			t.Fatalf("got %+v, %v", got, err)
		}
		return got[0]
	}
	if got := read(); got.State != proxmox.UpdatesRead || got.Problem != "" {
		t.Errorf("a node with the No-Subscription repository: %+v", got)
	}

	// As Proxmox installs: the enterprise repository, and no subscription.
	f.fake.Repositories = map[string]map[string]bool{"pve1": {"enterprise": true}}
	got := read()
	if got.State != proxmox.UpdatesStale || !strings.HasPrefix(got.Problem, "The enterprise repository is turned on and the node has no active subscription") {
		t.Errorf("enterprise without a subscription: %+v", got)
	}
	if line := proxmox.StaleUpdatesLine(got); !strings.HasPrefix(line, "Node pve1 can't check for updates properly. The enterprise repository") || strings.Contains(line, "pending") {
		t.Errorf("the line: %s", line)
	}
	f.fake.Updates = map[string][]map[string]any{"pve1": {proxmoxtest.Update("pve-manager", "9.3.0", "9.3.1")}}
	if line := proxmox.StaleUpdatesLine(read()); !strings.HasSuffix(line, "It knows of 1 pending update so far.") {
		t.Errorf("the line with an update: %s", line)
	}
	f.fake.Updates = nil
	f.fake.Subscriptions = map[string]string{"pve1": "active"}
	if got := read(); got.State != proxmox.UpdatesRead {
		t.Errorf("enterprise with a subscription: %+v", got)
	}

	// Both turned on without a subscription still fails the whole check.
	f.fake.Subscriptions = nil
	f.fake.Repositories = map[string]map[string]bool{"pve1": {"enterprise": true, "no-subscription": true}}
	if got := read(); got.State != proxmox.UpdatesStale {
		t.Errorf("both repositories without a subscription: %+v", got)
	}
	f.fake.Repositories = map[string]map[string]bool{"pve1": {"enterprise": false}}
	if got := read(); got.State != proxmox.UpdatesStale || !strings.HasPrefix(got.Problem, "No Proxmox repository is turned on") {
		t.Errorf("no repository: %+v", got)
	}

	// The repositories are fine, and the last check failed all the same.
	f.fake.Repositories = nil
	now := time.Now().Unix()
	f.fake.NodeTasks = map[string][]map[string]any{"pve1": {
		{"upid": "UPID:pve1:9", "node": "pve1", "type": "aptupdate", "starttime": now - 60, "endtime": now - 50, "status": "command 'apt-get update' failed: exit code 100"},
		{"upid": "UPID:pve1:8", "node": "pve1", "type": "aptupdate", "starttime": now - 90000, "endtime": now - 89990, "status": "OK"},
	}}
	if got := read(); got.State != proxmox.UpdatesStale || !strings.HasPrefix(got.Problem, "Its last check for updates failed.") {
		t.Errorf("a failed check: %+v", got)
	}
	f.fake.NodeTasks["pve1"][0]["status"] = "OK"
	if got := read(); got.State != proxmox.UpdatesRead {
		t.Errorf("a check that worked: %+v", got)
	}
	// What can't be read counts as nothing found.
	f.fake.NodeTasksBroken = map[string]bool{"pve1": true}
	if got := read(); got.State != proxmox.UpdatesRead {
		t.Errorf("a history that can't be read: %+v", got)
	}
}

func TestBackupTasksFromTheHistoryOfEachNode(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, false)
	now := time.Now().Unix()
	// The short list has lost last night's backup to newer tasks.
	f.fake.SetClusterTasks([]map[string]any{
		{"upid": "UPID:pve1:7", "node": "pve1", "type": "qmstart", "id": "100", "starttime": now - 30, "endtime": now - 20, "status": "OK"},
		{"upid": "UPID:pve1:6", "node": "pve1", "type": "vzdump", "id": "101", "starttime": now - 100, "endtime": now - 90, "status": "OK"},
	})
	f.fake.NodeTasks = map[string][]map[string]any{"pve1": {
		{"upid": "UPID:pve1:6", "node": "pve1", "type": "vzdump", "id": "101", "starttime": now - 100, "endtime": now - 90, "status": "OK"},
		{"upid": "UPID:pve1:5", "node": "pve1", "type": "aptupdate", "starttime": now - 4000, "endtime": now - 3990, "status": "OK"},
		{"upid": "UPID:pve1:4", "node": "pve1", "type": "vzdump", "id": "100", "starttime": now - 40000, "endtime": now - 39000, "status": "OK"},
		{"upid": "UPID:pve1:3", "node": "pve1", "type": "vzdump", "id": "100", "starttime": now - 9*86400, "endtime": now - 9*86400 + 60, "status": "OK"},
	}}
	tasks, err := f.service.BackupTasks(t.Context(), id)
	want := []proxmox.BackupTask{
		{UPID: "UPID:pve1:4", Node: "pve1", GuestID: 100, EndedAt: now - 39000, Status: "OK"},
		{UPID: "UPID:pve1:6", Node: "pve1", GuestID: 101, EndedAt: now - 90, Status: "OK"},
	}
	if err != nil || !reflect.DeepEqual(tasks, want) {
		t.Errorf("got %+v, %v", tasks, err)
	}
	// A node that does not answer: the short list is what is left.
	f.fake.NodeTasksBroken = map[string]bool{"pve1": true}
	if tasks, err = f.service.BackupTasks(t.Context(), id); err != nil || !reflect.DeepEqual(tasks, want[1:]) {
		t.Errorf("with a node that gives no history: got %+v, %v", tasks, err)
	}
}

func TestATemplateSaysWhatItsNetworkCardKeeps(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, false)
	if _, err := f.service.SetCreateToken(t.Context(), id, proxmoxtest.CreateTokenID, proxmoxtest.CreateSecret, false); err != nil {
		t.Fatal(err)
	}
	f.fake.Configs[9000]["net0"] = "virtio=BC:24:11:00:90:00,bridge=vmbr0,firewall=1,tag=20"
	f.fake.Configs[9000]["agent"] = "enabled=1,fstrim_cloned_disks=1"
	options, err := f.service.CreateOptions(t.Context(), id)
	if err != nil || len(options.Nodes) == 0 || len(options.Nodes[0].VMTemplates) == 0 {
		t.Fatalf("got %+v, %v", options, err)
	}
	if template := options.Nodes[0].VMTemplates[0]; !template.Firewall || template.VLAN != 20 || !template.GuestAgent {
		t.Errorf("the template: %+v", template)
	}
	for setting, want := range map[string]bool{"": false, "0": false, "1": true, "enabled=0": false, "enabled=1,type=virtio": true, "1,fstrim_cloned_disks=1": true} {
		if proxmox.AgentOn(setting) != want {
			t.Errorf("agent %q: got %v, want %v", setting, !want, want)
		}
	}
}
