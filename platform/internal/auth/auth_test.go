package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/secrets"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

const goodPassword = "correct horse battery"

func newService(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	db, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s, err := New(t.Context(), db, testBox(t))
	if err != nil {
		t.Fatal(err)
	}
	return s, db
}

func setUp(t *testing.T, s *Service) string {
	t.Helper()
	_, token, err := s.SetUp(t.Context(), "192.0.2.1:1", s.SetupCode(), "Ada", goodPassword)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestSetUp(t *testing.T) {
	s, db := newService(t)
	code := s.SetupCode()
	for _, tt := range []struct {
		name, code, user, password string
		want                       error
	}{
		{"wrong code", "AAAA-AAAA-AAAA", "Ada", goodPassword, ErrWrongCode},
		{"no code", "", "Ada", goodPassword, ErrWrongCode},
		{"no name", code, "  ", goodPassword, ErrName},
		{"name with a line break", code, "a\nb", goodPassword, ErrName},
		{"short password", code, "Ada", "elevenchars", ErrPassword},
		{"very long password", code, "Ada", strings.Repeat("a", 257), ErrPassword},
	} {
		if _, _, err := s.SetUp(t.Context(), "192.0.2.1:1", tt.code, tt.user, tt.password); !errors.Is(err, tt.want) {
			t.Errorf("%s: error = %v, want %v", tt.name, err, tt.want)
		}
	}

	// The code may be typed without capitals or dashes.
	user, token, err := s.SetUp(t.Context(), "192.0.2.1:1", strings.ToLower(strings.ReplaceAll(code, "-", " ")), " Ada ", goodPassword)
	if err != nil || user.Name != "Ada" {
		t.Fatalf("got %+v, error %v", user, err)
	}
	if got, ok, err := s.Session(t.Context(), token, false); err != nil || !ok || got != user {
		t.Errorf("session belongs to %+v, %v, %v", got, ok, err)
	}
	if s.SetupCode() != "" {
		t.Error("the setup code still works after setup")
	}
	if _, _, err := s.SetUp(t.Context(), "192.0.2.1:1", code, "Eve", goodPassword); !errors.Is(err, ErrAlreadySetUp) {
		t.Errorf("a second setup gave %v", err)
	}
	if again, err := New(t.Context(), db, testBox(t)); err != nil || again.SetupCode() != "" {
		t.Errorf("after a restart there is a new setup code (error %v)", err)
	}
}

func TestOnlyOneAdministratorAtOnce(t *testing.T) {
	s, db := newService(t)
	code := s.SetupCode()
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			s.SetUp(context.Background(), fmt.Sprintf("192.0.2.%d:1", i), code, fmt.Sprintf("user%d", i), goodPassword)
		})
	}
	wg.Wait()
	var users int
	if err := db.QueryRow("SELECT count(*) FROM users").Scan(&users); err != nil || users != 1 {
		t.Errorf("there are %d administrators (error %v), want 1", users, err)
	}
}

func TestSignInAndOut(t *testing.T) {
	s, db := newService(t)
	first := setUp(t, s)

	for _, tt := range [][2]string{{"Ada", "wrong password"}, {"Eve", goodPassword}, {"Ada", ""}, {"Ada", strings.Repeat("a", 5000)}} {
		if _, _, err := s.SignIn(t.Context(), "192.0.2.1:1", tt[0], tt[1], ""); !errors.Is(err, ErrWrongPassword) {
			t.Errorf("%s: error = %v", tt[0], err)
		}
	}
	_, second, err := s.SignIn(t.Context(), "192.0.2.1:1", "ADA", goodPassword, "")
	if err != nil {
		t.Fatal(err)
	}

	if err := s.SignOut(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Session(t.Context(), first, false); ok {
		t.Error("the session still works after signing out")
	}
	if _, ok, _ := s.Session(t.Context(), second, false); !ok {
		t.Error("signing out ended another session")
	}

	// A copy of the database must not contain anything that signs you in.
	for _, secret := range []string{second, goodPassword} {
		var found int
		if err := db.QueryRow(`SELECT (SELECT count(*) FROM sessions WHERE instr(token_hash, ?1)) +
			(SELECT count(*) FROM users WHERE instr(password_hash, ?1))`, secret).Scan(&found); err != nil || found != 0 {
			t.Errorf("a secret is saved in readable form (error %v)", err)
		}
	}

	s.now = func() time.Time { return time.Now().Add(SessionLength + time.Second) }
	if _, ok, _ := s.Session(t.Context(), second, false); ok {
		t.Error("the session does not expire")
	}
}

func TestGuessingIsSlowedDown(t *testing.T) {
	s, _ := newService(t)
	setUp(t, s)
	now := time.Now()
	s.now = func() time.Time { return now }
	guess := func(address string) error {
		_, _, err := s.SignIn(t.Context(), address, "Ada", "wrong password", "")
		return err
	}
	for i := range freeAttempts {
		if err := guess("192.0.2.9:1"); !errors.Is(err, ErrWrongPassword) {
			t.Fatalf("attempt %d gave %v", i+1, err)
		}
	}
	var wait TooManyAttempts
	if err := guess("192.0.2.9:2"); !errors.As(err, &wait) || wait.Wait != time.Minute {
		t.Fatalf("after %d attempts: %v", freeAttempts, err)
	}
	if _, _, err := s.SignIn(t.Context(), "192.0.2.9:3", "Ada", goodPassword, ""); !errors.As(err, &wait) {
		t.Errorf("the right password is checked during the wait: %v", err)
	}
	if _, _, err := s.SignIn(t.Context(), "192.0.2.10:1", "Ada", goodPassword, ""); err != nil {
		t.Errorf("another address has to wait too: %v", err)
	}

	now = now.Add(time.Minute)
	if err := guess("192.0.2.9:4"); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("after the wait: %v", err)
	}
	if err := guess("192.0.2.9:5"); !errors.As(err, &wait) || wait.Wait != 2*time.Minute {
		t.Errorf("the wait does not get longer: %v", err)
	}
}

func TestLimiterAddresses(t *testing.T) {
	if network("[2001:db8::1]:1") != network("[2001:db8::ffff]:2") {
		t.Error("addresses in one IPv6 network are counted apart")
	}
	if network("192.0.2.1:1") != network("[::ffff:192.0.2.1]:1") {
		t.Error("an IPv4 address in IPv6 form is counted apart")
	}
	var l limiter
	for i := range maxAddresses + 100 {
		l.start(fmt.Sprintf("10.%d.%d.%d:1", i>>16, i>>8&255, i&255), time.Now())
	}
	if len(l.attempts) > maxAddresses {
		t.Errorf("the list holds %d addresses", len(l.attempts))
	}
}

func TestResetPassword(t *testing.T) {
	s, db := newService(t)
	if _, _, _, err := ResetPassword(t.Context(), db, ""); err == nil {
		t.Error("a password was reset before setup")
	}
	token := setUp(t, s)
	name, password, _, err := ResetPassword(t.Context(), db, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Session(t.Context(), token, false); ok {
		t.Error("old sessions still work")
	}
	if _, _, err := s.SignIn(t.Context(), "192.0.2.1:1", name, goodPassword, ""); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("the old password gave %v", err)
	}
	if _, _, err := s.SignIn(t.Context(), "192.0.2.1:1", name, password, ""); err != nil {
		t.Errorf("the new password gave %v", err)
	}
}

func TestConfirm(t *testing.T) {
	db, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s, err := New(t.Context(), db, testBox(t))
	if err != nil {
		t.Fatal(err)
	}
	user, _, err := s.SetUp(t.Context(), "192.0.2.1:1", s.SetupCode(), "Ada", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Confirm(t.Context(), "192.0.2.1:1", user, "correct horse battery"); err != nil {
		t.Errorf("right password: %v", err)
	}
	if err := s.Confirm(t.Context(), "192.0.2.1:1", User{ID: 99, Name: "Ada"}, "correct horse battery"); !errors.Is(err, ErrNotConfirmed) {
		t.Errorf("user that does not exist: %v", err)
	}
	// Guessing is slowed down like guessing at sign-in.
	var last error
	for range freeAttempts + 1 {
		last = s.Confirm(t.Context(), "192.0.2.1:1", user, "wrong")
	}
	if !errors.As(last, new(TooManyAttempts)) {
		t.Errorf("after many wrong passwords: got %v, want a wait", last)
	}
}

// testBox encrypts with a new key in a folder of the test.
func testBox(t *testing.T) *secrets.Box {
	t.Helper()
	box, err := secrets.Load(filepath.Join(t.TempDir(), "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

// Someone who walks away from an open page is signed out, although the page
// keeps asking the server by itself.
func TestASessionEndsAfterAQuietPeriod(t *testing.T) {
	s, _ := newService(t)
	token := setUp(t, s)
	now := time.Now()
	s.now = func() time.Time { return now }
	signedIn := func(active bool) bool {
		t.Helper()
		_, ok, err := s.Session(t.Context(), token, active)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}

	// Without the setting, a quiet session lasts its seven days.
	now = now.Add(3 * 24 * time.Hour)
	if !signedIn(false) {
		t.Fatal("a session ended after three quiet days, with the setting off")
	}

	// Turned on later, it counts from when the person last did something.
	s.SignOutAfter(30 * time.Minute)
	if signedIn(true) {
		t.Error("a session that was quiet for days was still good when the setting came on")
	}
	_, token, err := s.SignIn(t.Context(), "192.0.2.1:1", "Ada", goodPassword, "")
	if err != nil {
		t.Fatal(err)
	}

	// What the person does keeps it alive.
	for range 4 {
		now = now.Add(20 * time.Minute)
		if !signedIn(true) {
			t.Fatal("a session ended while its person was at work")
		}
	}
	// What the page asks by itself does not.
	now = now.Add(20 * time.Minute)
	if !signedIn(false) {
		t.Fatal("a session ended after 20 quiet minutes, with a limit of 30")
	}
	now = now.Add(11 * time.Minute)
	if signedIn(false) {
		t.Error("a session was still good after 31 quiet minutes, with a limit of 30")
	}
	// It stays ended, whatever comes later.
	s.SignOutAfter(0)
	if signedIn(true) {
		t.Error("a session that had ended was good again")
	}
}

// The answer to the person is the same for a wrong password and a name
// without an account. Only the audit log is told which it was.
func TestAWrongPasswordNamesTheAccountForTheAuditLogOnly(t *testing.T) {
	s, _ := newService(t)
	setUp(t, s)
	for _, tt := range []struct{ typed, password, account string }{
		{"ada", "not the password", "Ada"},
		{"correct horse battery staple", "x", ""},
	} {
		_, _, err := s.SignIn(t.Context(), "192.0.2.1:1", tt.typed, tt.password, "")
		var wrong WrongPassword
		if !errors.As(err, &wrong) || !errors.Is(err, ErrWrongPassword) || wrong.Account != tt.account || err.Error() != ErrWrongPassword.Error() {
			t.Errorf("%q: got %#v", tt.typed, err)
		}
	}
}

// The guessing this guards against: someone with many addresses gets five
// tries from each, which is hundreds of thousands of passwords an hour at
// one account.
func TestGuessesAtOneAccountFromManyAddressesAreHeldBack(t *testing.T) {
	s, db := newService(t)
	setUp(t, s) // Ada signs in from 192.0.2.1
	now := time.Now()
	s.now = func() time.Time { return now }
	guess := func(n int, password string) error {
		_, _, err := s.SignIn(t.Context(), fmt.Sprintf("198.51.%d.%d:1", n/250, n%250+1), "Ada", password, "")
		return err
	}

	// Twenty wrong passwords, each from another address, go through, and
	// the twentieth says that the account is being guessed at.
	for n := range guessesFree {
		var wrong WrongPassword
		if err := guess(n, "wrong"); !errors.As(err, &wrong) || wrong.Account != "Ada" {
			t.Fatalf("guess %d: %v", n+1, err)
		} else if wrong.Guessing != (n == guessesFree-1) {
			t.Errorf("guess %d says guessing=%v", n+1, wrong.Guessing)
		}
	}
	// From then on, addresses that never signed in to the account share
	// one try a minute, and the others aren't even looked at: not with the
	// right password either.
	if err := guess(100, "wrong"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("the first try after the limit: %v", err)
	}
	for n := 101; n < 120; n++ {
		if err := guess(n, goodPassword); !errors.As(err, new(TooManyAttempts)) {
			t.Fatalf("a stranger's try within the minute: %v", err)
		}
	}
	// A name without an account is held back in the same way, so the wait
	// doesn't tell which names exist.
	for n := range guessesFree + 5 {
		_, _, err := s.SignIn(t.Context(), fmt.Sprintf("203.0.113.%d:1", n+1), "nobody", "wrong", "")
		if held := errors.As(err, new(TooManyAttempts)); held != (n > guessesFree) {
			t.Errorf("guess %d at a name without an account: %v", n+1, err)
		}
	}

	// Ada is not locked out where she signed in before.
	if _, _, err := s.SignIn(t.Context(), "192.0.2.1:9", "Ada", goodPassword, ""); err != nil {
		t.Fatalf("the owner from a known address: %v", err)
	}
	// A minute later one stranger gets a try, and the right password from a
	// new place works then. That place is known from now on.
	now = now.Add(strangerEvery + time.Second)
	if _, _, err := s.SignIn(t.Context(), "[2001:db8:1:2::5]:1", "Ada", goodPassword, ""); err != nil {
		t.Fatalf("the owner from a new address, a minute later: %v", err)
	}
	if err := guess(200, "wrong"); !errors.As(err, new(TooManyAttempts)) {
		t.Fatalf("a stranger right after that turn was taken: %v", err)
	}
	if _, _, err := s.SignIn(t.Context(), "[2001:db8:1:2::99]:1", "Ada", goodPassword, ""); err != nil {
		t.Errorf("the owner from the new network again, within the minute: %v", err)
	}
	var places string
	if err := db.QueryRow("SELECT group_concat(network, ' ') FROM (SELECT network FROM sign_in_places WHERE user_id = 1 ORDER BY network)").Scan(&places); err != nil ||
		places != "192.0.2.1/32 2001:db8:1:2::/64" {
		t.Errorf("known networks: %q, %v", places, err)
	}

	// An hour after the last wrong password, it is over.
	now = now.Add(guessesForget + time.Minute)
	if err := guess(300, "wrong"); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("a wrong password an hour later: %v", err)
	}
	if err := guess(301, goodPassword); err != nil {
		t.Errorf("a stranger with the right password an hour later: %v", err)
	}
}

func TestOnlyTheNewestNetworksOfAnAccountAreKept(t *testing.T) {
	s, db := newService(t)
	setUp(t, s)
	now := time.Now()
	s.now = func() time.Time { return now }
	for n := range keptPlaces + 5 {
		now = now.Add(time.Second)
		if err := s.rememberPlace(t.Context(), 1, fmt.Sprintf("198.51.100.%d:1", n+1)); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	var oldest string
	if err := db.QueryRow("SELECT count(*), (SELECT network FROM sign_in_places ORDER BY at LIMIT 1) FROM sign_in_places").Scan(&count, &oldest); err != nil ||
		count != keptPlaces || oldest != "198.51.100.6/32" {
		t.Errorf("%d networks kept, the oldest is %s (error %v)", count, oldest, err)
	}
}
