package proxmox_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
)

func TestGuestSize(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, false)
	// Reading the size needs only the read-only token.
	got, err := f.service.GuestSize(t.Context(), id, 100)
	want := proxmox.GuestSize{Kind: "vm", Running: true, Cores: 4, MemoryMB: 8192, Disk: "scsi0", DiskStorage: "local", DiskGB: 64,
		Sockets: 1, MaxCores: 8, MaxMemoryMB: 32768, Confirm: "docker"}
	if err != nil || got != want {
		t.Errorf("the virtual machine:\n got %+v, %v\nwant %+v", got, err, want)
	}
	got, err = f.service.GuestSize(t.Context(), id, 201)
	want = proxmox.GuestSize{Kind: "container", Running: true, Cores: 1, MemoryMB: 512, Disk: "rootfs", DiskStorage: "local", DiskGB: 8,
		Sockets: 1, MaxCores: 8, MaxMemoryMB: 32768, Confirm: "pihole"}
	if err != nil || got != want {
		t.Errorf("the container:\n got %+v, %v\nwant %+v", got, err, want)
	}
	// Two sockets with one core each are two cores.
	if got, err = f.service.GuestSize(t.Context(), id, 101); err != nil || got.Cores != 2 || got.Sockets != 2 || got.Disk != "sata0" || got.DiskGB != 80 || got.Running {
		t.Errorf("the machine with two sockets: %+v, %v", got, err)
	}
	for guest, want := range map[int]error{9000: proxmox.ErrResizeTemplate, 202: proxmox.ErrNodeOff, 999: proxmox.ErrNoGuest} {
		if _, err := f.service.GuestSize(t.Context(), id, guest); !errors.Is(err, want) {
			t.Errorf("guest %d: got %v, want %v", guest, err, want)
		}
	}
}

func TestResize(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, true)
	resize := func(guest int, order proxmox.SizeOrder) (proxmox.Job, error) {
		return f.service.Resize(t.Context(), id, guest, order, "Ada")
	}
	if _, err := resize(100, proxmox.SizeOrder{Cores: 2}); !errors.Is(err, proxmox.ErrCreateOff) {
		t.Fatalf("without a create token: got %v, want ErrCreateOff", err)
	}
	if _, err := f.service.SetCreateToken(t.Context(), id, proxmoxtest.CreateTokenID, proxmoxtest.CreateSecret, false); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name  string
		guest int
		order proxmox.SizeOrder
		want  string
	}{
		{"nothing asked for", 100, proxmox.SizeOrder{}, string(proxmox.ErrResizeNothing)},
		{"the size it has", 100, proxmox.SizeOrder{Cores: 4, MemoryMB: 8192, DiskGB: 64}, string(proxmox.ErrResizeNothing)},
		{"more cores than the node has", 100, proxmox.SizeOrder{Cores: 9}, "Choose 1 to 8 CPU cores: that is what node pve1 has."},
		{"no cores", 100, proxmox.SizeOrder{Cores: -1}, "Choose 1 to 8 CPU cores: that is what node pve1 has."},
		{"more memory than the node has", 100, proxmox.SizeOrder{MemoryMB: 32769}, "Choose 64 to 32768 MB of memory: node pve1 has no more."},
		{"hardly any memory", 201, proxmox.SizeOrder{MemoryMB: 16}, "Choose 64 to 32768 MB of memory: node pve1 has no more."},
		{"a smaller disk", 100, proxmox.SizeOrder{DiskGB: 32, Confirm: "docker"}, string(proxmox.ErrResizeShrink)},
		{"a huge disk", 100, proxmox.SizeOrder{DiskGB: 20000, Confirm: "docker"}, "A disk can be up to 16384 GB here. Grow it further in Proxmox."},
		{"a larger disk without the name", 100, proxmox.SizeOrder{DiskGB: 100}, proxmox.ErrConfirm.Error()},
		{"a larger disk with another name", 100, proxmox.SizeOrder{DiskGB: 100, Confirm: "pihole"}, proxmox.ErrConfirm.Error()},
		{"the processor of a machine with two sockets", 101, proxmox.SizeOrder{Cores: 4}, string(proxmox.ErrResizeSockets)},
		{"a template", 9000, proxmox.SizeOrder{Cores: 4}, string(proxmox.ErrResizeTemplate)},
		{"a guest on a node that is off", 202, proxmox.SizeOrder{Cores: 2}, proxmox.ErrNodeOff.Error()},
		{"a guest that does not exist", 999, proxmox.SizeOrder{Cores: 2}, proxmox.ErrNoGuest.Error()},
	} {
		if _, err := resize(tt.guest, tt.order); err == nil || err.Error() != tt.want {
			t.Errorf("%s: got %v, want %q", tt.name, err, tt.want)
		}
	}
	if len(f.fake.Tasks())+len(f.fake.Settings()) != 0 {
		t.Fatal("Proxmox was asked to do something that should have been refused")
	}
	// Resizing is not something Act does.
	if _, err := f.service.Act(t.Context(), id, 100, proxmox.Order{Action: "resize"}, "Ada"); !errors.Is(err, proxmox.ErrAction) {
		t.Errorf("resize through Act: got %v, want ErrAction", err)
	}

	// Processor and memory of a running machine: Proxmox takes the change at
	// once and holds it back until the machine is restarted. Only what
	// differs is sent.
	job, err := resize(100, proxmox.SizeOrder{Cores: 6, MemoryMB: 8192})
	if err != nil {
		t.Fatal(err)
	}
	if job.State != "ok" || job.Action != "resize" || job.Subject != "to 6 CPU cores" || job.FinishedAt == 0 {
		t.Errorf("the job: %+v", job)
	}
	if sent := f.fake.Settings(); len(sent) != 1 || sent[0].Parameters["cores"] != "6" || sent[0].Parameters["memory"] != "" || sent[0].Kind != "qemu" {
		t.Errorf("what Proxmox was asked: %+v", sent)
	}
	size, err := f.service.GuestSize(t.Context(), id, 100)
	if err != nil || size.Cores != 4 || size.PendingCores != 6 || size.PendingMemoryMB != 0 {
		t.Errorf("after the change, before a restart: %+v, %v", size, err)
	}
	// Restarting it through Proxmox applies the change.
	if _, err := f.service.Act(t.Context(), id, 100, proxmox.Order{Action: "reboot"}, "Ada"); err != nil {
		t.Fatal(err)
	}
	f.fake.Finish("OK")
	f.service.CheckJobs(t.Context())
	if size, err = f.service.GuestSize(t.Context(), id, 100); err != nil || size.Cores != 6 || size.PendingCores != 0 {
		t.Errorf("after the restart: %+v, %v", size, err)
	}

	// A container takes processor and memory at once.
	if job, err = resize(201, proxmox.SizeOrder{Cores: 2, MemoryMB: 1024}); err != nil || job.State != "ok" || job.Subject != "to 2 CPU cores, 1024 MB memory" {
		t.Fatalf("the container: %+v, %v", job, err)
	}
	if size, err = f.service.GuestSize(t.Context(), id, 201); err != nil || size.Cores != 2 || size.MemoryMB != 1024 || size.PendingCores != 0 || size.PendingMemoryMB != 0 {
		t.Errorf("the container afterwards: %+v, %v", size, err)
	}

	// A disk grows as a task, with the guest's name typed, and the job is followed.
	job, err = resize(100, proxmox.SizeOrder{MemoryMB: 4096, DiskGB: 100, Confirm: "docker"})
	if err != nil {
		t.Fatal(err)
	}
	if job.State != "running" || job.Subject != "to 4096 MB memory, disk scsi0 from 64 to 100 GB" {
		t.Errorf("the job: %+v", job)
	}
	tasks := f.fake.Tasks()
	if last := tasks[len(tasks)-1]; last.Action != "resize" || last.Parameters["disk"] != "scsi0" || last.Parameters["size"] != "100G" || last.GuestID != 100 {
		t.Errorf("what Proxmox was asked: %+v", last)
	}
	// Meanwhile the guest is busy.
	if _, err := resize(100, proxmox.SizeOrder{Cores: 2}); !errors.Is(err, proxmox.ErrBusy) {
		t.Errorf("a second change: got %v, want ErrBusy", err)
	}
	f.fake.Finish("OK")
	f.service.CheckJobs(t.Context())
	if got, err := f.service.JobByID(t.Context(), job.ID); err != nil || got.State != "ok" {
		t.Fatalf("after the disk grew: %+v, %v", got, err)
	}
	if size, err = f.service.GuestSize(t.Context(), id, 100); err != nil || size.DiskGB != 100 || size.PendingMemoryMB != 4096 {
		t.Errorf("the machine afterwards: %+v, %v", size, err)
	}
	// The disk of a container too.
	if job, err = resize(201, proxmox.SizeOrder{DiskGB: 16, Confirm: "pihole"}); err != nil || job.Subject != "to disk rootfs from 8 to 16 GB" {
		t.Fatalf("the container's disk: %+v, %v", job, err)
	}
	f.fake.Finish("OK")
	f.service.CheckJobs(t.Context())

	// Without the privilege for disks, the processor is changed and the job says what wasn't.
	rights := proxmoxtest.Creator()
	delete(rights["/vms"], "VM.Config.Disk")
	f.fake.CreateRights = rights
	_, err = resize(201, proxmox.SizeOrder{Cores: 1, DiskGB: 32, Confirm: "pihole"})
	if err == nil || !strings.HasPrefix(err.Error(), "The processor and memory were changed, but the disk wasn't. ") || !strings.Contains(err.Error(), "VM.Config.Disk") {
		t.Errorf("without VM.Config.Disk: %v", err)
	}
	delete(rights["/vms"], "VM.Config.CPU")
	if _, err = resize(201, proxmox.SizeOrder{Cores: 2}); err == nil || !strings.Contains(err.Error(), "VM.Config.CPU") {
		t.Errorf("without VM.Config.CPU: %v", err)
	}

	log := strings.Join(f.auditLog(t), "\n")
	for _, want := range []string{
		"Ada | resize guest | pve vm 100 (docker) to 6 CPU cores | ok",
		"Ada | resize guest | pve container 201 (pihole) to 2 CPU cores, 1024 MB memory | ok",
		"Ada | resize guest | pve vm 100 (docker) to 4096 MB memory, disk scsi0 from 64 to 100 GB | requested",
		"Ada | resize guest | pve vm 100 (docker) to 4096 MB memory, disk scsi0 from 64 to 100 GB | ok",
		"Ada | resize guest | pve vm 100 (docker) | refused: To confirm, type the guest's name exactly as shown.",
		"Ada | resize guest | pve guest 999 | refused: ",
		"Ada | resize guest | pve container 201 (pihole) to 1 CPU core, disk rootfs from 16 to 32 GB | failed: The processor and memory were changed, but the disk wasn't.",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("the audit log lacks %q:\n%s", want, log)
		}
	}
}
