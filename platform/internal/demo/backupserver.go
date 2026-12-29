package demo

import (
	"strconv"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/pbs/pbstest"
)

// shownBackupAddress is put in place of the stand-in backup server's real
// address, which is a port on this computer.
const shownBackupAddress = "pbs.example.com:8007"

// backupServer fills the stand-in Proxmox Backup Server: a datastore that
// is filling up, with a week of nightly backups of the cluster's guests, and
// a second one that copies them elsewhere and is never verified. One backup
// failed its verification and one failed last night, so that the page has
// something to point at.
func backupServer(s *pbstest.Server) {
	now := time.Now()
	day := int64(86400)
	night := now.Truncate(24*time.Hour).Unix() + 3*3600 // 03:00 UTC today
	if night > now.Unix() {
		night -= day
	}
	verifiedAt := night + 2*3600
	if verifiedAt > now.Unix() {
		verifiedAt -= day
	}
	type guest struct {
		kind, id, name string
		size           int64
	}
	guests := []guest{{"vm", "100", "web", 64}, {"vm", "101", "media", 120}, {"vm", "102", "home-assistant", 32},
		{"ct", "200", "dns", 8}, {"ct", "201", "proxy", 8}}
	var nightly, copies []map[string]any
	for _, g := range guests {
		for age := range int64(7) {
			at := night - age*day
			// Last night's backup of the media server failed: see the tasks.
			if g.id == "101" && age == 0 {
				continue
			}
			snapshot := map[string]any{"backup-type": g.kind, "backup-id": g.id, "backup-time": at, "files": []any{},
				"owner": "backup@pbs", "size": g.size * gib, "comment": g.name}
			copies = append(copies, snapshot)
			verified := map[string]any{"backup-type": g.kind, "backup-id": g.id, "backup-time": at, "files": []any{},
				"owner": "backup@pbs", "size": g.size * gib, "comment": g.name}
			switch {
			case at > verifiedAt:
				// Made after the last verification.
			case g.id == "102" && age == 3:
				verified["verification"] = map[string]any{"state": "failed", "upid": pbstest.UPID("verificationjob", "tank:v-tank", verifiedAt)}
			default:
				verified["verification"] = map[string]any{"state": "ok", "upid": pbstest.UPID("verificationjob", "tank:v-tank", verifiedAt)}
			}
			if g.id == "100" && age == 6 {
				verified["protected"] = true
			}
			nightly = append(nightly, verified)
		}
	}
	nightly = append(nightly, map[string]any{"backup-type": "host", "backup-id": "laptop", "backup-time": now.Unix() - 3*day, "files": []any{},
		"owner": "backup@pbs", "size": 210 * gib, "fingerprint": "5d:3c:9a:0e:71:f4:2b:88"})

	failedBackup := night + 1260
	s.Set(func(s *pbstest.Server) {
		s.Stores = []pbstest.Store{
			{Name: "tank", Comment: "Nightly backups of the cluster",
				Usage: map[string]any{"total": 4000 * gib, "used": 3310 * gib, "avail": 690 * gib, "estimated-full-date": now.Unix() + 47*day},
				GC: map[string]any{"upid": pbstest.UPID("garbage_collection", "tank", night+5*3600-day), "index-data-bytes": 19800 * gib,
					"disk-bytes": 3290 * gib, "removed-bytes": 41 * gib, "pending-bytes": 9 * gib, "still-bad": 1, "schedule": "daily 08:00",
					"next-run": nextAt(now, 8), "last-run-endtime": nextAt(now, 8) - day + 1500, "last-run-state": "OK"},
				Snapshots: map[string][]map[string]any{"": nightly}},
			{Name: "offsite", Comment: "Copy at a friend's house",
				Usage:     map[string]any{"total": 8000 * gib, "used": 3400 * gib, "avail": 4600 * gib},
				GC:        map[string]any{"index-data-bytes": 0, "disk-bytes": 0, "removed-bytes": 0, "pending-bytes": 0, "still-bad": 0},
				Snapshots: map[string][]map[string]any{"": copies}},
		}
		s.VerifyJobs = []map[string]any{{"id": "v-tank", "store": "tank", "schedule": "daily 05:00", "ignore-verified": true, "outdated-after": 30,
			"comment": "Every new backup, and again after a month", "next-run": verifiedAt + day, "last-run-endtime": verifiedAt + 2400,
			"last-run-state": "verification failed - please check the log for details",
			"last-run-upid":  pbstest.UPID("verificationjob", "tank:v-tank", verifiedAt)}}
		s.PruneJobs = []map[string]any{
			{"id": "p-tank", "store": "tank", "schedule": "daily 07:00", "keep-daily": 7, "keep-weekly": 4, "keep-monthly": 6,
				"next-run": nextAt(now, 7), "last-run-endtime": nextAt(now, 7) - day + 40, "last-run-state": "OK"},
			{"id": "p-offsite", "store": "offsite", "schedule": "sun 07:00", "keep-daily": 7, "keep-monthly": 12,
				"next-run": nextAt(now, 7) + 3*day, "last-run-endtime": nextAt(now, 7) - 4*day + 55, "last-run-state": "OK"},
		}
		s.Tasks = []map[string]any{
			{"upid": pbstest.UPID("backup", "tank:vm/101", failedBackup-1260), "worker_type": "backup", "worker_id": "tank:vm/101", "user": "backup@pbs",
				"starttime": failedBackup - 1260, "endtime": failedBackup, "status": "backup ended, but finished flag is not set."},
			{"upid": pbstest.UPID("verificationjob", "tank:v-tank", verifiedAt), "worker_type": "verificationjob", "worker_id": "tank:v-tank",
				"user": "root@pam", "starttime": verifiedAt, "endtime": verifiedAt + 2400, "status": "verification failed - please check the log for details"},
			{"upid": pbstest.UPID("syncjob", "offsite:s-"+strconv.Itoa(1), night-4*day), "worker_type": "syncjob", "worker_id": "offsite:s-1",
				"user": "root@pam", "starttime": night - 4*day, "endtime": night - 4*day + 95, "status": "sync failed with some errors."},
		}
	})
}

// nextAt returns the next time it is hour o'clock, UTC.
func nextAt(now time.Time, hour int64) int64 {
	at := now.Truncate(24*time.Hour).Unix() + hour*3600
	if at <= now.Unix() {
		at += 86400
	}
	return at
}
