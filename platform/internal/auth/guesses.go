package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// guessesFree is how many wrong passwords one account may get in a row
	// of guessing, from all addresses together, before strangers are held
	// back.
	guessesFree = 20
	// guessesForget is how long after the last wrong password the count
	// of an account starts again.
	guessesForget = time.Hour
	// strangerEvery is how often a try is let through from addresses that
	// never signed in to the account, all of them together, while its
	// password is being guessed.
	strangerEvery = time.Minute
	// maxGuessed keeps the list from growing without end: names without
	// an account are counted too, and anyone can type those.
	maxGuessed = 2000
	// keptPlaces is how many networks are remembered for each account.
	keptPlaces = 20
)

// guesses counts the wrong passwords of each account across all addresses.
// The limiter slows down one address, and someone with many addresses gets
// five tries from each. Here they share one count: past guessesFree, only
// one try a minute is let through from all the addresses that never signed
// in to the account. An address that has signed in to it before is not held
// back, so the account's owner is not locked out by someone else's guessing.
type guesses struct {
	mu       sync.Mutex
	accounts map[string]*guessCount
}

type guessCount struct {
	count      int
	last, next time.Time
}

// guessKey names what is counted: an account, or a name that has none. The
// second is counted the same way, so that being held back doesn't tell
// whether a name exists. What was typed is not kept, only its fingerprint.
func guessKey(exists bool, id int64, name string) string {
	if exists {
		return "account " + strconv.FormatInt(id, 10)
	}
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(name))))
	return "name " + hex.EncodeToString(sum[:12])
}

func (g *guesses) of(key string, now time.Time) *guessCount {
	c := g.accounts[key]
	if c != nil && now.Sub(c.last) > guessesForget {
		delete(g.accounts, key)
		c = nil
	}
	return c
}

// under reports whether an account's password is being guessed.
func (g *guesses) under(key string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	c := g.of(key, now)
	return c != nil && c.count >= guessesFree
}

// stranger takes the turn of an address that never signed in to an account
// that is being guessed at. It returns how long the address has to wait.
func (g *guesses) stranger(key string, now time.Time) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	c := g.of(key, now)
	if c == nil || c.count < guessesFree {
		return 0
	}
	if wait := c.next.Sub(now); wait > 0 {
		return wait
	}
	c.next = now.Add(strangerEvery)
	return 0
}

// wrong counts a wrong password. It reports whether this one is where the
// guessing starts to be held back, which is worth telling the owner once.
func (g *guesses) wrong(key string, now time.Time) (first bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	c := g.of(key, now)
	if c == nil {
		if g.accounts == nil {
			g.accounts = map[string]*guessCount{}
		}
		if len(g.accounts) >= maxGuessed {
			for other, old := range g.accounts {
				if now.Sub(old.last) > guessesForget {
					delete(g.accounts, other)
				}
			}
		}
		if len(g.accounts) >= maxGuessed && !strings.HasPrefix(key, "account ") {
			return false // full of made-up names: real accounts still count
		}
		c = &guessCount{}
		g.accounts[key] = c
	}
	c.count++
	c.last = now
	return c.count == guessesFree
}

// knownPlace reports whether an account has been signed in to from the
// network of this address before.
func (s *Service) knownPlace(ctx context.Context, id int64, address string) bool {
	var known bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM sign_in_places WHERE user_id = ? AND network = ?)", id, network(address).String()).Scan(&known)
	return err == nil && known
}

// rememberPlace notes the network that an account was signed in from, and
// keeps the newest few.
func (s *Service) rememberPlace(ctx context.Context, id int64, address string) error {
	place := network(address)
	if !place.IsValid() {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO sign_in_places (user_id, network, at) VALUES (?, ?, ?)
		ON CONFLICT (user_id, network) DO UPDATE SET at = excluded.at`, id, place.String(), s.now().Unix()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM sign_in_places WHERE user_id = ? AND network NOT IN
		(SELECT network FROM sign_in_places WHERE user_id = ? ORDER BY at DESC, network LIMIT ?)`, id, id, keptPlaces)
	return err
}
