package demosite

import (
	"crypto/sha256"
	"encoding/base64"
	"html/template"
	"net/http"
)

// pageData fills the one page that the site shows by itself.
type pageData struct {
	Heading string
	// Note is shown under the heading, when something needs saying.
	Note string
	// Start offers the button that starts a demo.
	Start bool
	// Busy says that every demo is taken, and Wait in how many minutes the
	// next one ends.
	Busy bool
	Wait int
	// Minutes is how long a demo lasts.
	Minutes                  int
	Install, Community       string
	HasInstall, HasCommunity bool
}

// The page's own style is allowed by its hash, so nothing else can add one.
var pageStyleHash = func() string {
	sum := sha256.Sum256([]byte(pageStyle))
	return "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
}()

const pageStyle = `
:root { color-scheme: light dark; }
body { margin: 0; min-height: 100vh; display: grid; place-items: center; padding: 1.5rem; box-sizing: border-box;
  font: 16px/1.55 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif;
  color: light-dark(#1d151e, #f3eef4); background: light-dark(#f8f5f7, #0f0a10); }
main { max-width: 34rem; padding: 2rem; border-radius: 0.75rem;
  background: light-dark(#ffffff, #19121b); border: 1px solid light-dark(#e4dce3, #2f2533); }
.brand { font-weight: 800; letter-spacing: 0.12em; font-size: 0.85rem;
  background: linear-gradient(135deg, #ff1616, #db1b83); -webkit-background-clip: text; background-clip: text; color: transparent; }
h1 { font-size: 1.5rem; line-height: 1.25; margin: 0.4rem 0 1rem; }
ul { padding-left: 1.25rem; }
li { margin: 0.25rem 0; }
.note { padding: 0.6rem 0.8rem; border-radius: 0.5rem; background: light-dark(#fdf0f4, #2a1620); border: 1px solid light-dark(#f3c6d6, #5b2a40); }
.go { display: inline-block; margin: 0.75rem 0 1.25rem; padding: 0.7rem 1.4rem; border: 0; border-radius: 0.5rem; cursor: pointer;
  color: #fff; font: inherit; font-weight: 600; background: linear-gradient(135deg, #e01212, #c8147a); }
.go:focus-visible { outline: 3px solid light-dark(#c0134e, #ff6f9f); outline-offset: 2px; }
.more { font-size: 0.9rem; color: light-dark(#5f5563, #b0a6b5); margin: 0; }
.more a { color: light-dark(#c0134e, #ff6f9f); }
`

var pageTemplate = template.Must(template.New("public demo").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>IBRAMENU demo</title>
<style>` + pageStyle + `</style>
</head>
<body>
<main>
<div class="brand">IBRAMENU DEMO</div>
<h1>{{.Heading}}</h1>
{{if .Note}}<p class="note" role="status">{{.Note}}</p>{{end}}
{{if .Busy}}<p>Every demo is in use right now. The next one frees up in about {{.Wait}} {{if eq .Wait 1}}minute{{else}}minutes{{end}}. This page checks again by itself.</p>{{end}}
{{if .Start}}
<p>One web interface for your homelab: Proxmox, Linux servers, Docker and apps. This demo is yours alone.</p>
<ul>
<li>The servers and apps are made up, so try anything.</li>
<li>Nobody else sees what you do.</li>
<li>It resets after {{.Minutes}} minutes, and everything in it is deleted.</li>
</ul>
<form method="post" action="/demo/start"><button class="go" type="submit">Start the demo</button></form>
{{end}}
{{if or .HasInstall .HasCommunity}}<p class="more">{{if .HasInstall}}<a href="{{.Install}}" rel="noreferrer">Install IBRAMENU</a> on your own server.{{end}}{{if .HasCommunity}} Questions? <a href="{{.Community}}" rel="noreferrer">Join the community</a>.{{end}}</p>{{end}}
</main>
</body>
</html>
`))

// page sends the site's own page. It runs no scripts and loads nothing.
func (s *Site) page(w http.ResponseWriter, r *http.Request, code int, data pageData) {
	data.Install, data.Community = s.options.InstallURL, s.options.CommunityURL
	data.HasInstall, data.HasCommunity = data.Install != "", data.Community != ""
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src '"+pageStyleHash+"'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
	h.Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	if r.Method == http.MethodHead {
		return
	}
	pageTemplate.Execute(w, data)
}
