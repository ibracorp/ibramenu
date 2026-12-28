package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

var site = fstest.MapFS{
	"index.html":        {Data: []byte("start page")},
	"assets/app-123.js": {Data: []byte("script")},
}

type testSite struct {
	t         *testing.T
	handler   http.Handler
	setupCode string
	breakDB   func() error
}

func newSite(t *testing.T, files fstest.MapFS) testSite {
	t.Helper()
	db, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	service, err := auth.New(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	return testSite{t, New("9.9.9", db, service, files), service.SetupCode(), db.Close}
}

// send makes a request the way the web interface does. change can adjust it.
func (s testSite) send(method, path, body string, change ...func(*http.Request)) *httptest.ResponseRecorder {
	s.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for _, c := range change {
		c(r)
	}
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, r)
	return w
}

func (s testSite) expect(w *httptest.ResponseRecorder, code int, body string) {
	s.t.Helper()
	if got := strings.TrimSpace(w.Body.String()); w.Code != code || got != body {
		s.t.Errorf("got %d %s, want %d %s", w.Code, got, code, body)
	}
}

func (s testSite) setUp() *http.Cookie {
	s.t.Helper()
	w := s.send("POST", "/api/v1/setup", `{"code":"`+s.setupCode+`","name":"Ada","password":"correct horse battery"}`)
	s.expect(w, 200, `{"state":"signed-in","name":"Ada","version":"9.9.9"}`)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		s.t.Fatalf("got %d cookies, want 1", len(cookies))
	}
	return cookies[0]
}

func TestPages(t *testing.T) {
	s := newSite(t, site)
	for _, tt := range []struct {
		name, method, path string
		code               int
		body               string
	}{
		{"health", "GET", "/api/v1/health", 200, `{"status":"ok"}`},
		{"start page", "GET", "/", 200, "start page"},
		{"page inside the interface", "GET", "/nodes/one", 200, "start page"},
		{"script", "GET", "/assets/app-123.js", 200, "script"},
		{"missing script", "GET", "/assets/old.js", 404, "404 page not found"},
		{"list of files", "GET", "/assets/", 200, "start page"},
		{"start page cannot be changed", "POST", "/", 405, "method not allowed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := s.send(tt.method, tt.path, "")
			testSite{t: t}.expect(w, tt.code, tt.body)
			if !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
				t.Error("the security headers are missing")
			}
		})
	}
	s.breakDB()
	s.expect(s.send("GET", "/api/v1/health", ""), 503, `{"status":"database unavailable"}`)
}

func TestInterfaceNotBuilt(t *testing.T) {
	w := newSite(t, fstest.MapFS{}).send("GET", "/", "")
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "make build") {
		t.Errorf("got %d %q, want a hint to run make build", w.Code, w.Body)
	}
}

func TestSetupSignInAndSignOut(t *testing.T) {
	s := newSite(t, site)
	s.expect(s.send("GET", "/api/v1/session", ""), 200, `{"state":"setup"}`)
	s.expect(s.send("POST", "/api/v1/setup", `{"code":"no","name":"Eve","password":"correct horse battery"}`),
		403, `{"error":"`+auth.ErrWrongCode.Error()+`"}`)

	first := s.setUp()
	if !first.HttpOnly || first.SameSite != http.SameSiteStrictMode || first.Secure {
		t.Errorf("the cookie is not protected as expected: %v", first)
	}
	s.expect(s.send("GET", "/api/v1/session", ""), 200, `{"state":"signed-out"}`)
	s.expect(s.send("POST", "/api/v1/session", `{"name":"Ada","password":"wrong"}`),
		403, `{"error":"`+auth.ErrWrongPassword.Error()+`"}`)

	// Behind a reverse proxy with HTTPS, the cookie is only sent over HTTPS.
	w := s.send("POST", "/api/v1/session", `{"name":"Ada","password":"correct horse battery"}`,
		func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") })
	second := w.Result().Cookies()[0]
	if !second.Secure {
		t.Error("the cookie may be sent without encryption")
	}

	with := func(c *http.Cookie) func(*http.Request) { return func(r *http.Request) { r.AddCookie(c) } }
	s.expect(s.send("GET", "/api/v1/session", "", with(second)), 200, `{"state":"signed-in","name":"Ada","version":"9.9.9"}`)
	s.expect(s.send("DELETE", "/api/v1/session", "", with(second)), 200, `{"state":"signed-out"}`)
	s.expect(s.send("GET", "/api/v1/session", "", with(second)), 200, `{"state":"signed-out"}`)
	s.expect(s.send("GET", "/api/v1/session", "", with(first)), 200, `{"state":"signed-in","name":"Ada","version":"9.9.9"}`)
}

func TestAPIIsClosedByDefault(t *testing.T) {
	s := newSite(t, site)
	cookie := s.setUp()
	for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
		s.expect(s.send(method, "/api/v1/anything", ""), 401, `{"error":"Sign in first."}`)
	}
	s.expect(s.send("GET", "/api/v1/anything", "", func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "made-up"})
	}), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("GET", "/api/v1/anything", "", func(r *http.Request) { r.AddCookie(cookie) }),
		404, `{"error":"This address does not exist."}`)
}

func TestRefusedRequests(t *testing.T) {
	s := newSite(t, site)
	good := `{"code":"` + s.setupCode + `","name":"Ada","password":"correct horse battery"}`
	for _, tt := range []struct {
		name, body string
		change     func(*http.Request)
		code       int
	}{
		{"from another website", good, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
		{"from another website in an old browser", good, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, 403},
		{"as a form", good, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, 415},
		{"unknown field", `{"admin":true}`, func(*http.Request) {}, 400},
		{"too large", `{"name":"` + strings.Repeat("a", 10_000) + `"}`, func(*http.Request) {}, 400},
	} {
		if w := s.send("POST", "/api/v1/setup", tt.body, tt.change); w.Code != tt.code {
			t.Errorf("%s: got %d %s, want %d", tt.name, w.Code, w.Body, tt.code)
		}
	}
	s.expect(s.send("GET", "/api/v1/session", ""), 200, `{"state":"setup"}`)
}

func TestErrorsStayPrivate(t *testing.T) {
	s := newSite(t, site)
	s.setUp()
	s.breakDB()
	s.expect(s.send("POST", "/api/v1/session", `{"name":"Ada","password":"x"}`),
		500, `{"error":"Something went wrong. The server's log has the details."}`)
}
