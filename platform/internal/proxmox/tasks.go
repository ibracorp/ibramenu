package proxmox

import (
	"cmp"
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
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

// backupHistory is how far back BackupTasks looks. A backup job that runs
// once a week is still in it.
const backupHistory = 8 * 24 * time.Hour

// BackupTasks returns the backups that ended in the last eight days, oldest
// first. They are read from each node's own history of tasks. The list for
// the whole cluster is not enough for this: it holds 25 finished tasks for
// each node, of every kind, so on a busy day last night's backup is gone
// from it by the morning.
func (s *Service) BackupTasks(ctx context.Context, id int64) ([]BackupTask, error) {
	client, err := s.client(ctx, id)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	type task struct {
		UPID, Node, Type, ID, Status string
		EndTime                      number
	}
	var nodes []struct{ Node, Status string }
	if err := client.get(ctx, "/nodes", &nodes); err != nil {
		return nil, saved(err)
	}
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		tasks []task
	)
	since := strconv.FormatInt(time.Now().Add(-backupHistory).Unix(), 10)
	for _, node := range nodes {
		if node.Status != "online" || node.Node == "" {
			continue
		}
		wg.Go(func() {
			var own []task
			// A node that gives no answer about its history is left to the
			// short list below.
			if client.get(ctx, "/nodes/"+url.PathEscape(node.Node)+"/tasks?typefilter=vzdump&source=archive&limit=500&since="+since, &own) != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, one := range own {
				if one.Node == "" {
					one.Node = node.Node
				}
				tasks = append(tasks, one)
			}
		})
	}
	wg.Wait()
	// The short list of the cluster adds what a node did not say itself:
	// a node that is off just now, or one that gave no answer.
	var short []task
	if err := client.get(ctx, "/cluster/tasks", &short); err != nil {
		return nil, saved(err)
	}
	known := map[string]bool{}
	for _, one := range tasks {
		known[one.UPID] = true
	}
	for _, one := range short {
		if !known[one.UPID] {
			tasks = append(tasks, one)
		}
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
	slices.SortStableFunc(list, func(a, b BackupTask) int { return cmp.Compare(a.EndedAt, b.EndedAt) })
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
// first. It is the cluster's short list, which is enough for what happened
// in the last few minutes.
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
