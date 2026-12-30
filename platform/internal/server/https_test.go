package server

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestRequireHTTPS(t *testing.T) {
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("the app")) })
	proxies := []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16")}

	type request struct {
		method, path, from string
		encrypted, seen    bool
		header             string
	}
	ask := func(own bool, in request) *httptest.ResponseRecorder {
		r := httptest.NewRequest(in.method, "http://ibramenu.lan:8090"+in.path, nil)
		r.RemoteAddr = in.from
		if in.encrypted {
			r.TLS = &tls.ConnectionState{}
		}
		if in.seen {
			r.AddCookie(&http.Cookie{Name: httpsSeenCookie, Value: "1"})
		}
		if in.header != "" {
			r.Header.Set(in.header, "x")
		}
		w := httptest.NewRecorder()
		RequireHTTPS(app, proxies, own, false).ServeHTTP(w, r)
		return w
	}
	const lan = "192.168.1.50:40000"

	served := []struct {
		name string
		in   request
	}{
		{"over HTTPS", request{method: "GET", path: "/", from: lan, encrypted: true}},
		{"from this machine", request{method: "GET", path: "/", from: "127.0.0.1:40000"}},
		{"from this machine over IPv6", request{method: "POST", path: "/api/v1/session", from: "[::1]:40000"}},
		{"from a named reverse proxy", request{method: "GET", path: "/", from: "172.18.0.3:40000"}},
		{"through a proxy that says where the request came from", request{method: "GET", path: "/linux", from: lan, header: "X-Forwarded-For"}},
		{"through a proxy that says it used HTTPS", request{method: "POST", path: "/api/v1/session", from: lan, header: "X-Forwarded-Proto"}},
		{"through a proxy that only names itself", request{method: "GET", path: "/", from: lan, header: "Via"}},
		{"the health check", request{method: "GET", path: "/api/v1/health", from: lan}},
	}
	for _, tt := range served {
		t.Run("served "+tt.name, func(t *testing.T) {
			if w := ask(false, tt.in); w.Code != http.StatusOK || w.Body.String() != "the app" {
				t.Errorf("got %d %q", w.Code, w.Body.String())
			}
		})
	}

	t.Run("the first plain visit explains the warning", func(t *testing.T) {
		w := ask(false, request{method: "GET", path: "/linux?tab=updates", from: lan})
		body := w.Body.String()
		if w.Code != http.StatusOK || !strings.Contains(body, `href="https://ibramenu.lan:8090/linux?tab=updates"`) ||
			!strings.Contains(body, "Your browser will show a warning the first time") {
			t.Errorf("got %d %s", w.Code, body)
		}
		if strings.Contains(body, "the app") {
			t.Error("the app was served over plain HTTP")
		}
		if policy := w.Header().Get("Content-Security-Policy"); !strings.Contains(policy, firstVisitStyleHash) || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("headers = %v", w.Header())
		}
	})
	t.Run("an address that someone made up is not turned into page code", func(t *testing.T) {
		r := httptest.NewRequest("GET", "http://x/", nil)
		r.Host = `x"><script>alert(1)</script>`
		r.RemoteAddr = lan
		w := httptest.NewRecorder()
		RequireHTTPS(app, nil, false, false).ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), "<script>") {
			t.Error(w.Body.String())
		}
	})
	redirected := []struct {
		name string
		own  bool
		in   request
	}{
		{"a browser that used HTTPS before", false, request{method: "GET", path: "/apps", from: lan, seen: true}},
		{"anyone, with your own certificate", true, request{method: "GET", path: "/apps", from: lan}},
		{"a form", false, request{method: "POST", path: "/apps", from: lan}},
	}
	for _, tt := range redirected {
		t.Run("sent on: "+tt.name, func(t *testing.T) {
			w := ask(tt.own, tt.in)
			if w.Code != http.StatusTemporaryRedirect || w.Header().Get("Location") != "https://ibramenu.lan:8090/apps" {
				t.Errorf("got %d to %q", w.Code, w.Header().Get("Location"))
			}
		})
	}
	t.Run("a password is not accepted over plain HTTP", func(t *testing.T) {
		w := ask(false, request{method: "POST", path: "/api/v1/session", from: lan, seen: true})
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "IBRAMENU uses HTTPS now. Reload the page to continue.") {
			t.Errorf("got %d %s", w.Code, w.Body.String())
		}
	})
	t.Run("HTTPS is remembered once", func(t *testing.T) {
		w := ask(false, request{method: "GET", path: "/", from: lan, encrypted: true})
		cookies := w.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != httpsSeenCookie || cookies[0].Secure {
			t.Errorf("cookies = %v", cookies)
		}
		if w := ask(false, request{method: "GET", path: "/", from: lan, encrypted: true, seen: true}); len(w.Result().Cookies()) != 0 {
			t.Error("the cookie was set again")
		}
	})
}

// A session that began over plain HTTP has a cookie that the browser also
// sends unencrypted. The first time it comes over HTTPS it is marked so that
// it never does again.
func TestSessionCookieIsMarkedSecureOverHTTPS(t *testing.T) {
	s := newSite(t, site)
	plain := s.setUp()
	if plain.Secure {
		t.Fatal("the cookie of a plain HTTP sign-in is already marked Secure")
	}
	// Over plain HTTP nothing is sent again.
	if cookies := s.send("GET", "/api/v1/session", "", with(plain)).Result().Cookies(); len(cookies) != 0 {
		t.Errorf("plain HTTP: got %d cookies, want none", len(cookies))
	}
	for name, change := range map[string]func(*http.Request){
		"HTTPS":              func(r *http.Request) { r.TLS = &tls.ConnectionState{} },
		"a proxy with HTTPS": func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") },
	} {
		cookies := s.send("GET", "/api/v1/session", "", with(plain), change).Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != sessionCookie || cookies[0].Value != plain.Value ||
			!cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
			t.Errorf("%s: got %+v, want the same session marked Secure", name, cookies)
		}
	}
	// Someone who is not signed in gets no cookie.
	if cookies := s.send("GET", "/api/v1/session", "", func(r *http.Request) { r.TLS = &tls.ConnectionState{} }).Result().Cookies(); len(cookies) != 0 {
		t.Errorf("signed out: got %d cookies, want none", len(cookies))
	}
}

// Only an HTTPS answer tells the browser to keep to HTTPS, and only when the
// owner asked for it.
func TestAlwaysHTTPS(t *testing.T) {
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("the app")) })
	ask := func(always, encrypted bool, from string) string {
		r := httptest.NewRequest("GET", "http://ibramenu.example.net:8090/", nil)
		r.RemoteAddr = from
		if encrypted {
			r.TLS = &tls.ConnectionState{}
		}
		w := httptest.NewRecorder()
		RequireHTTPS(app, nil, true, always).ServeHTTP(w, r)
		return w.Header().Get("Strict-Transport-Security")
	}
	if got := ask(true, true, "192.168.1.50:40000"); got != "max-age=2592000" {
		t.Errorf("over HTTPS: %q, want 30 days and no other names", got)
	}
	for name, got := range map[string]string{
		"turned off":                  ask(false, true, "192.168.1.50:40000"),
		"a plain request sent on":     ask(true, false, "192.168.1.50:40000"),
		"plain HTTP from the machine": ask(true, false, "127.0.0.1:40000"),
	} {
		if got != "" {
			t.Errorf("%s: got the header %q, want none", name, got)
		}
	}
}
