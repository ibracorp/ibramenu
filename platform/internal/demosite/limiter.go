package demosite

import (
	"sync"
	"time"
)

// limiter allows each address a burst of actions, and then a steady rate.
type limiter struct {
	rate  float64 // actions a second
	burst float64

	mu      sync.Mutex
	buckets map[string]*bucket
}

type bucket struct {
	left float64
	at   time.Time
}

func newLimiter(rate, burst float64) *limiter {
	return &limiter{rate: rate, burst: burst, buckets: map[string]*bucket{}}
}

// allow reports whether the address may act now, and counts it if so.
func (l *limiter) allow(address string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.buckets[address]
	if b == nil {
		// Strangers can't make the list grow without end: past this many
		// addresses, new ones wait until forget has made room.
		if len(l.buckets) >= 50000 {
			return false
		}
		b = &bucket{left: l.burst, at: now}
		l.buckets[address] = b
	}
	b.left = min(l.burst, b.left+now.Sub(b.at).Seconds()*l.rate)
	b.at = now
	if b.left < 1 {
		return false
	}
	b.left--
	return true
}

// forget drops the addresses that have their whole burst back.
func (l *limiter) forget(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for address, b := range l.buckets {
		if b.left+now.Sub(b.at).Seconds()*l.rate >= l.burst {
			delete(l.buckets, address)
		}
	}
}
