package hosts

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
)

// Two machines with one key
//
// A server is known by the key of its agent. A clone of a guest, a template
// with the agent inside, or a backup restored beside the original starts
// with the same key, so both call in as the same server and a change would
// go to whichever calls first.
//
// Every running agent sends a mark that it makes up when it starts. One
// agent therefore only ever moves on to a new mark, when it is restarted.
// A mark that comes back after another one called in between proves that
// two agents are running with the key at the same time.

const (
	// maxMarks is how many marks are remembered for a server.
	maxMarks = 8
	// clashLife is how long after the last proof a server still counts as
	// shared by two machines. Both call at least every half minute, so the
	// proof is renewed long before this while both are running.
	clashLife = 5 * time.Minute
	// lostWait is how long a change may be missing from what its agent says
	// it is working on before it is ended.
	lostWait = time.Minute
)

// ErrTwoMachines is written for the person.
var ErrTwoMachines = Refused{"Two machines are using this server's key, so a change could land on either of them. Give the copy its own identity first: the server's tile says how."}

type mark struct {
	Mark string `json:"mark"`
	Seen int64  `json:"seen"`
}

// noteMark adds the mark of a call to the saved list. It reports a clash:
// the mark is known, and another one has called since.
func noteMark(saved, now string, at time.Time) (string, bool) {
	if now == "" {
		return saved, false // an agent from before marks
	}
	now = cut(cleanName(now), 64)
	var list []mark
	if saved != "" && json.Unmarshal([]byte(saved), &list) != nil {
		list = nil
	}
	i := slices.IndexFunc(list, func(m mark) bool { return m.Mark == now })
	clash := i >= 0 && i != len(list)-1
	if i >= 0 {
		list = slices.Delete(list, i, i+1)
	}
	list = append(list, mark{now, at.Unix()})
	if len(list) > maxMarks {
		list = list[len(list)-maxMarks:]
	}
	raw, _ := json.Marshal(list)
	return string(raw), clash
}

func clashes(clashAt int64, now time.Time) bool {
	return clashAt > 0 && now.Sub(time.Unix(clashAt, 0)) < clashLife
}

// endLost ends the changes of a server that count as running and that its
// agent does not name among the ones it is working on. The hand-over was
// lost on the way, or the agent or its server was restarted meanwhile.
// Ending them is safe, because the agent itself says it is not doing them.
// Without this such a change blocked its server until it was given up,
// more than an hour later.
//
// running is nil for an agent that doesn't say. before and version are the
// agent's version at its previous call and now.
func (s *Service) endLost(ctx context.Context, host int64, running *[]string, before, version string) {
	if running == nil {
		return
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, token, action FROM linux_jobs WHERE host_id = ? AND state = 'running'", host)
	if err != nil {
		slog.Error("the jobs of a Linux server could not be read", "error", err)
		return
	}
	type lost struct {
		id            int64
		token, action string
	}
	var list []lost
	for rows.Next() {
		var l lost
		if rows.Scan(&l.id, &l.token, &l.action) == nil {
			list = append(list, l)
		}
	}
	rows.Close()
	now := s.now()
	var updated, gone []int64
	s.mu.Lock()
	for _, job := range list {
		since, known := s.missing[job.id]
		switch {
		case slices.Contains(*running, job.token):
			delete(s.missing, job.id)
		case job.action == UpdateAgent && before != "" && version != before:
			// An agent that replaced itself can't deliver the old one's
			// answer if that got lost. Calling with another version is
			// the answer.
			delete(s.missing, job.id)
			updated = append(updated, job.id)
		case !known:
			// Not at once: the answer may be on its way in another call.
			s.missing[job.id] = now
		case now.Sub(since) >= lostWait:
			delete(s.missing, job.id)
			gone = append(gone, job.id)
		}
	}
	s.mu.Unlock()
	for _, id := range updated {
		s.finish(ctx, id, "ok", "", ops.Outcome{Output: "The agent now runs version " + version + ".\n"})
	}
	for _, id := range gone {
		s.finish(ctx, id, "unknown", "The server's agent is no longer working on this and never reported how it went. "+
			"The agent or the server was probably restarted meanwhile. Check on the server whether it was done.", ops.Outcome{})
	}
}
