package proxmox

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// BackupTask is a backup on a Proxmox server that has ended, whoever
// started it: a backup job, a person in Proxmox, or IBRAMENU.
type BackupTask struct {
	// UPID is Proxmox's name for the task.
	UPID string
	Node string
	// GuestID is the guest that was backed up. 0 for a job of several guests.
	GuestID int
	// EndedAt is a Unix time.
	EndedAt int64
	// Status is what Proxmox says about how it ended, such as "OK" or "job errors".
	Status string
	Failed bool
}

// BackupTasks returns the backups that ended recently, oldest first.
// Proxmox only keeps a short list of recent tasks, so ask often.
func (s *Service) BackupTasks(ctx context.Context, id int64) ([]BackupTask, error) {
	client, err := s.client(ctx, id)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var tasks []struct {
		UPID, Node, Type, ID, Status string
		EndTime                      number
	}
	if err := client.get(ctx, "/cluster/tasks", &tasks); err != nil {
		return nil, saved(err)
	}
	list := []BackupTask{}
	for _, task := range tasks {
		// A task without an end is still running.
		if task.Type != "vzdump" || task.EndTime == 0 {
			continue
		}
		guest, _ := strconv.Atoi(task.ID)
		list = append(list, BackupTask{UPID: task.UPID, Node: task.Node, GuestID: guest, EndedAt: int64(task.EndTime), Status: task.Status,
			// A backup that ended with warnings was still made.
			Failed: task.Status != "OK" && !strings.HasPrefix(task.Status, "WARNINGS")})
	}
	// Proxmox lists the newest first.
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
	return list, nil
}

// Task is something that Proxmox was asked to do lately, by anyone.
type Task struct {
	Node string
	// Type is what Proxmox calls the task, such as "qmstop" or "vzshutdown".
	Type string
	// GuestID is 0 for a task that is not about one guest.
	GuestID int
	// StartedAt and EndedAt are Unix times. EndedAt is 0 while it runs.
	StartedAt, EndedAt int64
}

// Tasks returns what a Proxmox server was asked to do lately, newest
// first. Proxmox only keeps a short list, so ask often.
func (s *Service) Tasks(ctx context.Context, id int64) ([]Task, error) {
	client, err := s.client(ctx, id)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var tasks []struct {
		Node, Type, ID     string
		StartTime, EndTime number
	}
	if err := client.get(ctx, "/cluster/tasks", &tasks); err != nil {
		return nil, saved(err)
	}
	list := make([]Task, 0, len(tasks))
	for _, task := range tasks {
		guest, _ := strconv.Atoi(task.ID)
		list = append(list, Task{Node: task.Node, Type: task.Type, GuestID: guest, StartedAt: int64(task.StartTime), EndedAt: int64(task.EndTime)})
	}
	return list, nil
}
