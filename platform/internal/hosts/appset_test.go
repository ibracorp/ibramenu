package hosts

import (
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
)

// setToEnd moves a server's app set along until it has ended.
func (st *site) setToEnd(id int64) AppSet {
	st.t.Helper()
	for range 3000 {
		st.s.AdvanceAppSets(st.t.Context())
		set, err := st.s.AppSetByID(st.t.Context(), id)
		if err != nil {
			st.t.Fatal(err)
		}
		if set.Ended() {
			return set
		}
		time.Sleep(5 * time.Millisecond)
	}
	st.t.Fatal("the app set did not end")
	return AppSet{}
}

func setStates(set AppSet) string {
	var out []string
	for _, item := range set.Items {
		out = append(out, item.App+"="+item.State)
	}
	return set.State + ": " + strings.Join(out, " ")
}

func TestBundles(t *testing.T) {
	list := Bundles()
	if len(list) < 2 {
		t.Fatalf("%d bundles", len(list))
	}
	for _, bundle := range list {
		if bundle.Name == "" || bundle.Summary == "" || len(bundle.Apps) < 2 {
			t.Errorf("%+v", bundle)
		}
		chosen := []SetApp{}
		for _, id := range bundle.Apps {
			chosen = append(chosen, SetApp{ID: id})
		}
		// Every app of a bundle can be installed in one go.
		if _, err := CheckAppSet(chosen); err != nil {
			t.Errorf("%s: %v", bundle.ID, err)
		}
	}
}

func TestCheckAppSet(t *testing.T) {
	for _, tt := range []struct {
		apps []SetApp
		want string
	}{
		{nil, ErrSetApps.Text},
		{[]SetApp{{ID: "sonarr"}, {ID: "sonarr"}}, ErrSetApps.Text},
		{[]SetApp{{ID: "nothing"}}, errApp.Text},
		{[]SetApp{{ID: "sonarr", Recipe: "sha256:old"}}, errRecipe.Text},
		{[]SetApp{{ID: "unpackerr"}}, "Unpackerr needs settings that only you can enter, so it can't be installed together with others. Install it on its own."},
	} {
		if _, err := CheckAppSet(tt.apps); err == nil || err.Error() != tt.want || !ForPerson(err) {
			t.Errorf("%v: got %v, want %q", tt.apps, err, tt.want)
		}
	}
	sonarr, _ := catalogueApp("sonarr")
	items, err := CheckAppSet([]SetApp{{ID: "sonarr", Recipe: sonarr.Recipe}, {ID: "radarr"}})
	if err != nil || len(items) != 2 || items[0].Name != "Sonarr" || items[1].App != "radarr" || items[1].State != "waiting" {
		t.Errorf("%+v %v", items, err)
	}
}

func TestInstallSeveralApps(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	host, ran, _ := appHost(t, st, policy.Policy{System: "read-only", Services: "off", Docker: "manage"})

	// Dozzle needs access to Docker, which this server doesn't allow. The
	// apps before and after it are installed all the same.
	set, err := st.s.StartAppSet(ctx, host.ID, "ada", []SetApp{{ID: "sonarr"}, {ID: "dozzle"}, {ID: "radarr"}})
	if err != nil || set.State != "running" || len(set.Items) != 3 || set.HostName != "media" {
		t.Fatalf("%+v %v", set, err)
	}
	if _, err := st.s.StartAppSet(ctx, host.ID, "ada", []SetApp{{ID: "lidarr"}}); err != ErrSetRunning {
		t.Errorf("a second set at the same time: %v", err)
	}
	set = st.setToEnd(set.ID)
	if got := setStates(set); got != "partly: sonarr=ok dozzle=failed radarr=ok" {
		t.Fatalf("the set is %s: %+v", got, set)
	}
	if set.Detail != "Installed 2 of 3 apps. Not installed: Dozzle. Each one below says why." || !strings.Contains(set.Items[1].Detail, "app_access") {
		t.Errorf("the set says %q, and of Dozzle %q", set.Detail, set.Items[1].Detail)
	}
	// What the server's checks warned about stays with the app.
	if !strings.Contains(set.Items[0].Detail, "doesn't exist yet") {
		t.Errorf("Sonarr's note is %q", set.Items[0].Detail)
	}
	view, err := st.s.Apps(ctx, host.ID)
	if err != nil || len(view.Apps) != 2 {
		t.Fatalf("%v %+v", err, view.Apps)
	}
	if lines := strings.Join(ran.changes(), "\n"); !strings.Contains(lines, "sonarr") || !strings.Contains(lines, "radarr") || strings.Contains(lines, "dozzle") {
		t.Errorf("docker was asked:\n%s", lines)
	}
	latest, err := st.s.LatestAppSet(ctx, host.ID)
	if err != nil || latest == nil || latest.ID != set.ID {
		t.Errorf("%+v %v", latest, err)
	}
	if lines := strings.Join(st.auditLines(), "\n"); !strings.Contains(lines, "ada | install several apps | media: Sonarr, Dozzle, Radarr | asked") ||
		!strings.Contains(lines, "ada | install several apps | media | partly: Installed 2 of 3 apps.") {
		t.Errorf("the audit log:\n%s", lines)
	}

	// An app that is already there says so, and nothing else is touched.
	set, err = st.s.StartAppSet(ctx, host.ID, "ada", []SetApp{{ID: "sonarr"}})
	if err != nil {
		t.Fatal(err)
	}
	if set = st.setToEnd(set.ID); setStates(set) != "failed: sonarr=failed" || set.Detail != "No app was installed. Each app below says why." {
		t.Errorf("%s: %+v", setStates(set), set)
	}

	// Stopping leaves the apps that have not had their turn.
	set, err = st.s.StartAppSet(ctx, host.ID, "ada", []SetApp{{ID: "lidarr"}, {ID: "prowlarr"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.s.StopAppSet(ctx, host.ID+1, set.ID, "ada"); err != ErrNotFound {
		t.Errorf("stopping another server's set: %v", err)
	}
	if err := st.s.StopAppSet(ctx, host.ID, set.ID, "ada"); err != nil {
		t.Fatal(err)
	}
	if set = st.setToEnd(set.ID); setStates(set) != "stopped: lidarr=skipped prowlarr=skipped" || !strings.HasPrefix(set.Detail, "Stopped by you. Installed 0 of 2 apps.") {
		t.Errorf("%s: %+v", setStates(set), set)
	}
	if err := st.s.StopAppSet(ctx, host.ID, set.ID, "ada"); err != ErrSetEnded {
		t.Errorf("stopping a set that ended: %v", err)
	}
}

func TestAppSetNeedsAServerThatAllowsIt(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	host, _, _ := appHost(t, st, policy.Policy{System: "read-only", Services: "off", Docker: "read-only"})
	if _, err := st.s.StartAppSet(ctx, host.ID, "ada", []SetApp{{ID: "sonarr"}}); err != (NotAllowed{"docker"}) {
		t.Errorf("on a server with read-only Docker: %v", err)
	}
	if _, err := st.s.StartAppSet(ctx, host.ID+5, "ada", []SetApp{{ID: "sonarr"}}); err != ErrNotFound {
		t.Errorf("on a server that isn't there: %v", err)
	}
	if id, err := st.s.HostByCode(ctx, "NOSUCHCODE"); err != nil || id != 0 {
		t.Errorf("%d %v", id, err)
	}
	if online, err := st.s.Online(ctx, host.ID); err != nil || !online {
		t.Errorf("%v %v", online, err)
	}
}
