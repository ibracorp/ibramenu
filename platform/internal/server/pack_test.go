package server

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestScriptsAreSentCompressedToBrowsersThatAsk(t *testing.T) {
	script := strings.Repeat("function hello() { return 'hello'; }\n", 200)
	handler := webInterface(fstest.MapFS{
		"index.html":          {Data: []byte("start page")},
		"assets/app-1.js":     {Data: []byte(script)},
		"assets/tiny-1.css":   {Data: []byte("a{}")}, // would grow
		"assets/photo-1.webp": {Data: bytes.Repeat([]byte("picture"), 200)},
	})
	get := func(path, accepts string) *http.Response {
		request := httptest.NewRequest("GET", path, nil)
		if accepts != "" {
			request.Header.Set("Accept-Encoding", accepts)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder.Result()
	}

	response := get("/assets/app-1.js", "br, gzip")
	if response.Header.Get("Content-Encoding") != "gzip" || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/javascript") {
		t.Fatalf("headers = %v", response.Header)
	}
	if response.Header.Get("Vary") != "Accept-Encoding" || !strings.Contains(response.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("headers = %v", response.Header)
	}
	sent, _ := io.ReadAll(response.Body)
	if len(sent) >= len(script)/3 {
		t.Errorf("sent %d bytes for a script of %d", len(sent), len(script))
	}
	reader, err := gzip.NewReader(bytes.NewReader(sent))
	if err != nil {
		t.Fatal(err)
	}
	if plain, _ := io.ReadAll(reader); string(plain) != script {
		t.Error("the script did not survive")
	}

	for _, tt := range []struct{ name, path, accepts string }{
		{"a browser that does not ask", "/assets/app-1.js", ""},
		{"a browser that refuses gzip", "/assets/app-1.js", "gzip;q=0, identity"},
		{"a file that would grow", "/assets/tiny-1.css", "gzip"},
		{"a picture", "/assets/photo-1.webp", "gzip"},
		{"the start page", "/", "gzip"},
	} {
		if response := get(tt.path, tt.accepts); response.StatusCode != 200 || response.Header.Get("Content-Encoding") != "" {
			t.Errorf("%s: code %d, encoding %q", tt.name, response.StatusCode, response.Header.Get("Content-Encoding"))
		}
	}
}

func TestIconsAndTheInstallFileAreServedAsThemselves(t *testing.T) {
	handler := webInterface(fstest.MapFS{
		"index.html":           {Data: []byte("start page")},
		"favicon.svg":          {Data: []byte("<svg/>")},
		"icon-192.png":         {Data: []byte("\x89PNG\r\n\x1a\n")},
		"manifest.webmanifest": {Data: []byte(`{"name":"IBRAMENU"}`)},
		".gitkeep":             {Data: nil},
	})
	for _, tt := range []struct{ path, kind, body string }{
		{"/favicon.svg", "image/svg+xml", "<svg/>"},
		{"/icon-192.png", "image/png", "\x89PNG\r\n\x1a\n"},
		{"/manifest.webmanifest", "application/manifest+json", `{"name":"IBRAMENU"}`},
		// A page of the interface, and a file that is not there, get the start page.
		{"/linux/3", "text/html; charset=utf-8", "start page"},
		{"/icon-999.png", "text/html; charset=utf-8", "start page"},
		{"/index.html", "text/html; charset=utf-8", "start page"},
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest("GET", tt.path, nil))
		response := recorder.Result()
		body, _ := io.ReadAll(response.Body)
		if response.StatusCode != 200 || response.Header.Get("Content-Type") != tt.kind || string(body) != tt.body {
			t.Errorf("%s: code %d, type %q, body %q", tt.path, response.StatusCode, response.Header.Get("Content-Type"), body)
		}
		if response.Header.Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: Cache-Control = %q", tt.path, response.Header.Get("Cache-Control"))
		}
	}
}
