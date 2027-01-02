// Package link is the half of the agent that talks to the IBRAMENU server.
// It runs without root rights. It holds the agent's key, calls the server,
// and passes each request on to the root half, which decides.
//
// The agent always calls the server, so a managed host opens no port.
package link

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/trust"
)

// The longest request the server may send, in bytes.
const maxRequest = 64 << 10

// CheckServer reports whether text is a usable address of a server's agent
// port, and returns it without a slash at the end.
func CheckServer(text string) (string, error) {
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		strings.Trim(u.Path, "/") != "" {
		return "", fmt.Errorf("the server's address must look like https://ibramenu.example:8443")
	}
	return "https://" + u.Host, nil
}

func client(key ed25519.PrivateKey, serverPin string, timeout time.Duration) (*http.Client, error) {
	if !trust.ValidPin(serverPin) {
		return nil, errors.New("the fingerprint of the server's key must look like sha256//…=")
	}
	cert, err := trust.Certificate(key, "ibramenu-agent")
	if err != nil {
		return nil, err
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			TLSClientConfig: trust.ClientConfig(cert, serverPin),
			// The server's address is the one that was typed on this host.
			// A proxy named in the environment is not used.
			Proxy: nil,
		},
		// The server has no reason to send the agent elsewhere.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

// Enrol presents a single-use code to the server, which then remembers this
// host's key. The server's key is checked before the code is sent.
func Enrol(ctx context.Context, server, serverPin, code, name string, key ed25519.PrivateKey) error {
	c, err := client(key, serverPin, 30*time.Second)
	if err != nil {
		return err
	}
	defer c.CloseIdleConnections()
	body, _ := json.Marshal(map[string]string{"code": code, "name": name})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/agent/v1/enrol", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach the server: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var out struct{ Error string }
		json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&out)
		if out.Error == "" {
			out.Error = resp.Status
		}
		return fmt.Errorf("the server refused: %s", out.Error)
	}
	return nil
}

// Download fetches a file from the server's agent port, such as the agent
// program. The server's key is checked like for every other call.
func Download(ctx context.Context, server, serverPin string, key ed25519.PrivateKey, path string, max int64) ([]byte, error) {
	c, err := client(key, serverPin, 5*time.Minute)
	if err != nil {
		return nil, err
	}
	defer c.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach the server: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the server answered %s", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > max {
		return nil, errors.New("the file is too large")
	}
	return raw, nil
}

// Reach reports whether an IBRAMENU server that holds the pinned key
// answers at this address. Nothing is sent but a request for the installer.
func Reach(ctx context.Context, server, serverPin string, key ed25519.PrivateKey) error {
	if _, err := Download(ctx, server, serverPin, key, "/agent/v1/install.sh", 1<<20); err != nil {
		return fmt.Errorf("IBRAMENU didn't answer at %s with the key that this host trusts: %w", server, err)
	}
	return nil
}

// Link calls the server for work.
type Link struct {
	Server    string // such as https://ibramenu.example:8443
	ServerPin string
	Key       ed25519.PrivateKey
	Version   string
	// Ask passes a request to the root half and returns its answer.
	Ask func(ops.Request) ops.Result
	// Logf reports what happens. It may be nil.
	Logf func(format string, a ...any)
	// Before is called with a request before it goes to the root half. If
	// it returns an answer, that answer is sent and the root half is not
	// asked. It may be nil.
	Before func(context.Context, ops.Request) *ops.Result
	// Connected is called after each call that the server answered. It may be nil.
	Connected func()

	// Machine tells this running agent from any other. Empty means a new
	// random value, which is what the agent uses. Tests set it.
	Machine string

	// Waits between attempts. Zero means the normal values.
	MinWait, MaxWait time.Duration
}

type answer struct {
	ID     string     `json:"id"`
	Result ops.Result `json:"result"`
}

type hello struct {
	Version string     `json:"version"`
	Limits  ops.Limits `json:"limits"`
	// Note says how the agent's last update of itself went, if it went wrong.
	Note string `json:"note,omitempty"`
	// PolicyProblem says why the host's policy file can't be used.
	PolicyProblem string `json:"policyProblem,omitempty"`
	// Running names the changes that this agent took from the server and
	// has not delivered an answer for yet: those it is working on, and
	// those whose answer waits to be sent. It is always sent, also when it
	// is empty, so the server can end a change that it handed out and that
	// this agent knows nothing about: the hand-over was lost, or the agent
	// was restarted while it worked.
	Running []string `json:"running"`
	// Machine is made up anew each time this half of the agent starts, so
	// no two running agents share one. The server tells by it when two
	// machines call with the same key, such as a guest and its clone.
	Machine string `json:"machine,omitempty"`
}

// active keeps the names of the changes that were taken and not yet answered.
type active struct {
	mu  sync.Mutex
	ids []string
}

func (a *active) add(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ids = append(a.ids, id)
}

func (a *active) remove(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ids = slices.DeleteFunc(a.ids, func(have string) bool { return have == id })
}

func (a *active) list() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string{}, a.ids...)
}

// Run calls the server until ctx ends.
func (l *Link) Run(ctx context.Context) error {
	// The server holds a call open for up to 25 seconds while it has no work.
	c, err := client(l.Key, l.ServerPin, 90*time.Second)
	if err != nil {
		return err
	}
	defer c.CloseIdleConnections()
	logf := l.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	minWait, maxWait := l.MinWait, l.MaxWait
	if minWait == 0 {
		minWait = time.Second
	}
	if maxWait == 0 {
		maxWait = 5 * time.Minute
	}
	wait := minWait
	// pause waits a little longer after each failure in a row.
	pause := func(why string) bool {
		logf("link: %s, trying again in %s", why, wait)
		select {
		case <-ctx.Done():
			return false
		case <-time.After(wait):
		}
		if wait *= 2; wait > maxWait {
			wait = maxWait
		}
		return true
	}
	postCtx := func(ctx context.Context, path string, in any) (*http.Response, error) {
		body, _ := json.Marshal(in)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.Server+path, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		return c.Do(req)
	}
	post := func(path string, in any) (*http.Response, error) { return postCtx(ctx, path, in) }

	var pending []answer
	connected := false
	var running active
	machine := l.Machine
	if machine == "" {
		machine = rand.Text()
	}
	// A change can take long, such as installing updates. It runs beside
	// the calls, so that the server keeps seeing this host meanwhile.
	changed := make(chan answer, 16)
	kick := make(chan struct{}, 1)
	for ctx.Err() == nil {
		for more := true; more; {
			select {
			case done := <-changed:
				pending = append(pending, done)
			default:
				more = false
			}
		}
		// Answers that could not be delivered are sent first.
		for len(pending) > 0 {
			resp, err := post("/agent/v1/result", pending[0])
			if err != nil {
				break
			}
			io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
			resp.Body.Close()
			if resp.StatusCode >= 500 {
				break
			}
			// Delivered, or the server no longer wants it.
			running.remove(pending[0].ID)
			pending = pending[1:]
		}
		if len(pending) > 0 {
			connected = false
			if !pause("cannot reach the server") {
				break
			}
			continue
		}

		// What this host allows is read again for every call, so a change
		// to the policy file shows up without a restart.
		in := hello{Version: l.Version, Running: running.list(), Machine: machine}
		if info := l.Ask(ops.Request{Op: ops.AgentInfo}); info.OK {
			var facts ops.AgentFacts
			if json.Unmarshal(info.Data, &facts) == nil {
				in.Limits = facts.Limits
				in.Note = facts.Note
				in.PolicyProblem = facts.PolicyProblem
			}
		}
		// The wait for work ends early when a change has finished.
		pollCtx, endPoll := context.WithCancel(ctx)
		go func() {
			select {
			case <-kick:
				endPoll()
			case <-pollCtx.Done():
			}
		}()
		// The first call of a version on trial asks for an answer at once,
		// so that it soon knows whether the server accepts it.
		path := "/agent/v1/poll"
		if l.Connected != nil && !connected {
			path += "?wait=0"
		}
		resp, err := postCtx(pollCtx, path, in)
		var body []byte
		if err == nil {
			body, err = io.ReadAll(io.LimitReader(resp.Body, maxRequest))
			resp.Body.Close()
		}
		ended := pollCtx.Err() != nil
		endPoll()
		if err != nil && ended && ctx.Err() == nil {
			continue // a change has finished, and its answer goes first
		}
		if err != nil {
			connected = false
			if ctx.Err() != nil || !pause("cannot reach the server at "+l.Server+" ("+brief(err)+")") {
				break
			}
			continue
		}
		switch resp.StatusCode {
		case http.StatusNoContent:
		case http.StatusOK:
			var job struct {
				ID      string      `json:"id"`
				Request ops.Request `json:"request"`
			}
			if json.Unmarshal(body, &job) != nil || job.ID == "" {
				if !pause("the server sent something unreadable") {
					return nil
				}
				continue
			}
			if ops.Changes(job.Request.Op) {
				running.add(job.ID)
				go func() {
					changed <- answer{ID: job.ID, Result: l.ask(ctx, job.Request)}
					select {
					case kick <- struct{}{}:
					default:
					}
				}()
			} else {
				pending = append(pending, answer{ID: job.ID, Result: l.ask(ctx, job.Request)})
			}
		default:
			connected = false
			if !pause(fmt.Sprintf("the server does not accept this host (%s)", resp.Status)) {
				return nil
			}
			continue
		}
		if l.Connected != nil {
			l.Connected()
		}
		if !connected {
			logf("link: connected to %s", l.Server)
			connected = true
		}
		wait = minWait
	}
	return nil
}

// ask passes a request to the root half, after Before had its say.
func (l *Link) ask(ctx context.Context, req ops.Request) ops.Result {
	if l.Before != nil {
		if result := l.Before(ctx, req); result != nil {
			return *result
		}
	}
	return l.Ask(req)
}

// brief is an error in few words, for the log.
func brief(err error) string {
	text := err.Error()
	// Go puts the whole request in front: Post "https://…": what went wrong.
	if i := strings.LastIndex(text, "\": "); i >= 0 {
		text = text[i+3:]
	}
	if len(text) > 200 {
		text = text[:200]
	}
	return text
}
