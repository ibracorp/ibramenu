package demosite

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test program stands in for "ibramenu demo" when the site starts it:
// it listens where it is told and says what it was sent.
func TestMain(m *testing.M) {
	if os.Getenv(PlaceEnv) == "" {
		os.Exit(m.Run())
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/health", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"status":"ok"}`)) })
	mux.HandleFunc("/api/v1/echo", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		dir, _ := os.Getwd()
		json.NewEncoder(w).Encode(map[string]any{"pid": os.Getpid(), "dir": dir, "ends": r.Header.Get(EndsHeader),
			"from": r.Header.Get("X-Forwarded-For"), "host": r.Host, "body": len(body), "bodyFailed": err != nil,
			"environment": os.Environ()})
	})
	mux.HandleFunc("/api/v1/fill", func(w http.ResponseWriter, r *http.Request) {
		os.WriteFile("big", make([]byte, maxDisk+1), 0o600)
	})
	go http.ListenAndServe(os.Getenv("IBRAMENU_LISTEN"), mux)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM)
	<-stop
}

type echo struct {
	Pid         int
	Dir         string
	Ends        string
	From        string
	Host        string
	Body        int
	BodyFailed  bool
	Environment []string
}

func newSite(t *testing.T, change func(*Options)) *Site {
	t.Helper()
	options := Options{Command: []string{os.Args[0]}, Places: 2, PerAddress: 2, Lifetime: time.Hour, Idle: time.Hour,
		Dir: t.TempDir(), InstallURL: "https://example.com/install"}
	if change != nil {
		change(&options)
	}
	site, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, p := range site.due(time.Now().Add(1000 * time.Hour)) {
			p.end()
		}
	})
	return site
}

// ask sends one request as the visitor at the given address.
func ask(site *Site, method, path, from string, cookie *http.Cookie, body string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = from + ":1234"
	if cookie != nil {
		r.AddCookie(cookie)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	site.ServeHTTP(w, r)
	return w
}

func start(t *testing.T, site *Site, from string) *http.Cookie {
	t.Helper()
	w := ask(site, "POST", "/demo/start", from, nil, "")
	if w.Code != http.StatusSeeOther || len(w.Result().Cookies()) != 1 {
		t.Fatalf("starting a demo answered %d: %s", w.Code, w.Body)
	}
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || c.Name != cookieName || len(c.Value) < 32 {
		t.Fatalf("the cookie is %+v", c)
	}
	return c
}

func read(t *testing.T, w *httptest.ResponseRecorder) echo {
	t.Helper()
	var e echo
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatalf("answer %d %q: %v", w.Code, w.Body, err)
	}
	return e
}

func TestAVisitorWithoutADemoSeesTheStartPage(t *testing.T) {
	site := newSite(t, nil)
	w := ask(site, "GET", "/proxmox", "203.0.113.5", nil, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Start the demo") || !strings.Contains(w.Body.String(), "https://example.com/install") {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	if policy := w.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "default-src 'none'") || !strings.Contains(policy, "frame-ancestors 'none'") {
		t.Errorf("the page's policy is %q", policy)
	}
	// The pages of a demo that has ended are told so.
	w = ask(site, "GET", "/api/v1/hosts", "203.0.113.5", &http.Cookie{Name: cookieName, Value: "gone"}, "")
	if w.Code != 401 || !strings.Contains(w.Body.String(), "This demo has ended") {
		t.Errorf("got %d: %s", w.Code, w.Body)
	}
	w = ask(site, "GET", "/", "203.0.113.5", &http.Cookie{Name: cookieName, Value: "gone"}, "")
	if !strings.Contains(w.Body.String(), "Your demo has ended") {
		t.Errorf("got: %s", w.Body)
	}
	if w = ask(site, "GET", "/api/v1/health", "203.0.113.5", nil, ""); w.Code != 200 {
		t.Errorf("health answered %d", w.Code)
	}
}

func TestEveryVisitorGetsADemoOfTheirOwn(t *testing.T) {
	t.Setenv("IBRAMENU_DATA_DIR", "/a/real/installation")
	site := newSite(t, nil)
	one, two := start(t, site, "203.0.113.5"), start(t, site, "198.51.100.7")
	// What a visitor writes about themselves is not passed on.
	a := read(t, ask(site, "POST", "/api/v1/echo", "203.0.113.5", one, "hello", EndsHeader, "1", "X-Forwarded-For", "10.0.0.1", "X-Real-Ip", "10.0.0.1"))
	b := read(t, ask(site, "GET", "/api/v1/echo", "198.51.100.7", two, ""))
	if a.Pid == b.Pid || a.Dir == b.Dir || a.Pid == os.Getpid() {
		t.Fatalf("both visitors reached the same demo: %+v %+v", a, b)
	}
	if a.From != "203.0.113.5" || a.Host != "example.com" || a.Body != 5 || len(a.Ends) != 13 {
		t.Errorf("the demo was told %+v", a)
	}
	// A demo gets its own settings, and none of the site's.
	if env := strings.Join(a.Environment, "\n"); strings.Contains(env, "/a/real/installation") || !strings.Contains(env, "IBRAMENU_HTTPS=off") ||
		!strings.Contains(env, "TMPDIR="+a.Dir) || strings.Contains(env, "PATH=") {
		t.Errorf("the demo's environment is %q", a.Environment)
	}
	// A request that is too large for any form of IBRAMENU doesn't arrive whole.
	if big := ask(site, "POST", "/api/v1/echo", "203.0.113.5", one, strings.Repeat("x", maxBody+1)); big.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("a request over the limit answered %d", big.Code)
	}

	// Both places are taken: the next visitor is told to wait, and gets no demo.
	w := ask(site, "POST", "/demo/start", "192.0.2.9", nil, "")
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "The demo is busy") || len(w.Result().Cookies()) != 0 {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	if w = ask(site, "GET", "/", "192.0.2.9", nil, ""); !strings.Contains(w.Body.String(), "frees up in about 60 minutes") || w.Header().Get("Refresh") == "" {
		t.Errorf("got: %s", w.Body)
	}

	// When its time is up, a demo's program is stopped and its folder deleted.
	ended := site.due(time.Now().Add(2 * time.Hour))
	if len(ended) != 2 {
		t.Fatalf("%d demos ended", len(ended))
	}
	for _, p := range ended {
		p.end()
	}
	if _, err := os.Stat(a.Dir); !os.IsNotExist(err) {
		t.Errorf("the demo's folder is still there: %v", err)
	}
	if err := syscall.Kill(a.Pid, 0); err == nil {
		t.Errorf("the demo's program still runs")
	}
	if w = ask(site, "GET", "/api/v1/echo", "203.0.113.5", one, ""); w.Code != 401 {
		t.Errorf("the ended demo answered %d", w.Code)
	}
	// And the place is free again.
	start(t, site, "192.0.2.9")
}

func TestOneAddressGetsOnlySoMuch(t *testing.T) {
	site := newSite(t, func(o *Options) { o.Places, o.PerAddress = 5, 1 })
	c := start(t, site, "203.0.113.5")
	w := ask(site, "POST", "/demo/start", "203.0.113.5", nil, "")
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "You already have 1 demos open") {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	// A flood of requests from one address is turned away, others are not.
	refused := 0
	for range 300 {
		if ask(site, "GET", "/api/v1/echo", "203.0.113.5", c, "").Code == http.StatusTooManyRequests {
			refused++
		}
	}
	if refused < 150 {
		t.Errorf("only %d of 300 requests in a row were refused", refused)
	}
	if w = ask(site, "GET", "/", "198.51.100.7", nil, ""); w.Code != 200 {
		t.Errorf("another address got %d", w.Code)
	}
}

func TestADemoThatGrowsTooLargeEnds(t *testing.T) {
	site := newSite(t, nil)
	c := start(t, site, "203.0.113.5")
	if len(site.due(time.Now())) != 0 {
		t.Fatal("a new demo ended at once")
	}
	ask(site, "POST", "/api/v1/fill", "203.0.113.5", c, "")
	ended := site.due(time.Now())
	if len(ended) != 1 {
		t.Fatalf("a demo with a full disk kept running")
	}
	ended[0].end()
	// So does one that nobody uses.
	site = newSite(t, func(o *Options) { o.Idle = time.Minute })
	start(t, site, "203.0.113.5")
	if ended = site.due(time.Now().Add(2 * time.Minute)); len(ended) != 1 {
		t.Fatalf("an unused demo kept running")
	}
	ended[0].end()
}

func TestLimiter(t *testing.T) {
	l, now := newLimiter(1, 3), time.Now()
	for i := range 3 {
		if !l.allow("a", now) {
			t.Fatalf("action %d was refused", i)
		}
	}
	if l.allow("a", now) || !l.allow("b", now) {
		t.Fatal("the fourth action in a row was allowed, or another address was refused")
	}
	if !l.allow("a", now.Add(time.Second)) {
		t.Fatal("after a second, one more action is allowed")
	}
	l.forget(now.Add(time.Hour))
	if len(l.buckets) != 0 {
		t.Fatal("addresses that are quiet are forgotten")
	}
}

// One machine has a whole network of IPv6 addresses to call from. They
// count as one visitor, or its owner could take every place.
func TestAnIPv6NetworkCountsAsOneVisitor(t *testing.T) {
	site := newSite(t, func(o *Options) { o.Places, o.PerAddress = 5, 1 })
	start(t, site, "[2001:db8:1:2::10]")
	w := ask(site, "POST", "/demo/start", "[2001:db8:1:2:aaaa:bbbb:cccc:dddd]", nil, "")
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "You already have 1 demos open") {
		t.Fatalf("another address of the same network got %d: %s", w.Code, w.Body)
	}
	// The network next to it is someone else.
	start(t, site, "[2001:db8:1:3::10]")
}

// Another website can't start demos in the name of its own visitors.
func TestADemoIsOnlyStartedFromItsOwnPage(t *testing.T) {
	site := newSite(t, nil)
	for _, headers := range [][]string{
		{"Sec-Fetch-Site", "cross-site"},
		{"Sec-Fetch-Site", "same-site"},
		{"Origin", "https://elsewhere.example"},
		{"Origin", "null"},
	} {
		w := ask(site, "POST", "/demo/start", "203.0.113.5", nil, "", headers...)
		if w.Code != http.StatusForbidden || len(w.Result().Cookies()) != 0 {
			t.Errorf("%v: got %d", headers, w.Code)
		}
	}
	if taken, _ := site.state(time.Now()); taken != 0 {
		t.Fatalf("%d demos were started from other websites", taken)
	}
	// The button of the start page, in a browser that says where it is, and in one that says nothing.
	for _, headers := range [][]string{{"Sec-Fetch-Site", "same-origin", "Origin", "https://example.com"}, {"Origin", "http://example.com"}} {
		if w := ask(site, "POST", "/demo/start", "203.0.113.5", nil, "", headers...); w.Code != http.StatusSeeOther {
			t.Errorf("%v: got %d: %s", headers, w.Code, w.Body)
		}
	}
}
