package pbs_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/pbs"
	"github.com/ibracorp/ibramenu/platform/internal/pbs/pbstest"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

type fixture struct {
	fake    *pbstest.Server
	service *pbs.Service
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	fake := pbstest.New()
	t.Cleanup(fake.Close)
	dir := t.TempDir()
	db, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, err := secrets.Load(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	return fixture{fake, pbs.NewService(db, box)}
}

func (f fixture) request() pbs.Request {
	return pbs.Request{Address: f.fake.Address(), TokenID: pbstest.TokenID, Secret: pbstest.Secret, Fingerprint: f.fake.Fingerprint()}
}

func (f fixture) connect(t *testing.T) pbs.Connection {
	t.Helper()
	connection, err := f.service.Add(t.Context(), f.request())
	if err != nil {
		t.Fatal(err)
	}
	return connection
}

func TestConnect(t *testing.T) {
	f := newFixture(t)

	// The certificate of a new server has to be confirmed first, and the
	// token is not sent before that.
	request := f.request()
	request.Fingerprint = ""
	_, err := f.service.Add(t.Context(), request)
	var untrusted proxmox.Untrusted
	if !errors.As(err, &untrusted) || untrusted.Fingerprint != f.fake.Fingerprint() {
		t.Fatalf("an unknown certificate gave %v", err)
	}
	if len(f.fake.Asked) != 0 {
		t.Errorf("the server was asked %v before its certificate was confirmed", f.fake.Asked)
	}

	for name, tt := range map[string]struct {
		change func(*pbs.Request)
		want   error
	}{
		"no address":        {func(r *pbs.Request) { r.Address = " " }, pbs.ErrAddress},
		"plain HTTP":        {func(r *pbs.Request) { r.Address = "http://pbs.example.net" }, pbs.ErrAddress},
		"a user, not token": {func(r *pbs.Request) { r.TokenID = "ibramenu@pbs" }, pbs.ErrTokenID},
		"no secret":         {func(r *pbs.Request) { r.Secret = "" }, pbs.ErrSecret},
		"wrong secret":      {func(r *pbs.Request) { r.Secret = "wrong" }, pbs.ErrRefused},
		"half fingerprint":  {func(r *pbs.Request) { r.Fingerprint = "AB:CD" }, proxmox.ErrFingerprint},
		"other certificate": {func(r *pbs.Request) { r.Fingerprint = strings.Repeat("AB:", 31) + "AB" }, proxmox.ErrCertChanged},
	} {
		request := f.request()
		tt.change(&request)
		if _, err := f.service.Add(t.Context(), request); !errors.Is(err, tt.want) || !pbs.ForPerson(err) {
			t.Errorf("%s: got %v, want %v", name, err, tt.want)
		}
	}

	// A token without privileges sees nothing, and one that can change
	// things needs a yes first.
	f.fake.Set(func(s *pbstest.Server) { s.Rights = map[string]map[string]bool{} })
	if _, err := f.service.Add(t.Context(), f.request()); !errors.Is(err, pbs.ErrNoRights) {
		t.Errorf("a token without privileges gave %v", err)
	}
	f.fake.Set(func(s *pbstest.Server) {
		s.Rights = map[string]map[string]bool{"/": {"Datastore.Audit": true, "Datastore.Read": true, "Datastore.Prune": true}}
	})
	var more pbs.MoreThanRead
	if _, err := f.service.Add(t.Context(), f.request()); !errors.As(err, &more) || !slices.Equal(more.Rights, []string{"Datastore.Prune", "Datastore.Read"}) {
		t.Errorf("a token that can prune gave %v", err)
	}
	request = f.request()
	request.AllowMore = true
	connection, err := f.service.Add(t.Context(), request)
	if err != nil || connection.Version != "4.1.2" || connection.TokenID != pbstest.TokenID {
		t.Fatalf("connecting gave %+v, %v", connection, err)
	}
	if _, err := f.service.Add(t.Context(), f.request()); !errors.Is(err, pbs.ErrExists) {
		t.Errorf("connecting twice gave %v", err)
	}

	list, err := f.service.List(t.Context())
	if err != nil || len(list) != 1 || list[0].Version != "4.1.2" || list[0].Problem != "" {
		t.Fatalf("the list is %+v, %v", list, err)
	}
	// A token that was deleted on the server shows as a problem, although
	// the version is public.
	f.fake.Set(func(s *pbstest.Server) { s.Rights = nil })
	f.fake.Close()
	list, err = f.service.List(t.Context())
	if err != nil || len(list) != 1 || list[0].Version != "" || !strings.HasPrefix(list[0].Problem, "Couldn't reach") {
		t.Errorf("the list with the server off is %+v, %v", list, err)
	}

	if address, err := f.service.Remove(t.Context(), connection.ID); err != nil || address != f.fake.Address() {
		t.Errorf("removing gave %q, %v", address, err)
	}
	if _, err := f.service.Remove(t.Context(), connection.ID); !errors.Is(err, pbs.ErrNotFound) {
		t.Errorf("removing twice gave %v", err)
	}
	if _, err := f.service.Overview(t.Context(), connection.ID); !errors.Is(err, pbs.ErrNotFound) {
		t.Errorf("reading a removed server gave %v", err)
	}
}

func TestUsualPort(t *testing.T) {
	// Nothing listens there: what matters is which address was tried.
	f := newFixture(t)
	_, err := f.service.Add(t.Context(), pbs.Request{Address: "127.0.0.1", TokenID: pbstest.TokenID, Secret: pbstest.Secret})
	var unreachable proxmox.Unreachable
	if !errors.As(err, &unreachable) || unreachable.Address != "https://127.0.0.1:8007" {
		t.Errorf("got %v", err)
	}
}

const gib = int64(1) << 30

func TestOverview(t *testing.T) {
	f := newFixture(t)
	now := time.Now().Unix()
	f.fake.Set(func(s *pbstest.Server) {
		s.Stores = []pbstest.Store{
			{Name: "tank", Comment: "Main backups",
				Usage: map[string]any{"total": 1000 * gib, "used": 930 * gib, "avail": 70 * gib, "estimated-full-date": now + 5*86400},
				GC: map[string]any{"upid": pbstest.UPID("garbage_collection", "tank", now-7200), "index-data-bytes": 4000 * gib, "disk-bytes": 800 * gib,
					"removed-bytes": 12 * gib, "pending-bytes": 3 * gib, "still-bad": 2, "schedule": "daily", "next-run": now + 3600,
					"last-run-endtime": now - 7000, "last-run-state": "OK"}},
			{Name: "offsite", Maintenance: "read-only,message=moving disks",
				Usage: map[string]any{"total": 500 * gib, "used": 100 * gib, "avail": 400 * gib, "estimated-full-date": now - 86400},
				GC:    map[string]any{"index-data-bytes": 0, "disk-bytes": 0}},
			{Name: "broken", Usage: map[string]any{"error": "unable to open chunk store\nat /mnt/broken"}},
		}
		s.VerifyJobs = []map[string]any{
			{"id": "v-tank", "store": "tank", "schedule": "sat 02:00", "outdated-after": 30, "ignore-verified": true,
				"next-run": now + 86400, "last-run-endtime": now - 86400, "last-run-state": "verification failed - please check the log for details",
				"last-run-upid": pbstest.UPID("verificationjob", "tank:v-tank", now-90000)},
		}
		s.PruneJobs = []map[string]any{
			{"id": "p-tank", "store": "tank", "schedule": "daily", "keep-daily": 7, "keep-weekly": 4, "last-run-endtime": now - 3600, "last-run-state": "OK"},
			{"id": "p-off", "store": "offsite", "schedule": "daily", "keep-last": 3, "disable": true, "ns": "lab"},
			{"id": "p-gone", "store": "removed", "schedule": "daily"},
		}
		s.Tasks = []map[string]any{
			{"upid": pbstest.UPID("backup", "tank:vm/101", now-3600), "worker_type": "backup", "worker_id": "tank:vm/101", "user": "backup@pbs",
				"starttime": now - 3600, "endtime": now - 3500, "status": "connection error: timed out"},
			{"upid": pbstest.UPID("sync", "offsite", now-200000), "worker_type": "syncjob", "worker_id": "offsite", "user": "root@pam",
				"starttime": now - 200000, "endtime": now - 199000, "status": "WARNINGS: 2"},
			{"upid": pbstest.UPID("backup", "tank:ct/105", now-300000), "worker_type": "backup", "worker_id": "tank:ct/105", "user": "backup@pbs",
				"starttime": now - 300000, "endtime": now - 299000, "status": "backup ended, but finished flag is not set."},
			{"upid": pbstest.UPID("backup", "tank:ct/106", now-60), "worker_type": "backup", "worker_id": "tank:ct/106", "user": "backup@pbs",
				"starttime": now - 60},
			{"upid": pbstest.UPID("backup", "tank:ct/107", now-30*86400), "worker_type": "backup", "worker_id": "tank:ct/107", "user": "backup@pbs",
				"starttime": now - 30*86400, "endtime": now - 30*86400 + 5, "status": "too old to matter"},
		}
	})
	connection := f.connect(t)
	overview, err := f.service.Overview(t.Context(), connection.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(overview.Datastores) != 3 || len(overview.Unread) != 0 {
		t.Fatalf("got %+v", overview)
	}
	broken, offsite, tank := overview.Datastores[0], overview.Datastores[1], overview.Datastores[2]
	if broken.Name != "broken" || broken.Problem != "unable to open chunk store at /mnt/broken" || broken.Total != 0 {
		t.Errorf("the unreadable datastore is %+v", broken)
	}
	if offsite.Maintenance != "read-only" || offsite.FullAt != 0 || offsite.GC == nil || offsite.GC.LastRun != 0 || len(offsite.VerifyJobs) != 0 ||
		len(offsite.PruneJobs) != 1 || !offsite.PruneJobs[0].Disabled || offsite.PruneJobs[0].Keep != "3 last" || offsite.PruneJobs[0].Namespace != "lab" {
		t.Errorf("offsite is %+v", offsite)
	}
	if tank.Comment != "Main backups" || tank.Total != 1000*gib || tank.Used != 930*gib || tank.Available != 70*gib || tank.FullAt != now+5*86400 {
		t.Errorf("tank is %+v", tank)
	}
	if gc := tank.GC; gc == nil || gc.Schedule != "daily" || gc.LastRun != now-7000 || gc.Failed || gc.BadChunks != 2 ||
		gc.DataBytes != 4000*gib || gc.DiskBytes != 800*gib || gc.RemovedBytes != 12*gib || gc.PendingBytes != 3*gib {
		t.Errorf("tank's garbage collection is %+v", gc)
	}
	if len(tank.VerifyJobs) != 1 || !tank.VerifyJobs[0].Failed || tank.VerifyJobs[0].ReverifyDays != 30 || tank.VerifyJobs[0].Schedule != "sat 02:00" {
		t.Errorf("tank's verification jobs are %+v", tank.VerifyJobs)
	}
	if len(tank.PruneJobs) != 1 || tank.PruneJobs[0].Keep != "7 daily, 4 weekly" || tank.PruneJobs[0].Failed {
		t.Errorf("tank's prune jobs are %+v", tank.PruneJobs)
	}
	// Newest first, without the one that is running, the one that only had
	// warnings and the one from before the week.
	if len(overview.FailedTasks) != 2 || overview.FailedTasks[0].Subject != "tank:vm/101" || overview.FailedTasks[0].Kind != "backup" ||
		overview.FailedTasks[1].Subject != "tank:ct/105" || overview.FailedTasks[0].Status != "connection error: timed out" {
		t.Errorf("the failed tasks are %+v", overview.FailedTasks)
	}
	var texts []string
	for _, finding := range overview.Findings {
		texts = append(texts, finding.Level+": "+finding.Text)
	}
	want := []string{
		"attention: The server can't read datastore broken: unable to open chunk store at /mnt/broken",
		"attention: Datastore tank is 93% full.",
		"attention: Datastore tank has 2 damaged chunks. Backups that use them can't be restored in full.",
		"attention: Verification job v-tank of tank failed: verification failed - please check the log for details",
		"attention: 1 backup failed in the last 24 hours.",
		"info: Datastore offsite is in maintenance mode (read-only).",
		"info: Garbage collection isn't scheduled for offsite, so the space of pruned backups is only freed when someone runs it.",
		"info: Nothing verifies the backups in offsite on a schedule. You can add a verification job in Proxmox Backup Server.",
	}
	if !slices.Equal(texts, want) {
		t.Errorf("the findings are:\n%s\nwant:\n%s", strings.Join(texts, "\n"), strings.Join(want, "\n"))
	}
	if f.fake.Changes != 0 {
		t.Errorf("the server was asked to change something %d times", f.fake.Changes)
	}
}

func TestOverviewOfAnOlderServerWithALimitedToken(t *testing.T) {
	f := newFixture(t)
	now := time.Now().Unix()
	f.fake.Set(func(s *pbstest.Server) {
		s.Old, s.NoTasks = true, true
		s.Stores = []pbstest.Store{{Name: "tank", Usage: map[string]any{"total": 100 * gib, "used": 50 * gib, "avail": 50 * gib,
			"estimated-full-date": now + 10*86400 + 3600,
			"gc-status":           map[string]any{"upid": pbstest.UPID("garbage_collection", "tank", now-500), "disk-bytes": gib, "index-data-bytes": 2 * gib}}},
			// The server lists a datastore without numbers when the token
			// may only see part of it.
			{Name: "shared"}}
		s.VerifyJobs = []map[string]any{{"id": "v", "store": "tank", "schedule": "daily"}, {"id": "v2", "store": "shared", "schedule": "daily"}}
	})
	connection := f.connect(t)
	overview, err := f.service.Overview(t.Context(), connection.ID)
	if err != nil {
		t.Fatal(err)
	}
	tank := overview.Datastores[1]
	if tank.GC == nil || tank.GC.LastRun != now-500 || tank.GC.Schedule != "" || tank.GC.DiskBytes != gib {
		t.Errorf("the garbage collection of an older server is %+v", tank.GC)
	}
	if shared := overview.Datastores[0]; shared.Total != 0 || shared.Problem != "" {
		t.Errorf("the datastore without numbers is %+v", shared)
	}
	if !slices.Equal(overview.Unread, []string{"tasks"}) {
		t.Errorf("unread is %v", overview.Unread)
	}
	if len(overview.Findings) != 1 || overview.Findings[0].Text != "At the current rate, datastore tank will be full in about 10 days." {
		t.Errorf("the findings are %+v", overview.Findings)
	}
}

func TestContents(t *testing.T) {
	f := newFixture(t)
	now := time.Now().Unix()
	snapshot := func(kind, id string, at int64, more map[string]any) map[string]any {
		s := map[string]any{"backup-type": kind, "backup-id": id, "backup-time": at, "files": []any{}, "owner": "backup@pbs", "size": 4 * gib}
		for key, value := range more {
			s[key] = value
		}
		return s
	}
	verified := func(state string, at int64) map[string]any {
		return map[string]any{"verification": map[string]any{"state": state, "upid": pbstest.UPID("verify", "tank", at)}}
	}
	many := []map[string]any{}
	for i := range int64(130) {
		many = append(many, snapshot("host", "nas", now-i*3600, nil))
	}
	f.fake.Set(func(s *pbstest.Server) {
		s.Stores = []pbstest.Store{{Name: "tank", Snapshots: map[string][]map[string]any{
			"": append([]map[string]any{
				snapshot("vm", "101", now-86400, verified("ok", now-80000)),
				snapshot("vm", "101", now-3600, map[string]any{"comment": "web", "protected": true, "fingerprint": "ab:cd"}),
				snapshot("vm", "101", now-2*86400, verified("failed", now-90000)),
				snapshot("ct", "1050", now-7200, verified("ok", now-7000)),
				snapshot("ct", "105", now-7200, nil),
				snapshot("vm", "99", now-100, nil),
			}, many...),
			"lab":    {snapshot("vm", "101", now-50, nil)},
			"closed": {snapshot("vm", "7", now-50, nil)},
		}}}
	})
	connection := f.connect(t)
	contents, err := f.service.Contents(t.Context(), connection.ID, "tank")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, group := range contents.Groups {
		names = append(names, group.Namespace+"/"+group.Kind+"/"+group.ID)
	}
	if want := []string{"/vm/99", "/vm/101", "/ct/105", "/ct/1050", "/host/nas", "lab/vm/101"}; !slices.Equal(names, want) {
		t.Fatalf("the groups are %v, want %v", names, want)
	}
	if contents.Snapshots != 137 || contents.Verified != 2 || contents.Failed != 1 || contents.Unverified != 134 || !slices.Equal(contents.Skipped, []string{"closed"}) {
		t.Errorf("the totals are %+v", contents)
	}
	web := contents.Groups[1]
	if web.Count != 3 || web.LastBackup != now-3600 || web.Note != "web" || web.Owner != "backup@pbs" ||
		web.Verified != 1 || web.Failed != 1 || web.Unverified != 1 || len(web.Snapshots) != 3 {
		t.Fatalf("the group of guest 101 is %+v", web)
	}
	if newest := web.Snapshots[0]; !newest.Protected || !newest.Encrypted || newest.Verify != "" || newest.Size != 4*gib {
		t.Errorf("its newest backup is %+v", newest)
	}
	if second, oldest := web.Snapshots[1], web.Snapshots[2]; second.Verify != "ok" || second.VerifiedAt != now-80000 || oldest.Verify != "failed" {
		t.Errorf("its older backups are %+v and %+v", second, oldest)
	}
	if nas := contents.Groups[4]; nas.Count != 130 || len(nas.Snapshots) != 100 || nas.Snapshots[0].Time != now {
		t.Errorf("the long group has %d backups and lists %d", nas.Count, len(nas.Snapshots))
	}

	if _, err := f.service.Contents(t.Context(), connection.ID, "gone"); !errors.Is(err, pbs.ErrNoStore) {
		t.Errorf("a datastore that isn't there gave %v", err)
	}
	if _, err := f.service.Contents(t.Context(), connection.ID, "../version"); !errors.Is(err, pbs.ErrNoStore) {
		t.Errorf("a name that is a path gave %v", err)
	}
	// An older server has no namespaces: only the top is read.
	f.fake.Set(func(s *pbstest.Server) { s.Old = true })
	if contents, err = f.service.Contents(t.Context(), connection.ID, "tank"); err != nil || len(contents.Groups) != 5 || len(contents.Skipped) != 0 {
		t.Errorf("an older server gave %d groups, %v", len(contents.Groups), err)
	}
	if f.fake.Changes != 0 {
		t.Errorf("the server was asked to change something %d times", f.fake.Changes)
	}
}
