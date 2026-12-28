package server

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ParseProxies reads the setting that names the reverse proxies in front of
// IBRAMENU: addresses or networks, separated by commas, such as
// "127.0.0.1, 172.18.0.0/16".
func ParseProxies(text string) ([]netip.Prefix, error) {
	var proxies []netip.Prefix
	for _, part := range strings.Split(text, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(part)
		if err != nil {
			address, addressErr := netip.ParseAddr(part)
			if addressErr != nil {
				return nil, fmt.Errorf("%q is not an address such as 127.0.0.1 or a network such as 172.18.0.0/16", part)
			}
			address = address.Unmap().WithZone("")
			prefix = netip.PrefixFrom(address, address.BitLen())
		}
		proxies = append(proxies, prefix.Masked())
	}
	return proxies, nil
}

func isProxy(address netip.Addr, proxies []netip.Prefix) bool {
	address = address.Unmap().WithZone("")
	for _, proxy := range proxies {
		if proxy.Contains(address) {
			return true
		}
	}
	return false
}

// BehindProxies makes requests that come through a named reverse proxy
// count for the address that the proxy says they came from. Without it,
// everyone behind the proxy shares the proxy's address: one person's wrong
// sign-in attempts make everyone wait, and the logs name only the proxy.
//
// The header is believed only from a connection that a named proxy made.
// From anyone else it is ignored, so nobody can pick the address they count
// as. Of several addresses in it, the last one that is not a named proxy
// counts: a proxy adds the address it saw at the end, and what a stranger
// wrote in front of it is not believed.
func BehindProxies(next http.Handler, proxies []netip.Prefix) http.Handler {
	if len(proxies) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if client, ok := clientBehind(r, proxies); ok {
			// A copy, so that the request of the caller stays as it was.
			copied := *r
			copied.RemoteAddr = net.JoinHostPort(client.String(), "0")
			r = &copied
		}
		next.ServeHTTP(w, r)
	})
}

// clientBehind returns the address that a request through a named proxy
// came from. It reports false for a request that did not come through one,
// or whose header does not say.
func clientBehind(r *http.Request, proxies []netip.Prefix) (netip.Addr, bool) {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !isProxy(peer.Addr(), proxies) {
		return netip.Addr{}, false
	}
	entries := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(entries) - 1; i >= 0; i-- {
		address, err := netip.ParseAddr(strings.TrimSpace(entries[i]))
		if err != nil {
			// What cannot be read is not skipped: whatever stands in front
			// of it was not written by a named proxy.
			return netip.Addr{}, false
		}
		if !isProxy(address, proxies) {
			return address.Unmap().WithZone(""), true
		}
	}
	return netip.Addr{}, false
}
