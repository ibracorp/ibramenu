package proxmox_test

import (
	"reflect"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
)

func TestNodeUpdates(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, false)
	f.fake.Updates = map[string][]map[string]any{"pve1": {
		proxmoxtest.Update("pve-manager", "9.3.0", "9.3.1"),
		proxmoxtest.Update("proxmox-kernel-6.17", "6.17.2-1", "6.17.4-1"),
	}}

	// The fake says it runs 8.4.1, which hides updates from a token that can
	// only read. That must never look like "no updates".
	got, err := f.service.NodeUpdates(t.Context(), id)
	want := []proxmox.NodeUpdates{{Node: "pve1", State: proxmox.UpdatesHidden,
		Problem: "Proxmox VE older than 9.2.31 doesn't show them to a read-only account. Update Proxmox on that node, and they'll show here."}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("on 8.4.1: got %+v, %v", got, err)
	}
	f.fake.Version = "9.2.30"
	if got, err = f.service.NodeUpdates(t.Context(), id); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("on 9.2.30: got %+v, %v", got, err)
	}

	// From 9.2.31 on, reading is enough. pve2 is offline, so it is not asked.
	f.fake.Version = "9.2.31"
	got, err = f.service.NodeUpdates(t.Context(), id)
	want = []proxmox.NodeUpdates{{Node: "pve1", State: proxmox.UpdatesRead, Count: 2}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("on 9.2.31: got %+v, %v", got, err)
	}
	f.fake.Updates = nil
	want[0].Count = 0
	if got, err = f.service.NodeUpdates(t.Context(), id); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("with nothing pending: got %+v, %v", got, err)
	}

	// A new Proxmox that still refuses: the token lacks the read-only role.
	f.fake.Rights = map[string]map[string]int{"/vms": {"VM.Audit": 1}}
	got, err = f.service.NodeUpdates(t.Context(), id)
	want = []proxmox.NodeUpdates{{Node: "pve1", State: proxmox.UpdatesHidden,
		Problem: "Proxmox won't let the read-only token read them. Give it the PVEAuditor role on the path /."}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("without Sys.Audit: got %+v, %v", got, err)
	}
	f.fake.Rights = proxmoxtest.ReadOnly()

	// A node that gives no answer is not a node without updates either.
	f.fake.UpdatesBroken = map[string]bool{"pve1": true}
	got, err = f.service.NodeUpdates(t.Context(), id)
	want = []proxmox.NodeUpdates{{Node: "pve1", State: proxmox.UpdatesFailed, Problem: "The node didn't answer the question."}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("with a broken node: got %+v, %v", got, err)
	}

	// Nothing but questions went to the server.
	if tasks := f.fake.Tasks(); len(tasks) != 0 {
		t.Errorf("reading updates started %d tasks", len(tasks))
	}
	if _, err := f.service.NodeUpdates(t.Context(), id+1); err == nil {
		t.Error("a connection that does not exist gave no error")
	}
}
