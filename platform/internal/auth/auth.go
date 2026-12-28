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
	ErrWrongCode     = errors.New("That setup code is not right. Use the newest one in the server's log.")
	ErrWrongPassword = errors.New("The name or password is not right.")
	ErrNotConfirmed  = errors.New("The password is not right.")
	ErrAlreadySetUp  = errors.New("IBRAMENU is already set up. Sign in instead.")
	ErrName          = fmt.Errorf("Choose a name of 1 to %d characters.", maxName)
	ErrPassword      = fmt.Errorf("Choose a password of %d to %d characters.", minPassword, maxPassword)
	ErrSamePassword  = errors.New("The new password is the same as the old one.")
)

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
}

// Service handles setup and sign-in.
type Service struct {
	db      *sql.DB
	now     func() time.Time
	limiter limiter

	mu        sync.Mutex
	setupCode string // empty once there is an administrator
}

// New returns a Service. If there is no administrator yet, it makes a new setup code.
func New(ctx context.Context, db *sql.DB) (*Service, error) {
	s := &Service{db: db, now: time.Now}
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
		"INSERT INTO users (name, password_hash, created_at) SELECT ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM users)",
		name, hashPassword(password), s.now().Unix())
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
	user := User{ID: id, Name: name}
	token, err := s.startSession(ctx, user)
	return user, token, err
}

// unknownUser is checked when a name does not exist, so that the time an answer
// takes does not tell whether it does.
var unknownUser = sync.OnceValue(func() string { return hashPassword(rand.Text()) })

// SignIn checks a name and password, and returns a token for a new session.
func (s *Service) SignIn(ctx context.Context, address, name, password string) (User, string, error) {
	if wait := s.limiter.start(address, s.now()); wait > 0 {
		return User{}, "", TooManyAttempts{wait}
	}
	var user User
	var hash string
	err := s.db.QueryRowContext(ctx, "SELECT id, name, password_hash FROM users WHERE name = ?", strings.TrimSpace(name)).
		Scan(&user.ID, &user.Name, &hash)
	exists := err == nil
	if errors.Is(err, sql.ErrNoRows) {
		hash = unknownUser()
	} else if err != nil {
		return User{}, "", err
	}
	if utf8.RuneCountInString(password) > maxPassword {
		return User{}, "", ErrWrongPassword
	}
	matches, err := passwordMatches(password, hash)
	if err != nil {
		return User{}, "", err
	}
	if !matches || !exists {
		return User{}, "", ErrWrongPassword
	}
	s.limiter.succeeded(address)
	token, err := s.startSession(ctx, user)
	return user, token, err
}

// Confirm checks the password of a signed-in user once more, before an action
// that cannot be undone. Wrong attempts are slowed down like wrong sign-ins.
func (s *Service) Confirm(ctx context.Context, address string, user User, password string) error {
	if wait := s.limiter.start(address, s.now()); wait > 0 {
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
	s.limiter.succeeded(address)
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

// Session returns the user a token belongs to, or false if it is not valid.
func (s *Service) Session(ctx context.Context, token string) (User, bool, error) {
	var user User
	err := s.db.QueryRowContext(ctx,
		"SELECT users.id, users.name FROM sessions JOIN users ON users.id = sessions.user_id WHERE token_hash = ? AND expires_at > ?",
		tokenHash(token), s.now().Unix()).Scan(&user.ID, &user.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, nil
	}
	return user, err == nil, err
}

// SignOut ends one session.
func (s *Service) SignOut(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", tokenHash(token))
	return err
}

// ResetPassword gives a user a new random password and signs them out everywhere.
// It is for someone with access to the server who cannot sign in any more.
func ResetPassword(ctx context.Context, db *sql.DB) (name, password string, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx, "SELECT id, name FROM users ORDER BY id LIMIT 1").Scan(&id, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", errors.New("there is no administrator yet: start IBRAMENU and use the setup code")
	} else if err != nil {
		return "", "", err
	}
	password = rand.Text()
	if _, err := tx.ExecContext(ctx, "UPDATE users SET password_hash = ? WHERE id = ?", hashPassword(password), id); err != nil {
		return "", "", err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", id); err != nil {
		return "", "", err
	}
	return name, password, tx.Commit()
}

func (s *Service) startSession(ctx context.Context, user User) (string, error) {
	now := s.now()
	if _, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ?", now.Unix()); err != nil {
		return "", err
	}
	token := rand.Text()
	_, err := s.db.ExecContext(ctx, "INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)",
		tokenHash(token), user.ID, now.Add(SessionLength).Unix())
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
