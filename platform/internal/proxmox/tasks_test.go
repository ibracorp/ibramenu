package proxmox_test

import (
	"reflect"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

func TestBackupTasks(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, false)
	tasks, err := f.service.BackupTasks(t.Context(), id)
	if err != nil || len(tasks) != 0 {
		t.Fatalf("got %v, %v", tasks, err)
	}
	// As Proxmox lists them: the newest first, and numbers sometimes as text.
	f.fake.SetClusterTasks([]map[string]any{
		{"upid": "UPID:pve1:5", "node": "pve1", "type": "vzdump", "id": "", "starttime": 1798500000},
		{"upid": "UPID:pve1:4", "node": "pve1", "type": "vzdump", "id": "", "endtime": "1798490400", "status": "job errors"},
		{"upid": "UPID:pve2:3", "node": "pve2", "type": "vzdump", "id": "201", "endtime": 1798490300, "status": "WARNINGS: 1"},
		{"upid": "UPID:pve1:2", "node": "pve1", "type": "qmstart", "id": "100", "endtime": 1798490200, "status": "start failed"},
		{"upid": "UPID:pve1:1", "node": "pve1", "type": "vzdump", "id": "100", "endtime": 1798490100, "status": "OK"},
	})
	tasks, err = f.service.BackupTasks(t.Context(), id)
	want := []proxmox.BackupTask{
		{UPID: "UPID:pve1:1", Node: "pve1", GuestID: 100, EndedAt: 1798490100, Status: "OK"},
		{UPID: "UPID:pve2:3", Node: "pve2", GuestID: 201, EndedAt: 1798490300, Status: "WARNINGS: 1"},
		{UPID: "UPID:pve1:4", Node: "pve1", EndedAt: 1798490400, Status: "job errors", Failed: true},
	}
	if err != nil || !reflect.DeepEqual(tasks, want) {
		t.Errorf("got %+v, %v", tasks, err)
	}
	if _, err := f.service.BackupTasks(t.Context(), id+1); err == nil {
		t.Error("a connection that does not exist gave no error")
	}
}
