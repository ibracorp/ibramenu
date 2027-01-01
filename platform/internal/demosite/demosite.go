// Package demosite runs a demo that strangers can open: a public demo.
//
// One demo is one account with made-up servers, so everyone who opens it
// sees what everyone else did. A public demo gives each visitor a demo of
// their own instead:
//
//   - A visitor asks for a demo with a button. The site then starts
//     "ibramenu demo" as a program of its own, which only this computer can
//     reach, and passes that visitor's requests on to it.
//   - A demo ends after a fixed time, or sooner when nobody uses it. Its
//     program is stopped and its folder is deleted.
//   - Only so many demos run at once. When all are taken, a visitor is told
//     when to come back.
//
// The site assumes that visitors are hostile. It limits how many demos and
// requests one address gets and how large a request is, and it stops a demo
// that uses more memory or disk than a demo needs.
package demosite

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// cookieName names the cookie that says which demo is the visitor's.
	cookieName = "ibramenu_demo"
	// EndsHeader tells a demo when it ends, in milliseconds since 1970, so
	// that its pages can say so. The site sets it on every request it passes
	// on, and never passes on what a visitor wrote there.
	EndsHeader = "X-Ibramenu-Demo-Ends"
	// PlaceEnv is set for a demo that the site started.
	PlaceEnv = "IBRAMENU_DEMO_PLACE"

	// maxBody is the largest request a visitor can send. The forms of
	// IBRAMENU send a few kilobytes, and a demo takes no uploads.
	maxBody = 256 << 10
	// A demo that grows past these is stopped. One in normal use takes
	// about 60 MB of memory and 2 MB of disk.
	maxMemory = 300 << 20
	maxDisk   = 64 << 20
)

// Options says how a public demo runs.
type Options struct {
	// Command starts one demo. It must listen where IBRAMENU_LISTEN says.
	Command []string
	// Places is how many demos run at once.
	Places int
	// PerAddress is how many of them one address can have.
	PerAddress int
	// Lifetime is how long a demo lasts, and Idle after how long without a
	// request it ends early.
	Lifetime, Idle time.Duration
	// Dir holds a folder for each demo. Empty means the folder for
	// temporary files.
	Dir string
	// InstallURL and CommunityURL are where the pages send people who want
	// IBRAMENU for themselves.
	InstallURL, CommunityURL string
}

// place is one visitor's demo.
type place struct {
	id      string
	address string // of the visitor who started it
	dir     string
	cmd     *exec.Cmd
	exited  chan struct{}
	proxy   http.Handler
	ends    time.Time

	mu   sync.Mutex
	seen time.Time
}

func (p *place) touch() {
	p.mu.Lock()
	p.seen = time.Now()
	p.mu.Unlock()
}

func (p *place) lastSeen() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen
}

// Site is a running public demo. It is an http.Handler.
type Site struct {
	options  Options
	requests *limiter // per address, every request
	starts   *limiter // per address, new demos

	mu       sync.Mutex
	places   map[string]*place
	starting map[string]int // demos that are being started, by address
	closed   bool
}

// New prepares a public demo. Run must be called for demos to end on time.
func New(options Options) (*Site, error) {
	if len(options.Command) == 0 {
		return nil, errors.New("a public demo needs the command that starts one demo")
	}
	if options.Places < 1 || options.PerAddress < 1 || options.Lifetime <= 0 || options.Idle <= 0 {
		return nil, errors.New("a public demo needs at least one place, and a time after which a demo ends")
	}
	if options.Dir == "" {
		options.Dir = os.TempDir()
	}
	return &Site{
		options: options,
		// A page of IBRAMENU asks for a handful of things at once and then
		// every few seconds. This leaves room for that and stops a flood.
		requests: newLimiter(20, 100),
		// Six new demos in a row, then one every two minutes.
		starts:   newLimiter(1.0/120, 6),
		places:   map[string]*place{},
		starting: map[string]int{},
	}, nil
}

// Run ends the demos whose time is up until ctx ends, then ends them all.
func (s *Site) Run(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			s.mu.Lock()
			s.closed = true
			all := make([]*place, 0, len(s.places))
			for _, p := range s.places {
				all = append(all, p)
			}
			s.places = map[string]*place{}
			s.mu.Unlock()
			for _, p := range all {
				p.end()
			}
			return
		case now := <-tick.C:
			s.requests.forget(now)
			s.starts.forget(now)
			for _, p := range s.due(now) {
				p.end()
			}
		}
	}
}

// due takes out and returns the demos that have to end.
func (s *Site) due(now time.Time) []*place {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*place
	for id, p := range s.places {
		why := ""
		select {
		case <-p.exited:
			why = "its program stopped"
		default:
		}
		switch {
		case why != "":
		case !now.Before(p.ends):
			why = "its time is up"
		case now.Sub(p.lastSeen()) > s.options.Idle:
			why = "nobody used it"
		case memoryOf(p.cmd.Process.Pid) > maxMemory:
			why = "it used too much memory"
		case folderSize(p.dir, maxDisk) > maxDisk:
			why = "it used too much disk"
		}
		if why != "" {
			slog.Info("a demo ends", "why", why, "running", len(s.places)-1)
			delete(s.places, id)
			out = append(out, p)
		}
	}
	return out
}

// end stops the demo's program and deletes its folder.
func (p *place) end() {
	p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.exited:
	case <-time.After(5 * time.Second):
		p.cmd.Process.Kill()
		<-p.exited
	}
	os.RemoveAll(p.dir)
}

// memoryOf returns the memory a program holds, or 0 where that can't be read.
func memoryOf(pid int) int64 {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/statm")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 2 {
		return 0
	}
	pages, _ := strconv.ParseInt(fields[1], 10, 64)
	return pages * int64(os.Getpagesize())
}

// folderSize adds up the files in a folder. It stops counting past limit.
func folderSize(dir string, limit int64) int64 {
	var total int64
	filepath.WalkDir(dir, func(_ string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		if info, err := entry.Info(); err == nil {
			total += info.Size()
		}
		if total > limit {
			return filepath.SkipAll
		}
		return nil
	})
	return total
}

// find returns the visitor's demo, if it still runs.
func (s *Site) find(r *http.Request) *place {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.places[c.Value]
}

func clientOf(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// visitorOf is what the limits count a request for. An IPv4 address counts
// for itself. One home or one rented server has a whole IPv6 network of
// addresses to call from (a /64), so those count as one visitor: otherwise
// a single machine could take every place and never run into a limit.
func visitorOf(r *http.Request) string {
	host := clientOf(r)
	address, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	address = address.Unmap().WithZone("")
	if address.Is4() {
		return address.String()
	}
	network, _ := address.Prefix(64)
	return network.String()
}

// fromAnotherSite reports whether a browser says that a page of another
// website sent this request. Browsers say so by themselves, and a page
// can't change it. A program that is not a browser says nothing, and gets
// no more from this than from the button.
func fromAnotherSite(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site != "same-origin" && site != "none"
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	from, err := url.Parse(origin)
	return err != nil || from.Host != r.Host
}

func (s *Site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if path == "/api/v1/health" {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}
	client := visitorOf(r)
	if !s.requests.allow(client, time.Now()) {
		w.Header().Set("Retry-After", "5")
		s.problem(w, r, http.StatusTooManyRequests, "Too many requests", "That was a lot of requests in a short time. Wait a few seconds, then try again.")
		return
	}
	if r.ContentLength > maxBody {
		s.problem(w, r, http.StatusRequestEntityTooLarge, "That's too large", "That's more than the demo accepts in one request.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)

	if p := s.find(r); p != nil {
		p.touch()
		p.proxy.ServeHTTP(w, r)
		return
	}
	_, had := r.Cookie(cookieName)
	switch {
	case path == "/demo/start" && r.Method == http.MethodPost && fromAnotherSite(r):
		// Another website could otherwise start demos in the name of its
		// own visitors, and take every place with people who never asked.
		s.problem(w, r, http.StatusForbidden, "That doesn't work from another website", "Open the start page here to begin a demo.")
	case path == "/demo/start" && r.Method == http.MethodPost:
		s.start(w, r, client)
	case path == "/robots.txt":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "User-agent: *\nDisallow: /api/\nDisallow: /demo/\n")
	case strings.HasPrefix(path, "/api/"):
		// A page of a demo that has ended is still open.
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "This demo has ended. Reload the page to start a new one."})
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		s.welcome(w, r, http.StatusOK, had == nil, "")
	default:
		s.problem(w, r, http.StatusMethodNotAllowed, "That doesn't work here", "Open the start page to begin a demo.")
	}
}

// start gives the visitor a demo of their own and sends them into it.
func (s *Site) start(w http.ResponseWriter, r *http.Request, client string) {
	s.mu.Lock()
	mine := s.starting[client]
	for _, p := range s.places {
		if p.address == client {
			mine++
		}
	}
	taken := len(s.places)
	for _, n := range s.starting {
		taken += n
	}
	refuse := ""
	switch {
	case s.closed:
		refuse = "The demo is restarting. Try again in a minute."
	case mine >= s.options.PerAddress:
		refuse = fmt.Sprintf("You already have %d demos open from this address. Carry on in one of them, or wait until one ends.", mine)
	case taken >= s.options.Places:
		// The welcome page says when a place comes free.
	case !s.starts.allow(client, time.Now()):
		refuse = "You've started several demos in a short time. Wait a couple of minutes, then try again."
	}
	if refuse != "" || taken >= s.options.Places {
		s.mu.Unlock()
		s.welcome(w, r, http.StatusServiceUnavailable, false, refuse)
		return
	}
	s.starting[client]++
	s.mu.Unlock()

	p, err := s.launch(client)

	s.mu.Lock()
	if s.starting[client]--; s.starting[client] <= 0 {
		delete(s.starting, client)
	}
	if err == nil && s.closed {
		err = errors.New("the public demo is stopping")
		go p.end()
	}
	if err == nil {
		s.places[p.id] = p
	}
	running := len(s.places)
	s.mu.Unlock()
	if err != nil {
		slog.Error("a demo didn't start", "error", err)
		s.welcome(w, r, http.StatusServiceUnavailable, false, "The demo didn't start. Try again in a minute.")
		return
	}
	slog.Info("a demo starts", "running", running, "of", s.options.Places)
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: p.id, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		MaxAge: int(s.options.Lifetime.Seconds()), Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// launch starts the program of one demo and waits until it answers.
func (s *Site) launch(client string) (*place, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(s.options.Dir, "ibramenu-public-demo-")
	if err != nil {
		return nil, err
	}
	// A port that is free now. Nothing else on this computer is expected to
	// take it in the moment before the demo does.
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	address := free.Addr().String()
	free.Close()

	cmd := exec.Command(s.options.Command[0], s.options.Command[1:]...)
	// The demo gets none of this program's settings: only its own.
	cmd.Env = []string{
		"TMPDIR=" + dir,
		"IBRAMENU_LISTEN=" + address,
		// The site is the only caller, on this computer. What encrypts the
		// visitor's connection sits in front of the site.
		"IBRAMENU_HTTPS=off",
		"IBRAMENU_UPDATE_CHECK=off",
		"IBRAMENU_TRUSTED_PROXIES=127.0.0.1",
		PlaceEnv + "=1",
		// Go gives memory back before this, and one demo can't keep every
		// processor busy.
		"GOMEMLIMIT=200MiB",
		"GOMAXPROCS=2",
	}
	cmd.Dir = dir
	// What a demo logs is not kept: a visitor decides how much that is.
	// The end of it is shown when a demo doesn't start.
	output := &tail{max: 2 << 10}
	cmd.Stdout, cmd.Stderr = output, output
	if err := cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	target, _ := url.Parse("http://" + address)
	p := &place{id: hex.EncodeToString(raw), address: client, dir: dir, cmd: cmd, exited: make(chan struct{}),
		ends: time.Now().Add(s.options.Lifetime), seen: time.Now()}
	go func() {
		cmd.Wait()
		close(p.exited)
	}()
	ends := strconv.FormatInt(p.ends.UnixMilli(), 10)
	p.proxy = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			// The demo believes these from the site, so they are written
			// by the site: who the visitor is, and when the demo ends.
			for _, name := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Real-Ip", "Forwarded", "Via"} {
				pr.Out.Header.Del(name)
			}
			pr.Out.Header.Set("X-Forwarded-For", clientOf(pr.In))
			pr.Out.Header.Set(EndsHeader, ends)
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "This demo isn't responding. Reload the page to start a new one."})
		},
	}

	// The demo answers once its made-up servers are connected.
	client2 := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(45 * time.Second)
	for {
		response, err := client2.Get("http://" + address + "/api/v1/health")
		if err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return p, nil
			}
		}
		select {
		case <-p.exited:
			os.RemoveAll(dir)
			return nil, fmt.Errorf("the demo's program stopped: %s", output.String())
		case <-time.After(100 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			p.end()
			return nil, fmt.Errorf("the demo didn't answer in time: %s", output.String())
		}
	}
}

// tail keeps the end of what was written to it.
type tail struct {
	mu   sync.Mutex
	max  int
	kept []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.kept = append(t.kept, p...)
	if extra := len(t.kept) - t.max; extra > 0 {
		t.kept = t.kept[extra:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.kept))
}

func writeJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(value)
}

// problem answers a request that the site itself turns down.
func (s *Site) problem(w http.ResponseWriter, r *http.Request, code int, heading, text string) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeJSON(w, code, map[string]string{"error": text})
		return
	}
	s.page(w, r, code, pageData{Heading: heading, Note: text})
}

// state says how many demos run and when the next one ends.
func (s *Site) state(now time.Time) (taken int, next time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	taken = len(s.places)
	for _, n := range s.starting {
		taken += n
	}
	for _, p := range s.places {
		if left := p.ends.Sub(now); next == 0 || left < next {
			next = left
		}
	}
	return taken, next
}

// welcome is the page a visitor without a demo sees.
func (s *Site) welcome(w http.ResponseWriter, r *http.Request, code int, ended bool, note string) {
	taken, next := s.state(time.Now())
	data := pageData{Heading: "Try IBRAMENU", Start: true, Minutes: int(s.options.Lifetime.Minutes()), Note: note}
	if ended && note == "" {
		data.Heading = "Your demo has ended"
		data.Note = "Everything you did in it has been deleted. You can start a new one."
	}
	if taken >= s.options.Places {
		data.Start, data.Busy = false, true
		data.Heading = "The demo is busy"
		data.Wait = max(1, int(next.Minutes()+0.999))
		if code == http.StatusOK {
			// The page asks again by itself.
			w.Header().Set("Refresh", "30")
		}
	}
	s.page(w, r, code, data)
}
