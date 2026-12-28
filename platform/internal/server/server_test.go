package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

type fakeDatabase struct{ err error }

func (f fakeDatabase) PingContext(context.Context) error { return f.err }

var site = fstest.MapFS{
	"index.html":        {Data: []byte("start page")},
	"assets/app-123.js": {Data: []byte("script")},
}

func TestAnswers(t *testing.T) {
	down := errors.New("secret detail")
	tests := []struct {
		name, method, path string
		database           error
		wantCode           int
		wantBody           string
	}{
		{"health", "GET", "/api/v1/health", nil, 200, `{"status":"ok","version":"test"}`},
		{"health without a database", "GET", "/api/v1/health", down, 503, `{"status":"database unavailable","version":"test"}`},
		{"health cannot be changed", "POST", "/api/v1/health", nil, 404, `{"error":"not found"}`},
		{"unknown API address", "GET", "/api/v1/nothing", nil, 404, `{"error":"not found"}`},
		{"start page", "GET", "/", nil, 200, "start page"},
		{"page inside the interface", "GET", "/nodes/one", nil, 200, "start page"},
		{"script", "GET", "/assets/app-123.js", nil, 200, "script"},
		{"missing script", "GET", "/assets/old.js", nil, 404, "404 page not found"},
		{"start page cannot be changed", "POST", "/", nil, 405, "method not allowed"},
		{"list of files", "GET", "/assets/", nil, 200, "start page"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			New("test", fakeDatabase{tt.database}, site).ServeHTTP(w, httptest.NewRequest(tt.method, tt.path, nil))
			if body := strings.TrimSpace(w.Body.String()); w.Code != tt.wantCode || body != tt.wantBody {
				t.Errorf("got %d %q, want %d %q", w.Code, body, tt.wantCode, tt.wantBody)
			}
			if !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
				t.Error("the security headers are missing")
			}
		})
	}
}

func TestInterfaceNotBuilt(t *testing.T) {
	w := httptest.NewRecorder()
	New("test", fakeDatabase{}, fstest.MapFS{}).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "make build") {
		t.Errorf("got %d %q, want a hint to run make build", w.Code, w.Body)
	}
}
