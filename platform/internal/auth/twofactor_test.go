package auth

import (
	"bytes"
	"encoding/base32"
	"errors"
	"strings"
	"testing"
	"time"
)

// The examples of RFC 6238, appendix B, cut to six digits.
func TestCodesMatchTheStandard(t *testing.T) {
	secret := []byte("12345678901234567890")
	for seconds, want := range map[int64]string{
		59:          "287082",
		1111111109:  "081804",
		1234567890:  "005924",
		20000000000: "353130",
	} {
		if got := totp(secret, seconds/codeStep); got != want {
			t.Errorf("at %d: code %s, want %s", seconds, got, want)
		}
	}
}

// twoFactor is a signed-in user with two-factor codes on, and a clock that the test moves.
type twoFactor struct {
	t        *testing.T
	s        *Service
	user     User
	token    string
	secret   []byte
	recovery []string
	now      time.Time
}

const here = "192.0.2.1:1"

func newTwoFactor(t *testing.T) *twoFactor {
	t.Helper()
	s, _ := newService(t)
	f := &twoFactor{t: t, s: s, token: setUp(t, s), now: time.Now()}
	s.now = func() time.Time { return f.now }
	f.user, _, _ = s.Session(t.Context(), f.token, false)
	setup, err := s.StartTwoFactor(t.Context(), here, f.user, goodPassword)
	if err != nil {
		t.Fatal(err)
	}
	if f.secret, err = base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(setup.Secret); err != nil {
		t.Fatal(err)
	}
	if f.recovery, err = s.TurnOnTwoFactor(t.Context(), f.user, f.token, f.code(0)); err != nil {
		t.Fatal(err)
	}
	f.later(codeStep * time.Second) // the code of the setup is used up
	return f
}

// code is what the app shows, a number of 30-second steps from now.
func (f *twoFactor) code(steps int64) string { return totp(f.secret, f.now.Unix()/codeStep+steps) }

func (f *twoFactor) later(d time.Duration) { f.now = f.now.Add(d) }

func (f *twoFactor) signIn(code string) error {
	f.t.Helper()
	_, _, err := f.s.SignIn(f.t.Context(), here, "Ada", goodPassword, code)
	return err
}

func TestTurnOnTwoFactor(t *testing.T) {
	s, db := newService(t)
	token := setUp(t, s)
	user, elsewhere, err := s.SignIn(t.Context(), "192.0.2.2:1", "Ada", goodPassword, "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.now = func() time.Time { return now }

	if _, err := s.TurnOnTwoFactor(t.Context(), user, token, "123456"); !errors.Is(err, ErrNoSetup) {
		t.Errorf("without a setup: %v", err)
	}
	if _, err := s.StartTwoFactor(t.Context(), here, user, "not my password"); !errors.Is(err, ErrNotConfirmed) {
		t.Errorf("setup with a wrong password: %v", err)
	}
	setup, err := s.StartTwoFactor(t.Context(), here, user, goodPassword)
	if err != nil {
		t.Fatal(err)
	}
	if want := "otpauth://totp/IBRAMENU:Ada?issuer=IBRAMENU&secret=" + setup.Secret; setup.URI != want {
		t.Errorf("address for the app: %s, want %s", setup.URI, want)
	}
	secret, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(setup.Secret)
	if len(secret) != secretBytes {
		t.Fatalf("the secret has %d bytes", len(secret))
	}

	// Until a code is entered, nothing has changed.
	if _, err := s.TurnOnTwoFactor(t.Context(), user, token, "000000"); !errors.Is(err, ErrWrongTwoFactor) {
		t.Errorf("wrong code: %v", err)
	}
	if _, _, err := s.SignIn(t.Context(), here, "Ada", goodPassword, ""); err != nil {
		t.Errorf("sign-in during a setup: %v", err)
	}
	now = now.Add(setupTime)
	if _, err := s.TurnOnTwoFactor(t.Context(), user, token, totp(secret, now.Unix()/codeStep)); !errors.Is(err, ErrNoSetup) {
		t.Errorf("after the time for a setup: %v", err)
	}

	setup, err = s.StartTwoFactor(t.Context(), here, user, goodPassword)
	if err != nil {
		t.Fatal(err)
	}
	secret, _ = base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(setup.Secret)
	code := totp(secret, now.Unix()/codeStep)
	codes, err := s.TurnOnTwoFactor(t.Context(), user, token, code[:3]+" "+code[3:]) // as apps show it
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != recoveryCodes || len(codes[0]) != 14 || codes[0] == codes[1] {
		t.Errorf("recovery codes: %q", codes)
	}
	if account, err := s.Account(t.Context(), user); err != nil || !account.TwoFactor || account.RecoveryCodesLeft != recoveryCodes {
		t.Errorf("account: %+v, %v", account, err)
	}
	if _, ok, _ := s.Session(t.Context(), token, false); !ok {
		t.Error("the session that turned it on ended")
	}
	if _, ok, _ := s.Session(t.Context(), elsewhere, false); ok {
		t.Error("a session from before two-factor codes still works")
	}
	if _, err := s.StartTwoFactor(t.Context(), here, user, goodPassword); !errors.Is(err, ErrTwoFactorOn) {
		t.Errorf("a second setup: %v", err)
	}
	if _, _, err := s.SignIn(t.Context(), here, "Ada", goodPassword, code); !errors.Is(err, ErrWrongTwoFactor) {
		t.Errorf("the code of the setup works a second time: %v", err)
	}

	// A copy of the database alone holds neither the secret nor the recovery codes.
	var sealed []byte
	if err := db.QueryRow("SELECT totp_secret FROM users").Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, secret) || bytes.Contains(sealed, []byte(setup.Secret)) {
		t.Error("the secret is readable in the database")
	}
	var plain int
	if err := db.QueryRow("SELECT count(*) FROM recovery_codes WHERE instr(code_hash, ?) > 0", []byte(plainCode(codes[0]))).Scan(&plain); err != nil || plain != 0 {
		t.Errorf("a recovery code is readable in the database: %d, %v", plain, err)
	}
}

func TestSignInWithACode(t *testing.T) {
	f := newTwoFactor(t)
	if err := f.signIn(""); !errors.Is(err, ErrCodeNeeded) {
		t.Errorf("without a code: %v", err)
	}
	if _, _, err := f.s.SignIn(t.Context(), here, "Ada", "wrong password", f.code(0)); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("right code, wrong password: %v", err)
	}
	wrong := "000000"
	if wrong == f.code(0) {
		wrong = "000001"
	}
	if err := f.signIn(wrong); !errors.Is(err, ErrWrongTwoFactor) {
		t.Errorf("wrong code: %v", err)
	}
	if err := f.signIn(f.code(-2)); !errors.Is(err, ErrWrongTwoFactor) {
		t.Errorf("a code from a minute ago: %v", err)
	}
	if err := f.signIn(f.code(0)); err != nil {
		t.Errorf("right code: %v", err)
	}
	if err := f.signIn(f.code(0)); !errors.Is(err, ErrWrongTwoFactor) {
		t.Errorf("the same code again: %v", err)
	}
	if err := f.signIn(f.code(-1)); !errors.Is(err, ErrWrongTwoFactor) {
		t.Errorf("an older code after a newer one: %v", err)
	}
	// A phone whose clock is half a minute ahead.
	if err := f.signIn(f.code(1)); err != nil {
		t.Errorf("the next code: %v", err)
	}
}

func TestRecoveryCodes(t *testing.T) {
	f := newTwoFactor(t)
	typed := strings.ToLower(strings.ReplaceAll(f.recovery[0], "-", " "))
	if err := f.signIn(typed); err != nil {
		t.Fatalf("recovery code: %v", err)
	}
	if err := f.signIn(f.recovery[0]); !errors.Is(err, ErrWrongTwoFactor) {
		t.Errorf("a recovery code works twice: %v", err)
	}
	if err := f.signIn("AAAA-BBBB-CCCC"); !errors.Is(err, ErrWrongTwoFactor) {
		t.Errorf("a made-up recovery code: %v", err)
	}
	if account, _ := f.s.Account(t.Context(), f.user); account.RecoveryCodesLeft != recoveryCodes-1 {
		t.Errorf("%d recovery codes left", account.RecoveryCodesLeft)
	}
	var result string
	if err := f.s.db.QueryRow("SELECT result FROM audit_log WHERE action = 'use recovery code'").Scan(&result); err != nil || result != "ok, 9 left" {
		t.Errorf("audit log: %q, %v", result, err)
	}

	// New codes replace the old ones, and need the password and a code.
	if _, err := f.s.NewRecoveryCodes(t.Context(), here, f.user, "not my password", f.code(0)); !errors.Is(err, ErrNotConfirmed) {
		t.Errorf("new codes with a wrong password: %v", err)
	}
	if _, err := f.s.NewRecoveryCodes(t.Context(), here, f.user, goodPassword, "000000"); !errors.Is(err, ErrWrongTwoFactor) && f.code(0) != "000000" {
		t.Errorf("new codes with a wrong code: %v", err)
	}
	fresh, err := f.s.NewRecoveryCodes(t.Context(), here, f.user, goodPassword, f.code(0))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.signIn(f.recovery[1]); !errors.Is(err, ErrWrongTwoFactor) {
		t.Errorf("an old recovery code after new ones: %v", err)
	}
	if err := f.signIn(fresh[0]); err != nil {
		t.Errorf("a new recovery code: %v", err)
	}
}

func TestGuessingCodesIsSlowedDown(t *testing.T) {
	f := newTwoFactor(t)
	// Every guess comes from another address, as an attacker with the password would do.
	guess := func(i int, code string) error {
		_, _, err := f.s.SignIn(t.Context(), "198.51.100."+string(rune('0'+i))+":1", "Ada", goodPassword, code)
		return err
	}
	for i := range freeAttempts {
		if err := guess(i, "AAAA-AAAA-AAAA"); !errors.Is(err, ErrWrongTwoFactor) {
			t.Fatalf("guess %d: %v", i+1, err)
		}
	}
	var wait TooManyAttempts
	if err := guess(6, f.code(0)); !errors.As(err, &wait) || wait.Wait != time.Minute {
		t.Fatalf("the right code during the wait: %v", err)
	}
	// The wait is for codes only: it does not tell a stranger without the password anything.
	if _, _, err := f.s.SignIn(t.Context(), "198.51.100.7:1", "Ada", "wrong password", ""); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("wrong password during the wait: %v", err)
	}
	f.later(time.Minute)
	if err := guess(8, f.code(0)); err != nil {
		t.Errorf("after the wait: %v", err)
	}
}

func TestTurnOffTwoFactor(t *testing.T) {
	f := newTwoFactor(t)
	if err := f.s.TurnOffTwoFactor(t.Context(), here, f.user, "not my password", f.code(0)); !errors.Is(err, ErrNotConfirmed) {
		t.Errorf("wrong password: %v", err)
	}
	if err := f.s.TurnOffTwoFactor(t.Context(), here, f.user, goodPassword, "AAAA-AAAA-AAAA"); !errors.Is(err, ErrWrongTwoFactor) {
		t.Errorf("wrong code: %v", err)
	}
	if err := f.signIn(""); !errors.Is(err, ErrCodeNeeded) {
		t.Errorf("refused attempts turned it off: %v", err)
	}
	// Someone who lost the phone and is still signed in uses a recovery code.
	if err := f.s.TurnOffTwoFactor(t.Context(), here, f.user, goodPassword, f.recovery[3]); err != nil {
		t.Fatal(err)
	}
	if err := f.signIn(""); err != nil {
		t.Errorf("sign-in after turning it off: %v", err)
	}
	if account, _ := f.s.Account(t.Context(), f.user); account.TwoFactor || account.RecoveryCodesLeft != 0 {
		t.Errorf("account: %+v", account)
	}
	if err := f.s.TurnOffTwoFactor(t.Context(), here, f.user, goodPassword, f.code(0)); !errors.Is(err, ErrTwoFactorOff) {
		t.Errorf("turning it off twice: %v", err)
	}
	// It can be turned on again, with a new secret.
	setup, err := f.s.StartTwoFactor(t.Context(), here, f.user, goodPassword)
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(setup.Secret)
	if bytes.Equal(secret, f.secret) {
		t.Error("the secret is the same as before")
	}
	if _, err := f.s.TurnOnTwoFactor(t.Context(), f.user, f.token, totp(secret, f.now.Unix()/codeStep)); err != nil {
		t.Errorf("turning it on again: %v", err)
	}
}

// The command on the server is the last way in, for someone who lost the
// phone and the recovery codes.
func TestResetPasswordTurnsOffTwoFactor(t *testing.T) {
	f := newTwoFactor(t)
	name, password, off, err := ResetPassword(t.Context(), f.s.db, "")
	if err != nil || !off {
		t.Fatalf("reset: off = %v, error %v", off, err)
	}
	if _, _, err := f.s.SignIn(t.Context(), here, name, password, ""); err != nil {
		t.Errorf("sign-in after the reset: %v", err)
	}
	if account, _ := f.s.Account(t.Context(), f.user); account.TwoFactor || account.RecoveryCodesLeft != 0 {
		t.Errorf("account after the reset: %+v", account)
	}
	if _, _, off, err := ResetPassword(t.Context(), f.s.db, ""); err != nil || off {
		t.Errorf("second reset: off = %v, error %v", off, err)
	}
}

// With another key file the secret cannot be read. That is an error for the
// log, not a wrong code, and the reset command still works.
func TestTwoFactorWithAnotherKeyFile(t *testing.T) {
	f := newTwoFactor(t)
	f.s.box = testBox(t)
	err := f.signIn(f.code(0))
	if err == nil || errors.Is(err, ErrWrongTwoFactor) || !strings.Contains(err.Error(), "reset-password") {
		t.Errorf("sign-in with another key file: %v", err)
	}
}

// A password change leaves two-factor codes as they are.
func TestChangePasswordKeepsTwoFactor(t *testing.T) {
	f := newTwoFactor(t)
	if err := f.s.ChangePassword(t.Context(), here, f.user, f.token, goodPassword, "a much better password"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.SignIn(t.Context(), here, "Ada", "a much better password", ""); !errors.Is(err, ErrCodeNeeded) {
		t.Errorf("sign-in after a password change: %v", err)
	}
}
