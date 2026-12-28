package auth

import (
	"net/netip"
	"sync"
	"time"
)

const (
	freeAttempts = 5
	firstWait    = time.Minute
	longestWait  = 15 * time.Minute
	forgetAfter  = time.Hour
	maxAddresses = 10_000
)

// limiter slows down guessing. After five wrong attempts, an address has to wait
// a minute, and twice as long after every further one, up to 15 minutes.
type limiter struct {
	mu       sync.Mutex
	attempts map[netip.Prefix]*attempts
}

type attempts struct {
	count int
	last  time.Time
	until time.Time
}

// start counts an attempt before it is checked, so many attempts at the same
// moment cannot slip through. It returns how long the address has to wait.
func (l *limiter) start(address string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := network(address)
	a := l.attempts[key]
	if a != nil && now.Sub(a.last) > forgetAfter {
		a = nil
	}
	if a == nil {
		if l.attempts == nil || len(l.attempts) >= maxAddresses {
			l.forgetOld(now)
		}
		a = &attempts{}
		l.attempts[key] = a
	}
	if wait := a.until.Sub(now); wait > 0 {
		return wait
	}
	a.count++
	a.last = now
	if extra := a.count - freeAttempts; extra >= 0 {
		a.until = now.Add(min(firstWait<<min(extra, 10), longestWait))
	}
	return 0
}

// succeeded clears the count of an address after a right answer.
func (l *limiter) succeeded(address string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, network(address))
}

// forgetOld keeps the list from growing without end.
func (l *limiter) forgetOld(now time.Time) {
	kept := map[netip.Prefix]*attempts{}
	for key, a := range l.attempts {
		if a.until.After(now) && len(kept) < maxAddresses/2 {
			kept[key] = a
		}
	}
	l.attempts = kept
}

// network groups IPv6 addresses by /64, because one device can use all of them.
func network(address string) netip.Prefix {
	if port, err := netip.ParseAddrPort(address); err == nil {
		address = port.Addr().String()
	}
	ip, err := netip.ParseAddr(address)
	if err != nil {
		return netip.Prefix{}
	}
	ip = ip.Unmap().WithZone("")
	bits := 32
	if ip.Is6() {
		bits = 64
	}
	prefix, _ := ip.Prefix(bits)
	return prefix
}
