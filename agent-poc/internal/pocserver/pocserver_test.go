package pocserver

import (
	"bytes"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/agent-poc/internal/ops"
	"github.com/ibracorp/ibramenu/agent-poc/internal/trust"
)

type world struct {
	t   *testing.T
	srv *Server
	url string
	pin string
}

func start(t *testing.T) *world {
	t.Helper()
	srv, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv.PollWait = 200 * time.Millisecond
	key, _ := trust.NewKey()
	cert, _ := trust.Certificate(key, "ibramenu")
	ts := httptest.NewUnstartedServer(srv.AgentHandler())
	ts.TLS = trust.ServerConfig(cert)
	ts.StartTLS()
	t.Cleanup(ts.Close)
	pin, _ := trust.Pin(key.Public())
	return &world{t: t, srv: srv, url: ts.URL, pin: pin}
}

// client makes an agent with a new key of its own.
func (w *world) client() *http.Client {
	key, _ := trust.NewKey()
	return w.clientWith(key, w.pin)
}

func (w *world) clientWith(key ed25519.PrivateKey, pin string) *http.Client {
	cert, _ := trust.Certificate(key, "agent")
	return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: trust.ClientConfig(cert, pin)}}
}

func (w *world) post(c *http.Client, path string, in any) (int, map[string]any) {
	w.t.Helper()
	body, _ := json.Marshal(in)
	resp, err := c.Post(w.url+path, "application/json", bytes.NewReader(body))
	if err != nil {
		w.t.Fatalf("%s: %v", path, err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (w *world) enrol(c *http.Client) string {
	w.t.Helper()
	code, _ := w.srv.NewCode()
	status, out := w.post(c, "/agent/v1/enrol", map[string]string{"code": code, "name": "host"})
	if status != http.StatusOK {
		w.t.Fatalf("enrol: %d %v", status, out)
	}
	return out["id"].(string)
}

func TestCodeWorksOnce(t *testing.T) {
	w := start(t)
	code, _ := w.srv.NewCode()
	if status, _ := w.post(w.client(), "/agent/v1/enrol", map[string]string{"code": code}); status != http.StatusOK {
		t.Fatalf("first use: %d", status)
	}
	if status, _ := w.post(w.client(), "/agent/v1/enrol", map[string]string{"code": code}); status != http.StatusForbidden {
		t.Errorf("second use of the code: got %d, want 403", status)
	}
}

func TestExpiredAndWrongCodes(t *testing.T) {
	w := start(t)
	w.srv.CodeTTL = -time.Second
	code, _ := w.srv.NewCode()
	if status, _ := w.post(w.client(), "/agent/v1/enrol", map[string]string{"code": code}); status != http.StatusForbidden {
		t.Errorf("expired code: got %d, want 403", status)
	}
	if status, _ := w.post(w.client(), "/agent/v1/enrol", map[string]string{"code": ""}); status != http.StatusForbidden {
		t.Errorf("empty code: got %d, want 403", status)
	}
}

func TestGuessingIsSlowedDown(t *testing.T) {
	w := start(t)
	c := w.client()
	last := 0
	for i := 0; i < 12; i++ {
		last, _ = w.post(c, "/agent/v1/enrol", map[string]string{"code": "GUESS"})
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("after 12 wrong codes: got %d, want 429", last)
	}
}

func TestOnlyEnrolledKeysAreServed(t *testing.T) {
	w := start(t)
	stranger := w.client()
	if status, _ := w.post(stranger, "/agent/v1/poll", map[string]string{}); status != http.StatusUnauthorized {
		t.Errorf("poll with an unknown key: got %d, want 401", status)
	}
	resp, err := stranger.Get(w.url + "/agent/v1/release/1.0.0/binary")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("download with an unknown key: got %d, want 401", resp.StatusCode)
	}
	// A client without any key is refused too, also when it has a code.
	bare := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	code, _ := w.srv.NewCode()
	for path, body := range map[string]string{"/agent/v1/poll": "{}", "/agent/v1/enrol": `{"code":"` + code + `"}`} {
		resp, err := bare.Post(w.url+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s without a key: got %d, want 401", path, resp.StatusCode)
		}
	}
}

func TestRevokedAgentIsRefused(t *testing.T) {
	w := start(t)
	c := w.client()
	id := w.enrol(c)
	if status, _ := w.post(c, "/agent/v1/poll", map[string]string{}); status != http.StatusNoContent {
		t.Fatalf("poll before revoking: %d", status)
	}
	w.srv.Submit(id, ops.Request{Op: "system.info"})
	w.srv.Revoke(id)
	if status, _ := w.post(c, "/agent/v1/poll", map[string]string{}); status != http.StatusForbidden {
		t.Errorf("poll after revoking: got %d, want 403", status)
	}
	// The same key cannot come back with a new code either.
	code, _ := w.srv.NewCode()
	if status, _ := w.post(c, "/agent/v1/enrol", map[string]string{"code": code}); status != http.StatusConflict {
		t.Errorf("enrol again with a revoked key: got %d, want 409", status)
	}
}

func TestAgentsCannotTouchEachOthersWork(t *testing.T) {
	w := start(t)
	a, b := w.client(), w.client()
	idA := w.enrol(a)
	w.enrol(b)
	job, _ := w.srv.Submit(idA, ops.Request{Op: "system.info"})

	if status, _ := w.post(b, "/agent/v1/poll", map[string]string{}); status != http.StatusNoContent {
		t.Errorf("agent B was handed agent A's request: %d", status)
	}
	status, out := w.post(a, "/agent/v1/poll", map[string]string{})
	if status != http.StatusOK || out["id"] != job {
		t.Fatalf("agent A did not get its request: %d %v", status, out)
	}
	answer := map[string]any{"id": job, "result": ops.Result{OK: true}}
	if status, _ := w.post(b, "/agent/v1/result", answer); status != http.StatusNotFound {
		t.Errorf("agent B answered agent A's request: %d", status)
	}
	if status, _ := w.post(a, "/agent/v1/result", answer); status != http.StatusNoContent {
		t.Errorf("agent A's answer: %d", status)
	}
	// A request is handed out once.
	if status, _ := w.post(a, "/agent/v1/poll", map[string]string{}); status != http.StatusNoContent {
		t.Errorf("the request was handed out twice: %d", status)
	}
}

// Someone between the agent and the server, with a key of their own, must
// not see the enrolment code.
func TestAgentSendsNothingToAnImpostor(t *testing.T) {
	w := start(t)
	impostorKey, _ := trust.NewKey()
	cert, _ := trust.Certificate(impostorKey, "ibramenu")
	var reached atomic.Bool
	impostor := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Store(true) }))
	impostor.TLS = trust.ServerConfig(cert)
	impostor.StartTLS()
	defer impostor.Close()

	code, _ := w.srv.NewCode()
	body, _ := json.Marshal(map[string]string{"code": code})
	resp, err := w.client().Post(impostor.URL+"/agent/v1/enrol", "application/json", bytes.NewReader(body))
	if err == nil {
		resp.Body.Close()
		t.Fatal("the agent talked to a server with the wrong key")
	}
	if !strings.Contains(err.Error(), "pinned fingerprint") {
		t.Errorf("unexpected error: %v", err)
	}
	if reached.Load() {
		t.Error("the impostor received the request")
	}
	// The code is still good for the real server.
	if status, _ := w.post(w.client(), "/agent/v1/enrol", map[string]string{"code": code}); status != http.StatusOK {
		t.Errorf("the code no longer works on the real server: %d", status)
	}
}

func TestStateSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	first, _ := Open(dir)
	code, _ := first.NewCode()
	first.mu.Lock()
	first.st.Agents["A1"] = &Agent{ID: "A1", Pin: "sha256//x"}
	first.save()
	first.mu.Unlock()
	job, _ := first.Submit("A1", ops.Request{Op: "updates.list"})

	second, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if second.st.Jobs[job] == nil || second.st.Jobs[job].State != Queued {
		t.Error("a queued request was lost in the restart")
	}
	if _, ok := second.st.Codes[hashCode(code)]; !ok {
		t.Error("an unused code was lost in the restart")
	}
	if bytes.Contains(mustRead(t, second.path), []byte(code)) {
		t.Error("the code itself is in the state file, not only its hash")
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
