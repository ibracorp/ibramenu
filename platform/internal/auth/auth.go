// Package auth decides who may use IBRAMENU: first setup, passwords and sessions.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// SessionLength is how long someone stays signed in.
	SessionLength = 7 * 24 * time.Hour

	minPassword = 12  // characters
	maxPassword = 256 // characters
	maxName     = 64  // characters
)

// These errors are written for the person who is signing in.
var (
	ErrWrongCode     = errors.New("That setup code is incorrect. Use the latest one in the server's log.")
	ErrWrongPassword = errors.New("Incorrect name or password.")
	ErrNotConfirmed  = errors.New("Incorrect password.")
	ErrAlreadySetUp  = errors.New("IBRAMENU is already set up. Sign in instead.")
	ErrName          = fmt.Errorf("The name must be 1 to %d characters.", maxName)
	ErrPassword      = fmt.Errorf("The password must be %d to %d characters.", minPassword, maxPassword)
	ErrSamePassword  = errors.New("The new password is the same as the old one.")
)

// WrongPassword is ErrWrongPassword with what the audit log needs. Its
// words are the same for a name that has no account, so the answer to the
// person who tried never tells whether the name exists.
type WrongPassword struct {
	// Account is the name of the account that was tried, as it is saved, or
	// "" if there is no account of the name that was typed. What was typed
	// is not kept: people type their password into the wrong box.
	Account string
	// Guessing is true once, when this wrong password is the one after
	// which tries at the account are held back: someone is guessing it.
	Guessing bool
}

func (WrongPassword) Error() string { return ErrWrongPassword.Error() }
func (WrongPassword) Unwrap() error { return ErrWrongPassword }

// seenEvery is how exact a session's last use is kept. Writing it down at
// every request would be a write to the database for every click.
const seenEvery = 15 * time.Second

// TooManyAttempts says how long an address has to wait before it may try again.
type TooManyAttempts struct{ Wait time.Duration }

func (e TooManyAttempts) Error() string {
	minutes := int((e.Wait + time.Minute - 1) / time.Minute)
	if minutes == 1 {
		return "Too many attempts. Try again in a minute."
	}
	return fmt.Sprintf("Too many attempts. Try again in %d minutes.", minutes)
}

// User is someone who can sign in.
type User struct {
	ID   int64
	Name string
	// Role is what they may do. It is read again for every request.
	Role Role
}

// Sealer encrypts what must not be readable in the database. secrets.Box is one.
type Sealer interface {
	Seal(secret, purpose string) []byte
	Open(sealed []byte, purpose string) (string, error)
}

// Service handles setup and sign-in.
type Service struct {
	db      *sql.DB
	box     Sealer
	now     func() time.Time
	limiter limiter // wrong passwords for each address
	codes   limiter // wrong two-factor codes for each account
	guesses guesses // wrong passwords for each account, from all addresses

	// idle is after how long without the person doing anything a session
	// ends. Zero: only when its seven days are over.
	idle time.Duration

	mu        sync.Mutex
	setupCode string // empty once there is an administrator
	// pending holds the secrets of two-factor setups that are not confirmed yet.
	pending map[int64]pendingSecret
}

// New returns a Service. If there is no administrator yet, it makes a new setup
// code. box encrypts the secrets of two-factor codes.
func New(ctx context.Context, db *sql.DB, box Sealer) (*Service, error) {
	s := &Service{db: db, box: box, now: time.Now, pending: map[int64]pendingSecret{}}
	var users int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM users").Scan(&users); err != nil {
		return nil, err
	}
	if users == 0 {
		text := rand.Text() // letters and digits that are hard to mix up
		s.setupCode = text[:4] + "-" + text[4:8] + "-" + text[8:12]
	}
	return s, nil
}

// SetupCode returns the code that the first administrator has to enter. It is
// empty when IBRAMENU is already set up.
func (s *Service) SetupCode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setupCode
}

// CheckSetupCode says whether code is the setup code of an installation that
// has no administrator yet. Restoring a backup into a new installation asks
// for it, for the same reason as SetUp. Wrong codes are slowed down.
func (s *Service) CheckSetupCode(address, code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.setupCode == "" {
		return ErrAlreadySetUp
	}
	if wait := s.limiter.start(address, s.now()); wait > 0 {
		return TooManyAttempts{wait}
	}
	if subtle.ConstantTimeCompare([]byte(plainCode(code)), []byte(plainCode(s.setupCode))) != 1 {
		return ErrWrongCode
	}
	s.limiter.succeeded(address)
	return nil
}

// SetUp creates the administrator and signs them in. The code proves that they
// can read the server's log, so a stranger cannot claim a new installation.
func (s *Service) SetUp(ctx context.Context, address, code, name, password string) (User, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.setupCode == "" {
		return User{}, "", ErrAlreadySetUp
	}
	if wait := s.limiter.start(address, s.now()); wait > 0 {
		return User{}, "", TooManyAttempts{wait}
	}
	if subtle.ConstantTimeCompare([]byte(plainCode(code)), []byte(plainCode(s.setupCode))) != 1 {
		return User{}, "", ErrWrongCode
	}
	s.limiter.succeeded(address)

	name = strings.TrimSpace(name)
	if err := checkName(name); err != nil {
		return User{}, "", err
	}
	if err := checkPassword(password); err != nil {
		return User{}, "", err
	}
	result, err := s.db.ExecContext(ctx,
		"INSERT INTO users (name, password_hash, created_at, role) SELECT ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM users)",
		name, hashPassword(password), s.now().Unix(), string(Admin))
	if err != nil {
		return User{}, "", err
	}
	if added, err := result.RowsAffected(); err != nil {
		return User{}, "", err
	} else if added == 0 {
		return User{}, "", ErrAlreadySetUp
	}
	s.setupCode = ""

	id, err := result.LastInsertId()
	if err != nil {
		return User{}, "", err
	}
	user := User{ID: id, Name: name, Role: Admin}
	if err := s.rememberPlace(ctx, id, address); err != nil {
		return User{}, "", err
	}
	token, err := s.startSession(ctx, user)
	return user, token, err
}

// unknownUser is checked when a name does not exist, so that the time an answer
// takes does not tell whether it does.
var unknownUser = sync.OnceValue(func() string { return hashPassword(rand.Text()) })

// SignIn checks a name and password, and returns a token for a new session.
// If the user has turned on two-factor codes, code must be the current code of
// their authenticator app or an unused recovery code. Without one the answer
// is ErrCodeNeeded, which also says that the password was right.
func (s *Service) SignIn(ctx context.Context, address, name, password, code string) (User, string, error) {
	if wait := s.limiter.start(address, s.now()); wait > 0 {
		return User{}, "", TooManyAttempts{wait}
	}
	var user User
	var hash string
	var sealed []byte
	err := s.db.QueryRowContext(ctx, "SELECT id, name, role, password_hash, totp_secret FROM users WHERE name = ?", strings.TrimSpace(name)).
		Scan(&user.ID, &user.Name, &user.Role, &hash, &sealed)
	exists := err == nil
	if errors.Is(err, sql.ErrNoRows) {
		hash = unknownUser()
	} else if err != nil {
		return User{}, "", err
	}
	if exists {
		// Guesses at this account are also counted on their own: see startFor.
		if wait := s.limiter.startFor(address, user.ID, s.now()); wait > 0 {
			return User{}, "", TooManyAttempts{wait}
		}
	}
	// And across all addresses: see guesses. While an account is being
	// guessed at, an address that never signed in to it takes turns with
	// all the others like it, before the password is looked at.
	key := guessKey(exists, user.ID, name)
	if s.guesses.under(key, s.now()) && !(exists && s.knownPlace(ctx, user.ID, address)) {
		if wait := s.guesses.stranger(key, s.now()); wait > 0 {
			return User{}, "", TooManyAttempts{wait}
		}
	}
	if utf8.RuneCountInString(password) > maxPassword {
		return User{}, "", WrongPassword{Account: user.Name, Guessing: s.guesses.wrong(key, s.now()) && exists}
	}
	matches, err := passwordMatches(password, hash)
	if err != nil {
		return User{}, "", err
	}
	if !matches || !exists {
		return User{}, "", WrongPassword{Account: user.Name, Guessing: s.guesses.wrong(key, s.now()) && exists}
	}
	if sealed != nil {
		if strings.TrimSpace(code) == "" {
			return User{}, "", ErrCodeNeeded
		}
		if err := s.checkCode(ctx, user, sealed, code); err != nil {
			return User{}, "", err
		}
	}
	s.limiter.succeededFor(address, user.ID)
	if err := s.rememberPlace(ctx, user.ID, address); err != nil {
		return User{}, "", err
	}
	token, err := s.startSession(ctx, user)
	return user, token, err
}

// Confirm checks the password of a signed-in user once more, before an action
// that cannot be undone. Wrong attempts are slowed down like wrong sign-ins.
func (s *Service) Confirm(ctx context.Context, address string, user User, password string) error {
	if wait := s.limiter.start(address, s.now()); wait > 0 {
		return TooManyAttempts{wait}
	}
	if wait := s.limiter.startFor(address, user.ID, s.now()); wait > 0 {
		return TooManyAttempts{wait}
	}
	var hash string
	err := s.db.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id = ?", user.ID).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) || utf8.RuneCountInString(password) > maxPassword {
		return ErrNotConfirmed
	} else if err != nil {
		return err
	}
	if matches, err := passwordMatches(password, hash); err != nil {
		return err
	} else if !matches {
		return ErrNotConfirmed
	}
	s.limiter.succeededFor(address, user.ID)
	return nil
}

// ChangePassword gives a signed-in user a new password, after checking the
// current one. Every other session of the user ends, so someone who was signed
// in with the old password is not any more. token is the session that stays.
func (s *Service) ChangePassword(ctx context.Context, address string, user User, token, current, next string) error {
	if err := checkPassword(next); err != nil {
		return err
	}
	if err := s.Confirm(ctx, address, user, current); err != nil {
		return err
	}
	if next == current {
		return ErrSamePassword
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE users SET password_hash = ? WHERE id = ?", hashPassword(next), user.ID); err != nil {
		return err
	}
	if err := endOtherSessions(ctx, tx, user, token); err != nil {
		return err
	}
	return tx.Commit()
}

// endOtherSessions signs a user out everywhere except in the session of token.
func endOtherSessions(ctx context.Context, tx *sql.Tx, user User, token string) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?", user.ID, tokenHash(token))
	return err
}

// SignOutAfter makes sessions end once their person has done nothing for
// this long. Zero turns that off. Call it before the first request.
func (s *Service) SignOutAfter(idle time.Duration) { s.idle = idle }

// IdleLimit is after how long without the person doing anything a session
// ends, or zero if it only ends when its seven days are over.
func (s *Service) IdleLimit() time.Duration { return s.idle }

// Session returns the user a token belongs to, or false if it is not valid.
//
// active says that the person did something for this request: they clicked,
// typed, or changed something. A page that is left open keeps asking the
// server by itself, and those requests don't keep a session alive. A
// session that was quiet for longer than the limit is deleted, so it stays
// ended whatever comes later.
func (s *Service) Session(ctx context.Context, token string, active bool) (User, bool, error) {
	var user User
	var seen int64
	hash, now := tokenHash(token), s.now()
	err := s.db.QueryRowContext(ctx,
		"SELECT users.id, users.name, users.role, sessions.seen_at FROM sessions JOIN users ON users.id = sessions.user_id WHERE token_hash = ? AND expires_at > ?",
		hash, now.Unix()).Scan(&user.ID, &user.Name, &user.Role, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, nil
	} else if err != nil {
		return User{}, false, err
	}
	quiet := now.Sub(time.Unix(seen, 0))
	if s.idle > 0 && quiet > s.idle {
		if _, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", hash); err != nil {
			return User{}, false, err
		}
		return User{}, false, nil
	}
	if active && quiet >= seenEvery {
		if _, err := s.db.ExecContext(ctx, "UPDATE sessions SET seen_at = ? WHERE token_hash = ?", now.Unix(), hash); err != nil {
			return User{}, false, err
		}
	}
	return user, true, nil
}

// SignOut ends one session.
func (s *Service) SignOut(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", tokenHash(token))
	return err
}

func (s *Service) startSession(ctx context.Context, user User) (string, error) {
	now := s.now()
	if _, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ?", now.Unix()); err != nil {
		return "", err
	}
	token := rand.Text()
	_, err := s.db.ExecContext(ctx, "INSERT INTO sessions (token_hash, user_id, expires_at, seen_at) VALUES (?, ?, ?, ?)",
		tokenHash(token), user.ID, now.Add(SessionLength).Unix(), now.Unix())
	return token, err
}

func tokenHash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// plainCode ignores capitals, spaces and dashes, so a code is easy to type.
func plainCode(code string) string {
	return strings.NewReplacer("-", "", " ", "").Replace(strings.ToUpper(code))
}

func checkName(name string) error {
	length := utf8.RuneCountInString(name)
	if length < 1 || length > maxName || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return ErrName
	}
	return nil
}

func checkPassword(password string) error {
	if length := utf8.RuneCountInString(password); length < minPassword || length > maxPassword {
		return ErrPassword
	}
	return nil
}
