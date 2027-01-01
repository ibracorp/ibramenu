package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/demo"
)

// A demo works like IBRAMENU, with made-up servers, and leaves the data
// folder of an installation alone.
func TestDemo(t *testing.T) {
	// The data folder of an installation on the same computer, and the
	// folder for temporary files.
	installed, temporary := t.TempDir(), t.TempDir()
	t.Setenv("IBRAMENU_DATA_DIR", installed)
	t.Setenv("IBRAMENU_KEY_FILE", "")
	t.Setenv("IBRAMENU_AGENT_DIR", "")
	t.Setenv("IBRAMENU_AGENT_LISTEN", "")
	t.Setenv("TMPDIR", temporary)
	// A free port below the ones that the system hands out by itself. The
	// demo's stand-in servers start first and ask the system for a port
	// each: one of them could otherwise get the port that was found free
	// here a moment ago, and the web interface would find it taken.
	address := ""
	for try := 0; address == ""; try++ {
		candidate := net.JoinHostPort("127.0.0.1", strconv.Itoa(20000+rand.IntN(10000)))
		free, err := net.Listen("tcp", candidate)
		if err == nil {
			free.Close()
			address = candidate
		} else if try > 50 {
			t.Fatal(err)
		}
	}
	t.Setenv("IBRAMENU_LISTEN", address)

	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- run(ctx, []string{"demo"}) }()
	defer func() {
		stop()
		select {
		case err := <-stopped:
			if err != nil {
				t.Errorf("the demo stopped with: %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("the demo didn't stop")
		}
		// Nothing was written where an installation keeps its data, and
		// the demo's own folder is gone.
		for _, folder := range []string{installed, temporary} {
			if entries, _ := os.ReadDir(folder); len(entries) > 0 {
				t.Errorf("%s holds %s after the demo", folder, entries[0].Name())
			}
		}
	}()

	jar, _ := cookiejar.New(nil)
	// The demo makes its own certificate, like an installation, in its own folder.
	client := &http.Client{Jar: jar, Timeout: 30 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	call := func(method, path, body string) (int, string) {
		t.Helper()
		request, _ := http.NewRequest(method, "https://"+address+"/api/v1"+path, strings.NewReader(body))
		if body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		raw, _ := io.ReadAll(response.Body)
		return response.StatusCode, string(bytes.TrimSpace(raw))
	}
	// Starting takes a moment: the servers connect and a first check runs.
	for end := time.Now().Add(60 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		select {
		case err := <-stopped:
			t.Fatalf("the demo didn't start: %v", err)
		default:
		}
		if connection, err := net.Dial("tcp", address); err == nil {
			connection.Close()
			break
		}
		if time.Now().After(end) {
			t.Fatal("the demo didn't start in time")
		}
	}
	// until asks again until the answer holds a text.
	until := func(path, want string) string {
		t.Helper()
		for end := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			if _, answer := call("GET", path, ""); strings.Contains(answer, want) {
				return answer
			} else if time.Now().After(end) {
				t.Fatalf("%s never held %s: %s", path, want, answer)
			}
		}
	}

	if _, answer := call("GET", "/session", ""); !strings.Contains(answer, `"demo":{"name":"demo","password":"ibramenu-demo"}`) || !strings.Contains(answer, "signed-out") {
		t.Fatalf("the session of a visitor: %s", answer)
	}
	if code, answer := call("POST", "/session", fmt.Sprintf(`{"name":%q,"password":%q}`, demo.Name, demo.Password)); code != 200 || !strings.Contains(answer, `"demo"`) {
		t.Fatalf("sign in: %d %s", code, answer)
	}

	// The made-up servers are there, and the stand-in's own address is not shown.
	if _, answer := call("GET", "/proxmox", ""); !strings.Contains(answer, "https://pve.example.com:8006") || strings.Contains(answer, "127.0.0.1") {
		t.Errorf("the Proxmox connection: %s", answer)
	}
	if _, answer := call("GET", "/proxmox/1/inventory", ""); !strings.Contains(answer, `"home-assistant"`) || !strings.Contains(answer, `"pve2"`) {
		t.Errorf("the inventory: %s", answer)
	}
	if _, answer := call("GET", "/backup-servers", ""); !strings.Contains(answer, "https://pbs.example.com:8007") || strings.Contains(answer, "127.0.0.1") {
		t.Errorf("the backup server: %s", answer)
	}
	if _, answer := call("GET", "/backup-servers/1/overview", ""); !strings.Contains(answer, `"name":"tank"`) || !strings.Contains(answer, "1 backup failed in the last 24 hours.") {
		t.Errorf("the backup server's overview: %s", answer)
	}
	if _, answer := call("GET", "/backup-servers/1/datastores/tank/backups", ""); !strings.Contains(answer, `"note":"home-assistant"`) || !strings.Contains(answer, `"verify":"failed"`) {
		t.Errorf("the backup server's backups: %s", answer)
	}
	// A made-up week of usage, so that the graphs have a shape from the start.
	for _, path := range []string{"/proxmox/1/usage?hours=168", "/proxmox/1/usage?hours=168&show=storage", "/hosts/1/usage?hours=168"} {
		var week struct {
			Series []struct{ Points [][]any }
		}
		if _, answer := call("GET", path, ""); json.Unmarshal([]byte(answer), &week) != nil || len(week.Series) == 0 || len(week.Series[0].Points) < 7*48 {
			t.Errorf("%s doesn't hold a week: %.300s", path, answer)
		}
	}
	_, list := call("GET", "/hosts", "")
	var servers struct {
		Hosts []struct {
			Name      string
			Connected bool
			Guest     *struct{ ID int }
		}
	}
	if err := json.Unmarshal([]byte(list), &servers); err != nil || len(servers.Hosts) != 3 {
		t.Fatalf("the Linux servers: %v %s", err, list)
	}
	for _, server := range servers.Hosts {
		if !server.Connected || server.Guest == nil {
			t.Errorf("%s: connected %v, guest %v", server.Name, server.Connected, server.Guest)
		}
	}
	if _, answer := call("GET", "/hosts/2/apps", ""); !strings.Contains(answer, `"id":"jellyfin","state":"installed"`) || !strings.Contains(answer, `"id":"tautulli","state":"version-2"`) {
		t.Errorf("the apps of media: %s", answer)
	}
	if _, answer := call("GET", "/hosts/1/docker/image-updates", ""); !strings.Contains(answer, `"state":"update"`) {
		t.Errorf("the image updates of web: %s", answer)
	}
	until("/schedules", `"state":"attention"`)

	// Nothing real can come in.
	for _, refused := range [][3]string{
		{"POST", "/proxmox", `{"address":"192.0.2.1:8006","tokenId":"a@pve!b","secret":"c"}`},
		{"POST", "/proxmox/setup-command", `{}`},
		{"PUT", "/proxmox/1/setup-code", `{}`},
		{"DELETE", "/proxmox/1", ""},
		{"PUT", "/proxmox/1/action-token", `{}`},
		{"DELETE", "/proxmox/1/create-token", ""},
		{"POST", "/backup-servers", `{"address":"192.0.2.9","tokenId":"a@pbs!b","secret":"x"}`},
		{"DELETE", "/backup-servers/1", ""},
		{"POST", "/hosts/codes", ""},
		{"DELETE", "/hosts/1", ""},
		{"POST", "/hosts/1/agent/update", ""},
		{"POST", "/hosts/agent-updates", ""},
		{"POST", "/hosts/agent-updates/stop", ""},
		{"POST", "/account/password", `{}`},
		{"POST", "/alerts/channels", `{"kind":"discord","name":"x","url":"https://discord.com/api/webhooks/1/x"}`},
		{"POST", "/alerts/channels/1/test", ""},
		{"POST", "/account/two-factor/setup", `{}`},
		{"POST", "/create-runs", `{"connectionId":1,"spec":{},"setup":{"level":"manage","server":"https://192.0.2.9:8443"}}`},
		{"POST", "/create-runs", `not JSON`},
		{"POST", "/create-runs/1/address", `{"address":"192.0.2.9"}`},
	} {
		if code, answer := call(refused[0], refused[1], refused[2]); code != http.StatusForbidden || !strings.Contains(answer, "demo") {
			t.Errorf("%s %s: %d %s", refused[0], refused[1], code, answer)
		}
	}

	// What a person tries works: a guest starts, a failed service is
	// restarted, and an app is installed.
	if code, answer := call("POST", "/proxmox/1/guests/103/actions", `{"action":"start"}`); code != http.StatusAccepted {
		t.Fatalf("start a guest: %d %s", code, answer)
	}
	if code, answer := call("POST", "/hosts/2/services/smbd.service/restart", ""); code != http.StatusAccepted {
		t.Fatalf("restart a service: %d %s", code, answer)
	}
	_, catalogue := call("GET", "/catalogue", "")
	var known struct{ Apps []struct{ ID, Recipe string } }
	json.Unmarshal([]byte(catalogue), &known)
	recipe := ""
	for _, app := range known.Apps {
		if app.ID == "freshrss" {
			recipe = app.Recipe
		}
	}
	if code, answer := call("POST", "/hosts/1/apps/freshrss/plan", `{"mode":"install"}`); code != 200 || strings.Contains(answer, `"result":"stop"`) {
		t.Fatalf("plan an app: %d %s", code, answer)
	}
	if code, answer := call("POST", "/hosts/1/apps/freshrss/apply", fmt.Sprintf(`{"mode":"install","recipe":%q}`, recipe)); code != http.StatusAccepted {
		t.Fatalf("install an app: %d %s", code, answer)
	}
	until("/hosts/1/apps", `"id":"freshrss","state":"installed"`)
	until("/hosts/1/docker", `"name":"freshrss"`)
	until("/hosts/2/jobs", `"state":"ok"`)
	if _, answer := call("GET", "/hosts/2/services", ""); strings.Contains(answer, "failed") {
		t.Errorf("the services of media after the restart: %s", answer)
	}

	// A workflow runs against the stand-ins: dns can't be snapshotted in the
	// made-up Proxmox server, so it is backed up there, then checked. It asks for the password like an installation.
	if _, answer := call("GET", "/schedules", ""); !strings.Contains(answer, `"name":"Safe update night","kind":"workflow","enabled":false`) ||
		!strings.Contains(answer, `"name":"dns","canPatch":true,"guest":"dns (200)","noSnapshot":"Proxmox can't take snapshots of this container.`) ||
		!strings.Contains(answer, `"backupStorages":["backups"`) {
		t.Errorf("the demo's workflow: %s", answer)
	}
	flow := `{"name":"Snapshot dns","kind":"workflow","enabled":false,"days":[0],"time":"03:00","zone":"UTC","checks":["health"],"allServers":false,"servers":[3],"steps":["snapshot","check"],"keepSnapshots":1,"protect":"either","backupStorage":"backups"}`
	if code, answer := call("POST", "/schedules", flow); code != 200 || !strings.Contains(answer, `"id":4`) {
		t.Fatalf("add a workflow: %d %s", code, answer)
	}
	if code, answer := call("POST", "/schedules/4/run", `{}`); code != http.StatusForbidden {
		t.Errorf("run a workflow without the password: %d %s", code, answer)
	}
	if code, answer := call("POST", "/schedules/4/run", fmt.Sprintf(`{"password":%q}`, demo.Password)); code != http.StatusAccepted {
		t.Fatalf("run a workflow: %d %s", code, answer)
	}
	until("/schedules", `"scheduleName":"Snapshot dns","kind":"workflow","startedBy":"demo"`)
	until("/schedules", `"detail":"1 backup made."`)
	if _, answer := call("GET", "/proxmox/1/guests/200/snapshots", ""); !strings.Contains(answer, `"unavailable":"Proxmox can't take snapshots of this container.`) {
		t.Errorf("the snapshots of dns: %s", answer)
	}
	if _, answer := call("GET", "/proxmox/1/guests/200/backups", ""); !strings.Contains(answer, `"storage":"backups"`) {
		t.Errorf("the backups of dns: %s", answer)
	}
	inventory := until("/proxmox/1/inventory", `"id":103,"name":"windows-lab","kind":"vm","node":"pve1","status":"running"`)
	if strings.Contains(inventory, "127.0.0.1") {
		t.Errorf("the inventory shows the stand-in's address: %s", inventory)
	}
}
