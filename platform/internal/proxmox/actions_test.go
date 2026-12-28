package proxmox_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
)

// connect adds the fake server, and its action token if actions is true.
func (f fixture) connect(t *testing.T, actions bool) int64 {
	t.Helper()
	connection, err := f.service.Add(t.Context(), f.request())
	if err != nil {
		t.Fatal(err)
	}
	if actions {
		if _, err := f.service.SetActionToken(t.Context(), connection.ID, proxmoxtest.ActionTokenID, proxmoxtest.ActionSecret, false); err != nil {
			t.Fatal(err)
		}
	}
	return connection.ID
}

// auditLog returns the audit log as lines of "user | action | target | result",
// with the address of the fake server replaced by "pve".
func (f fixture) auditLog(t *testing.T) []string {
	t.Helper()
	rows, err := f.db.Query("SELECT user || ' | ' || action || ' | ' || target || ' | ' || result FROM audit_log ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var log []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		log = append(log, strings.ReplaceAll(line, "https://"+f.fake.Address(), "pve"))
	}
	return log
}

func TestActionToken(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, false)
	set := func(tokenID, secret string, allowMore bool) error {
		_, err := f.service.SetActionToken(t.Context(), id, tokenID, secret, allowMore)
		return err
	}

	if _, err := f.service.Act(t.Context(), id, 101, proxmox.Order{Action: "start"}, "Ada"); !errors.Is(err, proxmox.ErrActionsOff) {
		t.Errorf("without an action token: got %v, want ErrActionsOff", err)
	}
	if err := set("no", proxmoxtest.ActionSecret, false); !errors.Is(err, proxmox.ErrTokenID) {
		t.Errorf("bad token ID: got %v", err)
	}
	if err := set(proxmoxtest.ActionTokenID, "wrong", false); !errors.Is(err, proxmox.ErrRefused) {
		t.Errorf("wrong secret: got %v", err)
	}
	// The read-only token cannot start anything, so it is no action token.
	if err := set(proxmoxtest.TokenID, proxmoxtest.Secret, true); !errors.Is(err, proxmox.ErrNoPower) {
		t.Errorf("read-only token: got %v, want ErrNoPower", err)
	}
	f.fake.ActionRights = map[string]map[string]int{"/": {"VM.PowerMgmt": 1, "VM.Allocate": 1, "Sys.Modify": 1, "VM.Audit": 1}}
	var more proxmox.MoreThanNeeded
	if err := set(proxmoxtest.ActionTokenID, proxmoxtest.ActionSecret, false); !errors.As(err, &more) ||
		!reflect.DeepEqual(more.Rights, []string{"Sys.Modify", "VM.Allocate"}) {
		t.Errorf("token with more rights: got %v, want a warning about Sys.Modify and VM.Allocate", err)
	}
	if err := set(proxmoxtest.ActionTokenID, proxmoxtest.ActionSecret, true); err != nil {
		t.Errorf("token with more rights, confirmed: %v", err)
	}

	connections, err := f.service.List(t.Context())
	if err != nil || len(connections) != 1 || connections[0].ActionTokenID != proxmoxtest.ActionTokenID {
		t.Errorf("got %+v, %v, want the action token in the list", connections, err)
	}
	// Neither secret is in the database as text.
	var found bool
	if err := f.db.QueryRow("SELECT instr(secret, ?) + instr(action_secret, ?) > 0 FROM proxmox_connections",
		proxmoxtest.Secret, proxmoxtest.ActionSecret).Scan(&found); err != nil || found {
		t.Errorf("a secret is readable in the database (%v)", err)
	}

	if _, err := f.service.RemoveActionToken(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Act(t.Context(), id, 101, proxmox.Order{Action: "start"}, "Ada"); !errors.Is(err, proxmox.ErrActionsOff) {
		t.Errorf("after removing the action token: got %v, want ErrActionsOff", err)
	}
	if len(f.fake.Tasks()) != 0 {
		t.Error("Proxmox was asked to do something")
	}
}

func TestActions(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, true)

	for _, tt := range []struct {
		name   string
		guest  int
		action string
		want   error
	}{
		{"unknown action", 101, "destroy", proxmox.ErrAction},
		{"action with a path in it", 101, "start/../../../x", proxmox.ErrAction},
		{"guest that does not exist", 999, "start", proxmox.ErrNoGuest},
		{"template", 9000, "start", proxmox.ErrTemplate},
		{"guest on a node that is off", 202, "start", proxmox.ErrNodeOff},
		{"start a running guest", 100, "start", proxmox.ErrRunning},
		{"stop a stopped guest", 101, "stop", proxmox.ErrNotRunning},
		{"connection that does not exist", 101, "start", proxmox.ErrNotFound},
	} {
		connection := id
		if tt.want == proxmox.ErrNotFound {
			connection = 99
		}
		if _, err := f.service.Act(t.Context(), connection, tt.guest, proxmox.Order{Action: tt.action}, "Ada"); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, err, tt.want)
		}
	}
	if len(f.fake.Tasks()) != 0 {
		t.Fatal("Proxmox was asked to do something that should have been refused")
	}

	// A container is shut down. Node and kind come from Proxmox.
	job, err := f.service.Act(t.Context(), id, 201, proxmox.Order{Action: "shutdown"}, "Ada")
	if err != nil {
		t.Fatal(err)
	}
	if job.State != "running" || job.GuestName != "pihole" || job.GuestKind != "container" {
		t.Errorf("got %+v", job)
	}
	tasks := f.fake.Tasks()
	if len(tasks) != 1 || tasks[0].Node != "pve1" || tasks[0].Kind != "lxc" || tasks[0].GuestID != 201 || tasks[0].Action != "shutdown" {
		t.Fatalf("Proxmox got %+v", tasks)
	}
	if _, err := f.service.Act(t.Context(), id, 201, proxmox.Order{Action: "stop"}, "Ada"); !errors.Is(err, proxmox.ErrBusy) {
		t.Errorf("second action for the same guest: got %v, want ErrBusy", err)
	}

	// Meanwhile a virtual machine is started, and that fails in Proxmox.
	if _, err := f.service.Act(t.Context(), id, 101, proxmox.Order{Action: "start"}, "Grace"); err != nil {
		t.Fatal(err)
	}
	f.service.CheckJobs(t.Context())
	if jobs, _ := f.service.Jobs(t.Context(), id); len(jobs) != 2 || jobs[0].State != "running" || jobs[1].State != "running" {
		t.Errorf("before Proxmox has finished: %+v", jobs)
	}
	f.fake.Finish("OK")
	f.fake.Finish("storage 'local-lvm' is not online\n")
	f.service.CheckJobs(t.Context())
	f.service.CheckJobs(t.Context()) // a second look changes nothing
	jobs, err := f.service.Jobs(t.Context(), id)
	if err != nil || len(jobs) != 2 {
		t.Fatalf("got %+v, %v", jobs, err)
	}
	if j := jobs[1]; j.State != "ok" || j.FinishedAt == 0 || j.User != "Ada" {
		t.Errorf("the shutdown: %+v", j)
	}
	if j := jobs[0]; j.State != "failed" || j.Detail != "storage 'local-lvm' is not online" || j.User != "Grace" {
		t.Errorf("the start: %+v", j)
	}

	// Proxmox declines at once.
	f.fake.DeclineActions = "VM is locked (backup)"
	_, err = f.service.Act(t.Context(), id, 101, proxmox.Order{Action: "start"}, "Ada")
	if want := "Proxmox did not accept the action: VM is locked (backup)"; err == nil || err.Error() != want || !proxmox.ForPerson(err) {
		t.Errorf("got %v, want %q", err, want)
	}

	log := f.auditLog(t)
	for _, line := range []string{
		"Ada | start guest | pve guest 999 | refused: " + proxmox.ErrNoGuest.Error(),
		"Ada | start guest | pve vm 9000 (debian-13-template) | refused: " + proxmox.ErrTemplate.Error(),
		"Ada | shut down guest | pve container 201 (pihole) | requested",
		"Ada | stop guest | pve container 201 (pihole) | refused: " + proxmox.ErrBusy.Error(),
		"Grace | start guest | pve vm 101 (windows-test) | requested",
		"Ada | shut down guest | pve container 201 (pihole) | ok",
		"Grace | start guest | pve vm 101 (windows-test) | failed: storage 'local-lvm' is not online",
		"Ada | start guest | pve vm 101 (windows-test) | failed: Proxmox did not accept the action: VM is locked (backup)",
	} {
		if n := strings.Count("\n"+strings.Join(log, "\n")+"\n", "\n"+line+"\n"); n != 1 {
			t.Errorf("the audit log has this line %d times, want once: %s", n, line)
		}
	}
	if strings.Contains(strings.Join(log, " "), proxmoxtest.ActionSecret) {
		t.Error("the audit log has the secret")
	}
}

// The read-only token is never used to change anything, even if Proxmox
// would let it.
func TestActionsUseOnlyTheActionToken(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, true)
	before := f.fake.Requests.Load()
	if _, err := f.service.Act(t.Context(), id, 101, proxmox.Order{Action: "start"}, "Ada"); err != nil {
		t.Fatal(err)
	}
	// One request with the read-only token: the look-up of the guest.
	if got := f.fake.Requests.Load() - before; got != 1 {
		t.Errorf("the read-only token was used %d times, want 1", got)
	}
}

// What the milestone is measured by: a restart of IBRAMENU in the middle of a
// job loses nothing.
func TestRestartInTheMiddleOfAJob(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, true)
	if _, err := f.service.Act(t.Context(), id, 101, proxmox.Order{Action: "start"}, "Ada"); err != nil {
		t.Fatal(err)
	}
	// A second job was saved, but IBRAMENU stopped before Proxmox answered.
	if _, err := f.db.Exec(`INSERT INTO jobs (connection_id, address, user, action, guest_id, guest_name, guest_kind, node, state, started_at)
		VALUES (?, 'https://pve', 'Ada', 'stop', 100, 'docker', 'vm', 'pve1', 'starting', 1)`, id); err != nil {
		t.Fatal(err)
	}

	// IBRAMENU starts again: a new service on the same database and key file.
	box, err := secrets.Load(filepath.Join(f.dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	restarted := proxmox.NewService(f.db, box)
	if err := restarted.Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	restarted.CheckJobs(t.Context())
	jobs, _ := restarted.Jobs(t.Context(), id)
	if len(jobs) != 2 || jobs[1].State != "running" || jobs[0].State != "unknown" || !strings.Contains(jobs[0].Detail, "Check in Proxmox") {
		t.Fatalf("after the restart: %+v", jobs)
	}
	// The guest of the job that was cut off is free for a new action.
	if _, err := restarted.Act(t.Context(), id, 100, proxmox.Order{Action: "reboot"}, "Ada"); err != nil {
		t.Errorf("new action after a job that was cut off: %v", err)
	}

	f.fake.Finish("OK")
	restarted.CheckJobs(t.Context())
	jobs, _ = restarted.Jobs(t.Context(), id)
	if jobs[2].State != "ok" || jobs[2].GuestID != 101 {
		t.Errorf("the job from before the restart: %+v", jobs[2])
	}
	if log := strings.Join(f.auditLog(t), "\n"); !strings.Contains(log, "Ada | start guest | pve vm 101 (windows-test) | ok") ||
		!strings.Contains(log, "Ada | stop guest | https://pve vm 100 (docker) | unknown: IBRAMENU stopped before Proxmox answered.") {
		t.Errorf("audit log:\n%s", log)
	}

	// A job outlives its connection in the history, and ends as unknown.
	if _, err := restarted.Remove(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	restarted.CheckJobs(t.Context())
	jobs, _ = restarted.Jobs(t.Context(), id)
	if jobs[0].State != "unknown" || !strings.Contains(jobs[0].Detail, "connection was removed") {
		t.Errorf("after removing the connection: %+v", jobs[0])
	}
}

func TestSnapshots(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, true)
	act := func(guest int, order proxmox.Order) error {
		_, err := f.service.Act(t.Context(), id, guest, order, "Ada")
		return err
	}
	names := func(guest int) string {
		snapshots, err := f.service.Snapshots(t.Context(), id, guest)
		if err != nil {
			t.Fatal(err)
		}
		var list []string
		for _, s := range snapshots {
			list = append(list, s.Name)
		}
		return strings.Join(list, " ")
	}

	// Oldest first, and without the entry "current" that Proxmox adds.
	if got := names(100); got != "clean-install before-upgrade" {
		t.Errorf("snapshots of 100: %q", got)
	}
	if got := names(201); got != "" {
		t.Errorf("snapshots of 201: %q", got)
	}
	if _, err := f.service.Snapshots(t.Context(), id, 999); !errors.Is(err, proxmox.ErrNoGuest) {
		t.Errorf("snapshots of a guest that does not exist: %v", err)
	}

	for _, tt := range []struct {
		name  string
		guest int
		order proxmox.Order
		want  error
	}{
		{"no name", 100, proxmox.Order{Action: "snapshot"}, proxmox.ErrSnapshotName},
		{"name with a path", 100, proxmox.Order{Action: "snapshot", Snapshot: "a/../../x"}, proxmox.ErrSnapshotName},
		{"name with a space", 100, proxmox.Order{Action: "snapshot", Snapshot: "my snapshot"}, proxmox.ErrSnapshotName},
		{"the name Proxmox keeps for itself", 100, proxmox.Order{Action: "snapshot", Snapshot: "current"}, proxmox.ErrSnapshotName},
		{"description on two lines", 100, proxmox.Order{Action: "snapshot", Snapshot: "ok", Description: "a\nb"}, proxmox.ErrDescription},
		{"name that is taken", 100, proxmox.Order{Action: "snapshot", Snapshot: "clean-install"}, proxmox.ErrSnapshotExists},
		{"template", 9000, proxmox.Order{Action: "snapshot", Snapshot: "one"}, proxmox.ErrTemplate},
		{"roll back to a snapshot that does not exist", 100, proxmox.Order{Action: "rollback", Snapshot: "gone", Confirm: "docker"}, proxmox.ErrNoSnapshot},
		{"roll back without the name of the guest", 100, proxmox.Order{Action: "rollback", Snapshot: "clean-install"}, proxmox.ErrConfirm},
		{"roll back with the name of another guest", 100, proxmox.Order{Action: "rollback", Snapshot: "clean-install", Confirm: "pihole"}, proxmox.ErrConfirm},
		{"delete without the name of the guest", 100, proxmox.Order{Action: "delete-snapshot", Snapshot: "clean-install", Confirm: "Docker"}, proxmox.ErrConfirm},
	} {
		if err := act(tt.guest, tt.order); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, err, tt.want)
		}
	}
	if len(f.fake.Tasks()) != 0 {
		t.Fatal("Proxmox was asked to do something that should have been refused")
	}

	// A snapshot of a running container, with a description.
	if err := act(201, proxmox.Order{Action: "snapshot", Snapshot: "before-update", Description: " Before the update "}); err != nil {
		t.Fatal(err)
	}
	if task := f.fake.Tasks()[0]; task.Action != "snapshot" || task.Kind != "lxc" || task.GuestID != 201 ||
		task.Snapshot != "before-update" || task.Description != "Before the update" {
		t.Errorf("Proxmox got %+v", task)
	}
	f.fake.Finish("OK")
	f.service.CheckJobs(t.Context())
	if got := names(201); got != "before-update" {
		t.Errorf("after taking a snapshot: %q", got)
	}
	if jobs, _ := f.service.Jobs(t.Context(), id); jobs[0].State != "ok" || jobs[0].Subject != "before-update" || jobs[0].Action != "snapshot" {
		t.Errorf("the job: %+v", jobs[0])
	}

	// Rolling back and deleting need the name of the guest.
	if err := act(100, proxmox.Order{Action: "rollback", Snapshot: "clean-install", Confirm: "docker"}); err != nil {
		t.Fatal(err)
	}
	f.fake.Finish("OK")
	f.service.CheckJobs(t.Context())
	if err := act(100, proxmox.Order{Action: "delete-snapshot", Snapshot: "before-upgrade", Confirm: "docker"}); err != nil {
		t.Fatal(err)
	}
	f.fake.Finish("OK")
	f.service.CheckJobs(t.Context())
	if got := names(100); got != "clean-install" {
		t.Errorf("after deleting a snapshot: %q", got)
	}
	tasks := f.fake.Tasks()
	if len(tasks) != 3 || tasks[1].Action != "rollback" || tasks[1].Snapshot != "clean-install" || tasks[1].Kind != "qemu" ||
		tasks[2].Action != "delete-snapshot" || tasks[2].Snapshot != "before-upgrade" {
		t.Errorf("Proxmox got %+v", tasks)
	}

	// A token that may only start and stop is told which right is missing.
	f.fake.ActionRights = proxmoxtest.PowerOnly()
	err := act(100, proxmox.Order{Action: "rollback", Snapshot: "clean-install", Confirm: "docker"})
	var missing proxmox.MissingRight
	if !errors.As(err, &missing) || missing.Right != "VM.Snapshot.Rollback" || !proxmox.ForPerson(err) {
		t.Errorf("without the right: got %v", err)
	}

	log := "\n" + strings.Join(f.auditLog(t), "\n") + "\n"
	for _, line := range []string{
		"Ada | take snapshot | pve vm 100 (docker) snapshot clean-install | refused: " + proxmox.ErrSnapshotExists.Error(),
		"Ada | roll back to snapshot | pve vm 100 (docker) snapshot clean-install | refused: " + proxmox.ErrConfirm.Error(),
		"Ada | take snapshot | pve container 201 (pihole) snapshot before-update | requested",
		"Ada | take snapshot | pve container 201 (pihole) snapshot before-update | ok",
		"Ada | roll back to snapshot | pve vm 100 (docker) snapshot clean-install | ok",
		"Ada | delete snapshot | pve vm 100 (docker) snapshot before-upgrade | ok",
		"Ada | roll back to snapshot | pve vm 100 (docker) snapshot clean-install | failed: " + missing.Error(),
	} {
		if n := strings.Count(log, "\n"+line+"\n"); n != 1 {
			t.Errorf("the audit log has this line %d times, want once: %s", n, line)
		}
	}
}

func TestBackups(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, true)
	act := func(guest int, order proxmox.Order) error {
		_, err := f.service.Act(t.Context(), id, guest, order, "Ada")
		return err
	}

	// Newest first, and only the backups of this guest.
	backups, err := f.service.Backups(t.Context(), id, 100)
	if err != nil || len(backups) != 2 || backups[0].Time != 1798425000 || backups[0].Storage != "backups" ||
		backups[0].Size != 21<<30 || backups[0].Notes != "docker" || backups[1].Time != 1798338600 {
		t.Errorf("backups of 100: %+v, %v", backups, err)
	}
	if backups, err := f.service.Backups(t.Context(), id, 101); err != nil || len(backups) != 0 {
		t.Errorf("backups of 101: %+v, %v", backups, err)
	}
	if _, err := f.service.Backups(t.Context(), id, 202); !errors.Is(err, proxmox.ErrNodeOff) {
		t.Errorf("backups of a guest on a node that is off: %v", err)
	}

	for _, tt := range []struct {
		name  string
		guest int
		order proxmox.Order
		want  error
	}{
		{"no storage", 101, proxmox.Order{Action: "backup", Mode: "snapshot"}, proxmox.ErrNoStorage},
		{"storage with a path in its name", 101, proxmox.Order{Action: "backup", Storage: "a/../b", Mode: "snapshot"}, proxmox.ErrNoStorage},
		{"storage that does not exist", 101, proxmox.Order{Action: "backup", Storage: "nowhere", Mode: "snapshot"}, proxmox.ErrNoStorage},
		{"storage that does not allow backups", 101, proxmox.Order{Action: "backup", Storage: "local", Mode: "snapshot"}, proxmox.ErrNoStorage},
		{"no mode", 101, proxmox.Order{Action: "backup", Storage: "backups"}, proxmox.ErrBackupMode},
		{"a mode IBRAMENU does not offer", 101, proxmox.Order{Action: "backup", Storage: "backups", Mode: "suspend"}, proxmox.ErrBackupMode},
		{"template", 9000, proxmox.Order{Action: "backup", Storage: "backups", Mode: "snapshot"}, proxmox.ErrTemplate},
		{"guest on a node that is off", 202, proxmox.Order{Action: "backup", Storage: "backups", Mode: "snapshot"}, proxmox.ErrNodeOff},
	} {
		if err := act(tt.guest, tt.order); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, err, tt.want)
		}
	}
	if len(f.fake.Tasks()) != 0 {
		t.Fatal("Proxmox was asked to do something that should have been refused")
	}

	// A stopped virtual machine is backed up. Nothing older may be removed.
	if err := act(101, proxmox.Order{Action: "backup", Storage: "backups", Mode: "snapshot"}); err != nil {
		t.Fatal(err)
	}
	task := f.fake.Tasks()[0]
	want := map[string]string{"vmid": "101", "storage": "backups", "mode": "snapshot", "compress": "zstd", "remove": "0"}
	if task.Node != "pve1" || task.Action != "backup" || !reflect.DeepEqual(task.Parameters, want) {
		t.Errorf("Proxmox got %+v, want the parameters %v", task, want)
	}
	if err := act(101, proxmox.Order{Action: "start"}); !errors.Is(err, proxmox.ErrBusy) {
		t.Errorf("start during a backup: got %v, want ErrBusy", err)
	}
	f.fake.Finish("OK")
	f.service.CheckJobs(t.Context())
	if backups, err := f.service.Backups(t.Context(), id, 101); err != nil || len(backups) != 1 {
		t.Errorf("backups of 101 after the job: %+v, %v", backups, err)
	}
	if jobs, _ := f.service.Jobs(t.Context(), id); jobs[0].State != "ok" || jobs[0].Action != "backup" || jobs[0].Subject != "backups" {
		t.Errorf("the job: %+v", jobs[0])
	}

	// A backup that Proxmox could not finish, and a token without the rights.
	if err := act(201, proxmox.Order{Action: "backup", Storage: "backups", Mode: "stop"}); err != nil {
		t.Fatal(err)
	}
	f.fake.Finish("job errors")
	f.service.CheckJobs(t.Context())
	f.fake.ActionRights = proxmoxtest.PowerOnly()
	err = act(201, proxmox.Order{Action: "backup", Storage: "backups", Mode: "snapshot"})
	var missing proxmox.MissingRight
	if !errors.As(err, &missing) || !strings.Contains(err.Error(), "VM.Backup") || !strings.Contains(err.Error(), "Datastore.AllocateSpace") {
		t.Errorf("without the rights: got %v", err)
	}

	log := "\n" + strings.Join(f.auditLog(t), "\n") + "\n"
	for _, line := range []string{
		"Ada | back up guest | pve vm 101 (windows-test) to storage local | refused: " + proxmox.ErrNoStorage.Error(),
		"Ada | back up guest | pve vm 101 (windows-test) to storage backups | requested",
		"Ada | back up guest | pve vm 101 (windows-test) to storage backups | ok",
		"Ada | back up guest | pve container 201 (pihole) to storage backups | failed: job errors",
		"Ada | back up guest | pve container 201 (pihole) to storage backups | failed: " + missing.Error(),
	} {
		if n := strings.Count(log, "\n"+line+"\n"); n != 1 {
			t.Errorf("the audit log has this line %d times, want once: %s", n, line)
		}
	}
}
