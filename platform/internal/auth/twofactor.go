package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" // what authenticator apps use (RFC 6238); it is safe inside HMAC
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/store"
)

const (
	codeDigits    = 6
	codeStep      = 30 // seconds that a code is shown
	secretBytes   = 20 // the size RFC 4226 recommends
	recoveryCodes = 10
	// setupTime is how long someone has to scan the secret and enter a code.
	setupTime = 10 * time.Minute
)

// These errors are written for the person who is signing in.
var (
	// ErrCodeNeeded is not a failure: the password was right, and the code is asked next.
	ErrCodeNeeded     = errors.New("Enter the code from your authenticator app.")
	ErrWrongTwoFactor = errors.New("That code is incorrect. Each code works once and changes every 30 seconds, so check the server's clock if this keeps happening.")
	ErrTwoFactorOn    = errors.New("Two-factor codes are already on.")
	ErrTwoFactorOff   = errors.New("Two-factor codes aren't on.")
	ErrNoSetup        = errors.New("Setup timed out. Start again.")
)

// Account is what a person can see about their own sign-in.
type Account struct {
	TwoFactor bool `json:"twoFactor"`
	// RecoveryCodesLeft is how many recovery codes have not been used.
	RecoveryCodesLeft int `json:"recoveryCodesLeft"`
}

// TwoFactorSetup is what the authenticator app needs. URI is the same as a QR code.
type TwoFactorSetup struct {
	Secret string `json:"secret"`
	URI    string `json:"uri"`
}

type pendingSecret struct {
	secret  []byte
	expires time.Time
}

// Account returns whether a user has two-factor codes on.
func (s *Service) Account(ctx context.Context, user User) (Account, error) {
	var a Account
	err := s.db.QueryRowContext(ctx, `SELECT totp_secret IS NOT NULL,
		(SELECT count(*) FROM recovery_codes WHERE user_id = users.id AND used_at IS NULL)
		FROM users WHERE id = ?`, user.ID).Scan(&a.TwoFactor, &a.RecoveryCodesLeft)
	return a, err
}

// StartTwoFactor makes a secret for the authenticator app. Nothing changes
// until TurnOnTwoFactor has seen a code made with it, so a setup that is
// given up cannot lock anyone out. It needs the password, so that someone at
// an open browser cannot add a phone of their own.
func (s *Service) StartTwoFactor(ctx context.Context, address string, user User, password string) (TwoFactorSetup, error) {
	if err := s.Confirm(ctx, address, user, password); err != nil {
		return TwoFactorSetup{}, err
	}
	if account, err := s.Account(ctx, user); err != nil {
		return TwoFactorSetup{}, err
	} else if account.TwoFactor {
		return TwoFactorSetup{}, ErrTwoFactorOn
	}
	secret := make([]byte, secretBytes)
	rand.Read(secret) // never fails; Go stops the program if there is no randomness
	s.mu.Lock()
	s.pending[user.ID] = pendingSecret{secret, s.now().Add(setupTime)}
	s.mu.Unlock()

	text := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)
	// The defaults of this address are what every app supports: SHA-1, 6 digits, 30 seconds.
	uri := url.URL{Scheme: "otpauth", Host: "totp", Path: "/IBRAMENU:" + user.Name,
		RawQuery: url.Values{"secret": {text}, "issuer": {"IBRAMENU"}}.Encode()}
	return TwoFactorSetup{Secret: text, URI: uri.String()}, nil
}

// TurnOnTwoFactor finishes the setup once the person has entered a code from
// their app, which shows that the app has the secret. It returns the recovery
// codes, which are shown this one time. Every other session of the user ends,
// because those only needed the password. token is the session that stays.
func (s *Service) TurnOnTwoFactor(ctx context.Context, user User, token, code string) ([]string, error) {
	s.mu.Lock()
	pending, ok := s.pending[user.ID]
	s.mu.Unlock()
	if !ok || !s.now().Before(pending.expires) {
		return nil, ErrNoSetup
	}
	if wait := s.codes.startAccount(user.ID, s.now()); wait > 0 {
		return nil, TooManyAttempts{wait}
	}
	step, ok := matchingStep(pending.secret, plainCode(code), s.now(), 0)
	if !ok {
		return nil, ErrWrongTwoFactor
	}
	s.codes.succeededKey(accountKey(user.ID))

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// The code that was just used must not work a second time at sign-in.
	result, err := tx.ExecContext(ctx, "UPDATE users SET totp_secret = ?, totp_last_step = ? WHERE id = ? AND totp_secret IS NULL",
		s.box.Seal(string(pending.secret), secretPurpose(user)), step, user.ID)
	if err != nil {
		return nil, err
	}
	if changed, err := result.RowsAffected(); err != nil {
		return nil, err
	} else if changed == 0 {
		return nil, ErrTwoFactorOn
	}
	codes, err := newRecoveryCodes(ctx, tx, user)
	if err != nil {
		return nil, err
	}
	if err := endOtherSessions(ctx, tx, user, token); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	delete(s.pending, user.ID)
	s.mu.Unlock()
	return codes, nil
}

// TurnOffTwoFactor needs the password and a code, so that neither an open
// browser nor a stolen password is enough. A recovery code counts as a code,
// for someone who lost the phone and is still signed in.
func (s *Service) TurnOffTwoFactor(ctx context.Context, address string, user User, password, code string) error {
	if err := s.confirmWithCode(ctx, address, user, password, code); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE users SET totp_secret = NULL, totp_last_step = 0 WHERE id = ?", user.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM recovery_codes WHERE user_id = ?", user.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// NewRecoveryCodes replaces all recovery codes of a user, used or not.
func (s *Service) NewRecoveryCodes(ctx context.Context, address string, user User, password, code string) ([]string, error) {
	if err := s.confirmWithCode(ctx, address, user, password, code); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	codes, err := newRecoveryCodes(ctx, tx, user)
	if err != nil {
		return nil, err
	}
	return codes, tx.Commit()
}

// confirmWithCode checks the password and a two-factor code of a signed-in
// user, before a change to two-factor codes themselves.
func (s *Service) confirmWithCode(ctx context.Context, address string, user User, password, code string) error {
	if err := s.Confirm(ctx, address, user, password); err != nil {
		return err
	}
	var sealed []byte
	if err := s.db.QueryRowContext(ctx, "SELECT totp_secret FROM users WHERE id = ?", user.ID).Scan(&sealed); err != nil {
		return err
	}
	if sealed == nil {
		return ErrTwoFactorOff
	}
	return s.checkCode(ctx, user, sealed, code)
}

// ConfirmFully checks the password of a signed-in user once more, and a
// two-factor code as well if they use them. It guards what is worth as much
// as the account itself, such as a backup of everything IBRAMENU keeps.
func (s *Service) ConfirmFully(ctx context.Context, address string, user User, password, code string) error {
	err := s.confirmWithCode(ctx, address, user, password, code)
	if errors.Is(err, ErrTwoFactorOff) {
		return nil // the password was right, and there are no codes to ask for
	}
	return err
}

// checkCode accepts the current code of the authenticator app, or a recovery
// code that has not been used. Either works only once. Wrong codes are counted
// for the account, and slowed down like wrong passwords: this only starts
// after the right password, so a stranger cannot make the owner wait.
func (s *Service) checkCode(ctx context.Context, user User, sealed []byte, code string) error {
	now := s.now()
	if wait := s.codes.startAccount(user.ID, now); wait > 0 {
		return TooManyAttempts{wait}
	}
	code = plainCode(code)
	if len(code) == codeDigits && strings.Trim(code, "0123456789") == "" {
		secret, err := s.box.Open(sealed, secretPurpose(user))
		if err != nil {
			return fmt.Errorf("read the two-factor secret (ibramenu reset-password turns two-factor codes off): %w", err)
		}
		var last int64
		if err := s.db.QueryRowContext(ctx, "SELECT totp_last_step FROM users WHERE id = ?", user.ID).Scan(&last); err != nil {
			return err
		}
		step, ok := matchingStep([]byte(secret), code, now, last)
		if !ok {
			return ErrWrongTwoFactor
		}
		// Two requests with the same code at the same moment: only one changes the row.
		result, err := s.db.ExecContext(ctx, "UPDATE users SET totp_last_step = ? WHERE id = ? AND totp_last_step < ?", step, user.ID, step)
		if err != nil {
			return err
		}
		if changed, err := result.RowsAffected(); err != nil {
			return err
		} else if changed == 0 {
			return ErrWrongTwoFactor
		}
	} else {
		result, err := s.db.ExecContext(ctx, "UPDATE recovery_codes SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL",
			now.Unix(), user.ID, recoveryHash(code))
		if err != nil {
			return err
		}
		if changed, err := result.RowsAffected(); err != nil {
			return err
		} else if changed == 0 {
			return ErrWrongTwoFactor
		}
		// The owner should see this: it is them without their phone, or someone who found the codes.
		left := 0
		if account, err := s.Account(ctx, user); err == nil {
			left = account.RecoveryCodesLeft
		}
		detail := fmt.Sprintf("ok, %d left", left)
		slog.Info("audit", "user", user.Name, "action", "use recovery code", "target", "IBRAMENU", "result", detail)
		if err := store.Record(ctx, s.db, user.Name, "use recovery code", "IBRAMENU", detail); err != nil {
			slog.Error("the audit log could not be written", "error", err)
		}
	}
	s.codes.succeededKey(accountKey(user.ID))
	return nil
}

// matchingStep returns the 30-second step whose code this is. The step before
// and after the current one count too, for clocks that differ a little and for
// someone who types slowly. Steps up to after are refused, because their codes
// may have been used already.
func matchingStep(secret []byte, code string, now time.Time, after int64) (int64, bool) {
	current := now.Unix() / codeStep
	for step := current - 1; step <= current+1; step++ {
		if step > after && subtle.ConstantTimeCompare([]byte(totp(secret, step)), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// totp is the code of RFC 6238 for one 30-second step.
func totp(secret []byte, step int64) string {
	mac := hmac.New(sha1.New, secret)
	binary.Write(mac, binary.BigEndian, step)
	sum := mac.Sum(nil)
	at := sum[len(sum)-1] & 0x0f
	number := binary.BigEndian.Uint32(sum[at:at+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", codeDigits, number%1_000_000)
}

// newRecoveryCodes replaces the recovery codes of a user. A code has 60 random
// bits, which cannot be guessed, so a plain hash is enough to keep it.
func newRecoveryCodes(ctx context.Context, tx *sql.Tx, user User) ([]string, error) {
	if _, err := tx.ExecContext(ctx, "DELETE FROM recovery_codes WHERE user_id = ?", user.ID); err != nil {
		return nil, err
	}
	codes := make([]string, recoveryCodes)
	for i := range codes {
		text := rand.Text() // letters and digits that are hard to mix up
		codes[i] = text[:4] + "-" + text[4:8] + "-" + text[8:12]
		if _, err := tx.ExecContext(ctx, "INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?)", user.ID, recoveryHash(plainCode(codes[i]))); err != nil {
			return nil, err
		}
	}
	return codes, nil
}

func recoveryHash(code string) []byte {
	sum := sha256.Sum256([]byte("recovery code " + code))
	return sum[:]
}

// secretPurpose ties an encrypted secret to its user, so it cannot be moved to another row.
func secretPurpose(user User) string {
	return fmt.Sprintf("two-factor secret of user %d", user.ID)
}
