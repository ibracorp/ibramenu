package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseProxies(t *testing.T) {
	proxies, err := ParseProxies(" 127.0.0.1, 172.18.0.0/16 ,::1,")
	if err != nil {
		t.Fatal(err)
	}
	if len(proxies) != 3 || proxies[0].String() != "127.0.0.1/32" || proxies[1].String() != "172.18.0.0/16" || proxies[2].String() != "::1/128" {
		t.Errorf("got %v", proxies)
	}
	if proxies, err := ParseProxies(""); err != nil || len(proxies) != 0 {
		t.Errorf("an empty setting: got %v, %v", proxies, err)
	}
	for _, bad := range []string{"proxy", "10.0.0.0/40", "127.0.0.1:80"} {
		if _, err := ParseProxies(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestBehindProxies(t *testing.T) {
	proxies, err := ParseProxies("127.0.0.1,172.18.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name      string
		peer      string
		forwarded []string
		want      string
	}{
		{"the address that the proxy saw counts", "127.0.0.1:5000", []string{"192.0.2.7"}, "192.0.2.7:0"},
		{"a stranger cannot pick an address", "192.0.2.9:5000", []string{"192.0.2.7"}, "192.0.2.9:5000"},
		{"what a client wrote in front is not believed", "127.0.0.1:5000", []string{"10.9.9.9, 192.0.2.7"}, "192.0.2.7:0"},
		{"a second named proxy is passed over", "127.0.0.1:5000", []string{"192.0.2.7, 172.18.0.3"}, "192.0.2.7:0"},
		{"several headers count as one list", "127.0.0.1:5000", []string{"10.9.9.9", "192.0.2.7"}, "192.0.2.7:0"},
		{"without the header the proxy's address stays", "127.0.0.1:5000", nil, "127.0.0.1:5000"},
		{"an entry that cannot be read ends the search", "127.0.0.1:5000", []string{"192.0.2.7, unknown"}, "127.0.0.1:5000"},
		{"only proxies in the header", "127.0.0.1:5000", []string{"172.18.0.3"}, "127.0.0.1:5000"},
		{"IPv6", "127.0.0.1:5000", []string{"2001:db8::7"}, "[2001:db8::7]:0"},
		{"an IPv4 address in IPv6 form", "[::ffff:127.0.0.1]:5000", []string{"::ffff:192.0.2.7"}, "192.0.2.7:0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got string
			handler := BehindProxies(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.RemoteAddr }), proxies)
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.RemoteAddr = tt.peer
			for _, value := range tt.forwarded {
				request.Header.Add("X-Forwarded-For", value)
			}
			handler.ServeHTTP(httptest.NewRecorder(), request)
			if got != tt.want {
				t.Errorf("the request counts for %s, want %s", got, tt.want)
			}
		})
	}

	// Without named proxies nothing is wrapped, and the header means nothing.
	var got string
	handler := BehindProxies(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.RemoteAddr }), nil)
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = "127.0.0.1:5000"
	request.Header.Set("X-Forwarded-For", "192.0.2.7")
	handler.ServeHTTP(httptest.NewRecorder(), request)
	if got != "127.0.0.1:5000" {
		t.Errorf("without named proxies the request counts for %s", got)
	}
}
