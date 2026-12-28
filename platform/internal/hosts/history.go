package hosts

import "context"

// History returns the changes that were asked of all Linux servers, newest
// first, without what their programs printed. before is the ID of the
// oldest one already shown, or 0 to start with the newest.
func (s *Service) History(ctx context.Context, before int64, limit int) ([]Job, error) {
	query := `SELECT id, host_id, host_name, user, action, subject, state, detail, reboot_required, started_at, finished_at FROM linux_jobs`
	args := []any{}
	if before > 0 {
		query += ` WHERE id < ?`
		args = append(args, before)
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []Job{}
	for rows.Next() {
		var j Job
		if err := rows.Scan(&j.ID, &j.HostID, &j.HostName, &j.User, &j.Action, &j.Subject, &j.State, &j.Detail,
			&j.RebootRequired, &j.StartedAt, &j.FinishedAt); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}
