package auth

import (
	"net/netip"
	"strconv"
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
// a minute, and twice as long after every further one, up to 15 minutes. The
// same goes for wrong two-factor codes, which are counted for each account.
type limiter struct {
	mu       sync.Mutex
	attempts map[string]*attempts
}

type attempts struct {
	count int
	last  time.Time
	until time.Time
}

// start counts an attempt before it is checked, so many attempts at the same
// moment cannot slip through. It returns how long the address has to wait.
func (l *limiter) start(address string, now time.Time) time.Duration {
	return l.startKey(network(address).String(), now)
}

// startAccount is start for the two-factor codes of one account. Counting them
// for the account means that more addresses do not give more guesses.
func (l *limiter) startAccount(id int64, now time.Time) time.Duration {
	return l.startKey(accountKey(id), now)
}

func accountKey(id int64) string { return "account " + strconv.FormatInt(id, 10) }

// startFor counts a guess at the password of one account from one address.
// It is counted beside the guesses of the address as a whole, and a right
// answer only clears it for the same account. Otherwise someone with an
// account of their own could clear the count with their own password after
// every few guesses at an administrator's, and never have to wait.
func (l *limiter) startFor(address string, id int64, now time.Time) time.Duration {
	return l.startKey(passwordKey(address, id), now)
}

// succeededFor clears the counts of an address after the right password of
// an account: the one of the address as a whole and the one for that account.
func (l *limiter) succeededFor(address string, id int64) {
	l.succeeded(address)
	l.succeededKey(passwordKey(address, id))
}

func passwordKey(address string, id int64) string {
	return network(address).String() + " " + accountKey(id)
}

func (l *limiter) startKey(key string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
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
func (l *limiter) succeeded(address string) { l.succeededKey(network(address).String()) }

func (l *limiter) succeededKey(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, key)
}

// forgetOld keeps the list from growing without end.
func (l *limiter) forgetOld(now time.Time) {
	kept := map[string]*attempts{}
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
