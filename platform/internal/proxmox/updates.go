package proxmox

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What is known about the pending updates of a node.
const (
	// UpdatesRead: the node answered, and Count says how many are pending.
	UpdatesRead = "read"
	// UpdatesHidden: Proxmox does not let the read-only token see them.
	UpdatesHidden = "hidden"
	// UpdatesFailed: the node was asked and gave no usable answer.
	UpdatesFailed = "failed"
)

// auditorSeesUpdates is the first Proxmox VE that shows a node's pending
// updates to an account that can only read (Sys.Audit). Older ones want
// Sys.Modify, which also lets an account change the node's settings, so
// IBRAMENU does not ask for it.
var auditorSeesUpdates = [3]int{9, 2, 31}

// NodeUpdates is what one node of a Proxmox server says about the updates of
// Proxmox itself and of the system under it. They are the ones the node knew
// of when it last refreshed its package lists, which Proxmox does once a day.
type NodeUpdates struct {
	Node string `json:"node"`
	// State is "read", "hidden" or "failed".
	State string `json:"state"`
	// Count is how many updates are pending. It says nothing unless State is "read".
	Count int `json:"count"`
	// Problem says, for the person, why the updates are not known and what
	// to do about it. Empty when State is "read".
	Problem string `json:"problem,omitempty"`
}

// NodeUpdates asks every node that is online for its pending updates, with
// the read-only token. It only reads: it does not refresh the node's package
// lists, and nothing is installed. A node that is offline is left out.
func (s *Service) NodeUpdates(ctx context.Context, id int64) ([]NodeUpdates, error) {
	client, err := s.client(ctx, id)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var nodes []struct{ Node, Status string }
	if err := client.get(ctx, "/nodes", &nodes); err != nil {
		return nil, saved(err)
	}
	list := []NodeUpdates{}
	for _, node := range nodes {
		if node.Status == "online" && node.Node != "" {
			list = append(list, NodeUpdates{Node: node.Node})
		}
	}
	slices.SortFunc(list, func(a, b NodeUpdates) int { return cmp.Compare(a.Node, b.Node) })

	var wg sync.WaitGroup
	for i := range list {
		wg.Go(func() {
			node := &list[i]
			// Only counted, so whatever else Proxmox says about a package is not read.
			var packages []struct{}
			switch err := saved(client.get(ctx, "/nodes/"+node.Node+"/apt/update", &packages)); {
			case err == nil:
				node.State, node.Count = UpdatesRead, len(packages)
			case errors.Is(err, ErrForbidden):
				node.State = UpdatesHidden
			case errors.Is(err, ErrNotProxmox):
				// The node that was asked could not get an answer from this one.
				node.State, node.Problem = UpdatesFailed, "The node didn't answer the question."
			case ForPerson(err):
				node.State, node.Problem = UpdatesFailed, err.Error()
			case errors.Is(err, context.DeadlineExceeded):
				node.State, node.Problem = UpdatesFailed, "It took too long to respond."
			default:
				node.State, node.Problem = UpdatesFailed, "Something went wrong. The server's log has the details."
				slog.Error("the pending updates of a Proxmox node could not be read", "node", node.Node, "error", err)
			}
		})
	}
	wg.Wait()

	if slices.ContainsFunc(list, func(node NodeUpdates) bool { return node.State == UpdatesHidden }) {
		// Why they are hidden depends on the version, so that the person is
		// told the step that helps.
		problem := "Proxmox won't let the read-only token read them. Give it the PVEAuditor role on the path /."
		if version, err := client.Version(ctx); err == nil && olderThan(version, auditorSeesUpdates) {
			problem = "Proxmox VE older than 9.2.31 doesn't show them to a read-only account. Update Proxmox on that node, and they'll show here."
		}
		for i := range list {
			if list[i].State == UpdatesHidden {
				list[i].Problem = problem
			}
		}
	}
	return list, nil
}

// olderThan reports whether a version of Proxmox VE, such as "9.2.31" or
// "8.4.1", comes before than. A version it cannot read does not.
func olderThan(version string, than [3]int) bool {
	parts := strings.SplitN(version, ".", 3)
	if len(parts) != 3 {
		return false
	}
	for i, part := range parts {
		// A test build can be called "9.2.31~1".
		digits := part
		if end := strings.IndexFunc(part, func(r rune) bool { return r < '0' || r > '9' }); end >= 0 {
			digits = part[:end]
		}
		n, err := strconv.Atoi(digits)
		if err != nil {
			return false
		}
		if n != than[i] {
			return n < than[i]
		}
	}
	return false
}
