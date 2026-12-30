package server

import (
	"crypto/sha256"
	"encoding/base64"
	"html/template"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// alwaysFor is how long a browser keeps to HTTPS once it was told to. Other
// names below this one are left alone: they may be other people's apps.
const alwaysFor = 30 * 24 * time.Hour

// httpsSeenCookie remembers that this browser has opened IBRAMENU over HTTPS
// before. It carries nothing secret. It is not marked Secure on purpose, so
// that it also comes with a plain HTTP request, which is then sent straight
// on to HTTPS without the page that explains the warning.
const httpsSeenCookie = "ibramenu_https"

// guideHTTPS is where the guide explains HTTPS.
const guideHTTPS = "https://github.com/ibracorp/ibramenu/blob/v3/platform/docs/https.md#https"

// RequireHTTPS sends people who open IBRAMENU over plain HTTP on to HTTPS,
// on the same address and port. The first time, a page explains the warning
// that a browser shows for a certificate that IBRAMENU made for itself
// (ownCertificate false). After that, and with the owner's own certificate,
// they are sent on at once.
//
// Plain HTTP keeps working as before where it is not the person's browser
// that is calling:
//   - from this machine itself, for the health check and SSH tunnels;
//   - through a reverse proxy, which is known by its address (proxies) or
//     by the headers that proxies add. Anyone can add such a header, and
//     gains nothing by it: they only keep their own connection unencrypted.
//
// With always, every HTTPS answer also tells the browser to use HTTPS for
// this name from then on (HSTS), so that typing the address without https
// never sends anything unencrypted. A browser remembers that for the name
// and every port on it, for alwaysFor, whatever IBRAMENU is set to later.
func RequireHTTPS(next http.Handler, proxies []netip.Prefix, ownCertificate, always bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil {
			if always {
				w.Header().Set("Strict-Transport-Security", "max-age="+strconv.Itoa(int(alwaysFor.Seconds())))
			}
			if _, err := r.Cookie(httpsSeenCookie); err != nil {
				http.SetCookie(w, &http.Cookie{Name: httpsSeenCookie, Value: "1", Path: "/", MaxAge: 365 * 24 * 3600,
					HttpOnly: true, SameSite: http.SameSiteLaxMode})
			}
			next.ServeHTTP(w, r)
			return
		}
		if plainAllowed(r, proxies) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			// A page that was open before HTTPS came, or a script.
			writeJSON(w, http.StatusForbidden, problem{"IBRAMENU uses HTTPS now. Reload the page to continue."})
			return
		}
		target := "https://" + r.Host + r.URL.RequestURI()
		_, notSeen := r.Cookie(httpsSeenCookie)
		if ownCertificate || notSeen == nil || r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Redirect(w, r, target, http.StatusTemporaryRedirect)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src '"+firstVisitStyleHash+"'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.Method == http.MethodHead {
			return
		}
		firstVisitPage.Execute(w, struct{ Target, Guide string }{target, guideHTTPS})
	})
}

// plainAllowed reports whether a plain HTTP request is served as it is.
func plainAllowed(r *http.Request, proxies []netip.Prefix) bool {
	if r.URL.Path == "/api/v1/health" {
		return true
	}
	if peer, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		address := peer.Addr().Unmap()
		if address.IsLoopback() || isProxy(address, proxies) {
			return true
		}
	}
	for _, name := range []string{"X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host", "X-Real-Ip", "Forwarded", "Via"} {
		if r.Header.Get(name) != "" {
			return true
		}
	}
	return false
}

// The page's own style is allowed by its hash, so nothing else can add one.
var firstVisitStyleHash = func() string {
	sum := sha256.Sum256([]byte(firstVisitStyle))
	return "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
}()

const firstVisitStyle = `
:root { color-scheme: light dark; }
body { margin: 0; min-height: 100vh; display: grid; place-items: center; padding: 1.5rem; box-sizing: border-box;
  font: 16px/1.55 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif;
  color: light-dark(#1d151e, #f3eef4); background: light-dark(#f8f5f7, #0f0a10); }
main { max-width: 34rem; padding: 2rem; border-radius: 0.75rem;
  background: light-dark(#ffffff, #19121b); border: 1px solid light-dark(#e4dce3, #2f2533); }
.brand { font-weight: 800; letter-spacing: 0.12em; font-size: 0.85rem;
  background: linear-gradient(135deg, #ff1616, #db1b83); -webkit-background-clip: text; background-clip: text; color: transparent; }
h1 { font-size: 1.5rem; line-height: 1.25; margin: 0.4rem 0 1rem; }
ol { padding-left: 1.25rem; }
li { margin: 0.25rem 0; }
.go { display: inline-block; margin: 0.75rem 0 1.25rem; padding: 0.7rem 1.4rem; border-radius: 0.5rem;
  color: #fff; font-weight: 600; text-decoration: none; background: linear-gradient(135deg, #e01212, #c8147a); }
.go:focus-visible { outline: 3px solid light-dark(#c0134e, #ff6f9f); outline-offset: 2px; }
.more { font-size: 0.9rem; color: light-dark(#5f5563, #b0a6b5); margin: 0; }
.more a { color: light-dark(#c0134e, #ff6f9f); }
`

// firstVisitPage explains, where it is needed, the warning that comes next.
var firstVisitPage = template.Must(template.New("first visit").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Continue to IBRAMENU with HTTPS</title>
<style>` + firstVisitStyle + `</style>
</head>
<body>
<main>
<div class="brand">IBRAMENU</div>
<h1>IBRAMENU uses HTTPS</h1>
<p>Your connection is about to be encrypted, so nobody on the network can read your password or change what this page shows you.</p>
<p><strong>Your browser will show a warning the first time.</strong> That's expected: IBRAMENU created its own certificate, and your browser hasn't seen it before.</p>
<ol>
<li>Select <strong>Continue with HTTPS</strong> below.</li>
<li>On the warning, choose <strong>Advanced</strong>, then <strong>Proceed</strong> or <strong>Accept the risk and continue</strong>.</li>
</ol>
<p>You only do this once in each browser. After that, this address takes you straight to the encrypted page.</p>
<a class="go" href="{{.Target}}">Continue with HTTPS</a>
<p class="more">To remove the warning for good, use your own certificate. If IBRAMENU sits behind your own reverse proxy, or you'd rather turn HTTPS off, see <a href="{{.Guide}}" rel="noreferrer">HTTPS in the guide</a>.</p>
</main>
</body>
</html>
`))
