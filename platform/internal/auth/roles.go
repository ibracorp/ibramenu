package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"strings"
)

// Role is what a person may do in IBRAMENU.
type Role string

const (
	// Viewer sees everything and changes nothing but their own sign-in.
	Viewer Role = "viewer"
	// Operator also runs the servers that are connected: starts and stops
	// guests and containers, takes snapshots and backups, installs updates.
	Operator Role = "operator"
	// Admin also deletes things, connects servers, and decides who has an account.
	Admin Role = "admin"
)

var rank = map[Role]int{Viewer: 1, Operator: 2, Admin: 3}

// Allows reports whether someone with role r may do what needs the role need.
// A role that does not exist allows nothing and is never enough.
func (r Role) Allows(need Role) bool {
	return rank[r] > 0 && rank[need] > 0 && rank[r] >= rank[need]
}

// Word is the role as a page or a message names it.
func (r Role) Word() string {
	switch r {
	case Admin:
		return "an administrator"
	case Operator:
		return "an operator"
	}
	return "a viewer"
}

// These errors are written for the administrator who manages the accounts.
var (
	ErrNoUser    = errors.New("That account no longer exists.")
	ErrNameTaken = errors.New("There's already an account with that name.")
	ErrRole      = errors.New("The role must be administrator, operator or viewer.")
	ErrOwnRole   = errors.New("You can't change your own role. Ask another administrator.")
	ErrOwnRemove = errors.New("You can't remove your own account. Ask another administrator.")
	ErrOwnReset  = errors.New("To change your own password, use the Account page.")
	ErrLastAdmin = errors.New("IBRAMENU needs at least one administrator.")
)

// Person is an account as the list of accounts shows it.
type Person struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Role      Role   `json:"role"`
	TwoFactor bool   `json:"twoFactor"`
	CreatedAt int64  `json:"createdAt"`
}

// People lists every account, oldest first.
func (s *Service) People(ctx context.Context) ([]Person, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, name, role, totp_secret IS NOT NULL, created_at FROM users ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	people := []Person{}
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.ID, &p.Name, &p.Role, &p.TwoFactor, &p.CreatedAt); err != nil {
			return nil, err
		}
		people = append(people, p)
	}
	return people, rows.Err()
}

// AddPerson creates an account. The administrator chooses its first
// password and passes it on; the person changes it on the Account page.
func (s *Service) AddPerson(ctx context.Context, name string, role Role, password string) (Person, error) {
	name = strings.TrimSpace(name)
	if err := checkName(name); err != nil {
		return Person{}, err
	}
	if rank[role] == 0 {
		return Person{}, ErrRole
	}
	if err := checkPassword(password); err != nil {
		return Person{}, err
	}
	now := s.now().Unix()
	// The name is compared without regard to capitals, as at sign-in.
	result, err := s.db.ExecContext(ctx,
		"INSERT INTO users (name, password_hash, created_at, role) SELECT ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM users WHERE name = ?)",
		name, hashPassword(password), now, string(role), name)
	if err != nil {
		return Person{}, err
	}
	if added, err := result.RowsAffected(); err != nil {
		return Person{}, err
	} else if added == 0 {
		return Person{}, ErrNameTaken
	}
	id, err := result.LastInsertId()
	return Person{ID: id, Name: name, Role: role, CreatedAt: now}, err
}

// SetRole changes what a person may do. It counts from their next request
// on: every request reads the role again. Nobody changes their own role, so
// an administrator can't lock themselves out by mistake.
func (s *Service) SetRole(ctx context.Context, actor User, id int64, role Role) (Person, error) {
	if rank[role] == 0 {
		return Person{}, ErrRole
	}
	if id == actor.ID {
		return Person{}, ErrOwnRole
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Person{}, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE users SET role = ? WHERE id = ?", string(role), id)
	if err != nil {
		return Person{}, err
	}
	if changed, err := result.RowsAffected(); err != nil {
		return Person{}, err
	} else if changed == 0 {
		return Person{}, ErrNoUser
	}
	if err := adminLeft(ctx, tx); err != nil {
		return Person{}, err
	}
	var p Person
	if err := tx.QueryRowContext(ctx, "SELECT id, name, role, totp_secret IS NOT NULL, created_at FROM users WHERE id = ?", id).
		Scan(&p.ID, &p.Name, &p.Role, &p.TwoFactor, &p.CreatedAt); err != nil {
		return Person{}, err
	}
	return p, tx.Commit()
}

// RemovePerson deletes an account and ends its sessions. It returns the
// account's name, for the audit log.
func (s *Service) RemovePerson(ctx context.Context, actor User, id int64) (string, error) {
	if id == actor.ID {
		return "", ErrOwnRemove
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var name string
	err = tx.QueryRowContext(ctx, "SELECT name FROM users WHERE id = ?", id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoUser
	} else if err != nil {
		return "", err
	}
	// Sessions and recovery codes go with the account.
	if _, err := tx.ExecContext(ctx, "DELETE FROM users WHERE id = ?", id); err != nil {
		return "", err
	}
	if err := adminLeft(ctx, tx); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	s.mu.Lock()
	delete(s.pending, id)
	s.mu.Unlock()
	return name, nil
}

// ResetPerson gives someone else's account a new password, for a person who
// forgot theirs or lost their phone. Like "ibramenu reset-password", it
// turns their two-factor codes off and signs them out everywhere. It returns
// the account's name, for the audit log.
func (s *Service) ResetPerson(ctx context.Context, actor User, id int64, password string) (string, error) {
	if id == actor.ID {
		return "", ErrOwnReset
	}
	if err := checkPassword(password); err != nil {
		return "", err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var name string
	err = tx.QueryRowContext(ctx, "SELECT name FROM users WHERE id = ?", id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoUser
	} else if err != nil {
		return "", err
	}
	if err := resetAccount(ctx, tx, id, password); err != nil {
		return "", err
	}
	return name, tx.Commit()
}

// adminLeft refuses a change that would leave IBRAMENU without anyone who
// may do everything.
func adminLeft(ctx context.Context, tx *sql.Tx) error {
	var admins int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE role = ?", string(Admin)).Scan(&admins); err != nil {
		return err
	}
	if admins == 0 {
		return ErrLastAdmin
	}
	return nil
}

// resetAccount sets a password, turns two-factor codes off and ends every session.
func resetAccount(ctx context.Context, tx *sql.Tx, id int64, password string) error {
	if _, err := tx.ExecContext(ctx, "UPDATE users SET password_hash = ?, totp_secret = NULL, totp_last_step = 0 WHERE id = ?", hashPassword(password), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM recovery_codes WHERE user_id = ?", id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", id)
	return err
}

// ResetPassword gives an account a new random password, turns its two-factor
// codes off and signs it out everywhere. It is for someone with access to the
// server who cannot sign in any more, because they forgot the password or lost
// the phone and the recovery codes. Whoever can run it can read the database
// and the key file, so two-factor codes would not keep them out anyway.
//
// name chooses the account. Without one it is the first administrator, who
// can then reset everyone else from the web interface. twoFactorOff says
// whether two-factor codes were on.
func ResetPassword(ctx context.Context, db *sql.DB, name string) (account, password string, twoFactorOff bool, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", false, err
	}
	defer tx.Rollback()
	var id int64
	if name = strings.TrimSpace(name); name != "" {
		err = tx.QueryRowContext(ctx, "SELECT id, name, totp_secret IS NOT NULL FROM users WHERE name = ?", name).Scan(&id, &account, &twoFactorOff)
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", false, errors.New("there is no account with that name")
		}
	} else {
		err = tx.QueryRowContext(ctx, "SELECT id, name, totp_secret IS NOT NULL FROM users WHERE role = ? ORDER BY id LIMIT 1", string(Admin)).
			Scan(&id, &account, &twoFactorOff)
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", false, errors.New("there is no administrator yet: start IBRAMENU and use the setup code")
		}
	}
	if err != nil {
		return "", "", false, err
	}
	password = rand.Text()
	if err := resetAccount(ctx, tx, id, password); err != nil {
		return "", "", false, err
	}
	return account, password, twoFactorOff, tx.Commit()
}
