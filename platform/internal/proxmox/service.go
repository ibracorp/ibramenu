package proxmox

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/guard"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
)

var (
	ErrExists   = errors.New("This Proxmox server is already connected.")
	ErrNotFound = errors.New("This connection no longer exists.")
	ErrUnsealed = errors.New("Couldn't read the saved token. Remove this connection and add it again.")
)

// CanChange says that a token has rights beyond reading, which IBRAMENU does
// not need yet. The person can decide to use it anyway.
type CanChange struct{ Rights []string }

func (e CanChange) Error() string { return "This token can do more than read." }

// ForPerson reports whether the text of an error is meant for the person, and
// is safe to show them.
func ForPerson(err error) bool {
	for _, known := range []error{ErrAddress, ErrTokenID, ErrSecret, ErrFingerprint, ErrRefused, ErrNoRights, ErrForbidden,
		ErrNotProxmox, ErrCertChanged, ErrExists, ErrNotFound, ErrUnsealed, ErrActionForbidden, ErrNoPower, ErrActionsOff,
		ErrAction, ErrNoGuest, ErrTemplate, ErrBusy, ErrNotRunning, ErrRunning, ErrNodeOff,
		ErrSetupLevels, ErrSetupGuests, ErrSetupStorage, ErrSetupCode, ErrCodeNoLook, ErrCodeEmpty,
		ErrSnapshotName, ErrDescription, ErrNoSnapshot, ErrSnapshotExists, ErrConfirm, ErrNoStorage, ErrBackupMode,
		ErrOwnRollback, ErrOwnStopBackup, ErrNotStoppable, ErrJobEnded, ErrJobStarting, ErrCertSame, ErrCertMoved, ErrCertToken} {
		if errors.Is(err, known) {
			return true
		}
	}
	return errors.As(err, new(Unreachable)) || errors.As(err, new(Untrusted)) || errors.As(err, new(CanChange)) ||
		errors.As(err, new(Declined)) || errors.As(err, new(MoreThanNeeded)) || errors.As(err, new(MissingRight)) || errors.As(err, new(CreateProblem)) ||
		errors.As(err, new(CantSnapshot)) || errors.As(err, new(InstallRunning))
}

// Connection is a Proxmox server that IBRAMENU can read. It never includes the
// secret of the token.
type Connection struct {
	ID      int64  `json:"id"`
	Address string `json:"address"`
	TokenID string `json:"tokenId"`
	// ActionTokenID is the second token, which may change things. Without
	// it, IBRAMENU can only read this server.
	ActionTokenID string `json:"actionTokenId,omitempty"`
	// CreateTokenID is the third token, which may create guests.
	CreateTokenID string `json:"createTokenId,omitempty"`
	// Fingerprint is the certificate the administrator confirmed, if any.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Version is filled in when the server answers, and Problem when it does not.
	Version string `json:"version,omitempty"`
	Problem string `json:"problem,omitempty"`
	// CertChanged says that the problem is a certificate other than the one
	// that was confirmed, which an administrator can confirm anew.
	CertChanged bool `json:"certChanged,omitempty"`
}

// Request is what a person enters to connect a server.
type Request struct {
	Address, TokenID, Secret string
	// Fingerprint confirms a certificate that the system does not trust.
	Fingerprint string
	// AllowChanges accepts a token that can do more than read.
	AllowChanges bool
	// Code is a setup code, in place of TokenID and Secret.
	Code string
}

// Service keeps the connections to Proxmox servers.
type Service struct {
	db  *sql.DB
	box *secrets.Box
	// jobStrikes counts how often following each job crashed in a row.
	jobStrikes guard.Strikes
	// addresses remembers the hardware addresses of each connection's guests.
	addresses guestAddresses
	// snapshotChecks remembers which guests Proxmox cannot take a snapshot of.
	snapshotChecks snapshotChecks
	// OwnGuest reports whether IBRAMENU itself appears to run in a guest of
	// a connection. Nil means that nobody can tell. Set it before the
	// service is used.
	OwnGuest func(ctx context.Context, connection int64, guest int) bool
	// Installing reports whether a guest is a Linux server on which
	// IBRAMENU is installing updates right now, and names that server.
	// Nil: nothing is known about Linux servers.
	Installing func(ctx context.Context, connection int64, guest int) (server string, busy bool)
}

// NewService returns a Service. box encrypts the secrets of the tokens.
func NewService(db *sql.DB, box *secrets.Box) *Service { return &Service{db: db, box: box} }

// Secrets returns what encrypts the tokens, for the other kinds of server
// that IBRAMENU keeps a token for.
func (s *Service) Secrets() *secrets.Box { return s.box }

// ValidTokenID and ValidSecret report whether a token of the Proxmox family
// has the form it should have. ValidFingerprint does so for a certificate.
func ValidTokenID(tokenID string) bool {
	return len(tokenID) <= 200 && tokenIDPattern.MatchString(tokenID)
}
func ValidSecret(secret string) bool           { return validSecret(secret) }
func ValidFingerprint(fingerprint string) bool { return fingerprintPattern.MatchString(fingerprint) }

var (
	ErrFingerprint     = errors.New("The certificate fingerprint is incomplete.")
	fingerprintPattern = regexp.MustCompile(`^([0-9A-F]{2}:){31}[0-9A-F]{2}$`)
)

// Add checks a server and its token, and saves the connection. It returns
// Untrusted or CanChange when the person has to confirm something first.
func (s *Service) Add(ctx context.Context, in Request) (Connection, error) {
	address, err := CleanAddress(in.Address)
	if err != nil {
		return Connection{}, err
	}
	tokenID, secret := strings.TrimSpace(in.TokenID), strings.TrimSpace(in.Secret)
	var code SetupCode
	if strings.TrimSpace(in.Code) != "" {
		if code, err = ParseSetupCode(in.Code); err != nil {
			return Connection{}, err
		}
		if code.Look.ID == "" {
			return Connection{}, ErrCodeNoLook
		}
		tokenID, secret = code.Look.ID, code.Look.Secret
	}
	if len(tokenID) > 200 || !tokenIDPattern.MatchString(tokenID) {
		return Connection{}, ErrTokenID
	}
	if !validSecret(secret) {
		return Connection{}, ErrSecret
	}
	fingerprint := strings.ToUpper(strings.TrimSpace(in.Fingerprint))
	if fingerprint != "" && !fingerprintPattern.MatchString(fingerprint) {
		return Connection{}, ErrFingerprint
	}
	var exists bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM proxmox_connections WHERE address = ?)", address).Scan(&exists); err != nil {
		return Connection{}, err
	} else if exists {
		return Connection{}, ErrExists
	}

	client := NewClient(address, tokenID, secret, fingerprint)
	defer func() { client.Close() }()
	version, err := client.Version(ctx)
	// The setup command read the certificate on the node itself. If the server
	// shows exactly that one, the person does not have to compare it by eye.
	// A certificate that the system trusts is not pinned, because such
	// certificates are renewed every few months.
	var untrusted Untrusted
	if fingerprint == "" && code.Fingerprint != "" && errors.As(err, &untrusted) && untrusted.Fingerprint == code.Fingerprint {
		fingerprint = code.Fingerprint
		client.Close()
		client = NewClient(address, tokenID, secret, fingerprint)
		version, err = client.Version(ctx)
	}
	if err != nil {
		return Connection{}, err
	}
	reading, changing, err := client.Rights(ctx)
	if err != nil {
		return Connection{}, err
	}
	if len(reading)+len(changing) == 0 {
		return Connection{}, ErrNoRights
	}
	if len(changing) > 0 && !in.AllowChanges {
		return Connection{}, CanChange{changing}
	}

	result, err := s.db.ExecContext(ctx,
		"INSERT INTO proxmox_connections (address, token_id, secret, fingerprint, created_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT DO NOTHING",
		address, tokenID, s.box.Seal(secret, purpose(address)), fingerprint, time.Now().Unix())
	if err != nil {
		return Connection{}, err
	}
	if added, err := result.RowsAffected(); err != nil {
		return Connection{}, err
	} else if added == 0 {
		return Connection{}, ErrExists
	}
	id, err := result.LastInsertId()
	return Connection{ID: id, Address: address, TokenID: tokenID, Fingerprint: fingerprint, Version: version}, err
}

func validSecret(secret string) bool {
	return secret != "" && len(secret) <= 200 && !strings.ContainsFunc(secret, func(r rune) bool { return r <= ' ' || r > '~' })
}

// purpose ties an encrypted secret to its server, so it cannot be made to go
// to another address by changing the database.
func purpose(address string) string { return "proxmox:" + address }

// List returns all connections, and asks each server whether it answers.
func (s *Service) List(ctx context.Context) ([]Connection, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, address, token_id, action_token_id, create_token_id, fingerprint FROM proxmox_connections ORDER BY address")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	connections := []Connection{}
	for rows.Next() {
		var c Connection
		if err := rows.Scan(&c.ID, &c.Address, &c.TokenID, &c.ActionTokenID, &c.CreateTokenID, &c.Fingerprint); err != nil {
			return nil, err
		}
		connections = append(connections, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := range connections {
		wg.Go(func() {
			c := &connections[i]
			client, err := s.client(ctx, c.ID)
			if err == nil {
				defer client.Close()
				c.Version, err = client.Version(ctx)
			}
			err = saved(err)
			c.CertChanged = errors.Is(err, ErrCertChanged)
			if ForPerson(err) {
				c.Problem = err.Error()
			} else if err != nil {
				c.Problem = "Something went wrong. The server's log has the details."
				slog.Error("a Proxmox connection could not be checked", "address", c.Address, "error", err)
			}
		})
	}
	wg.Wait()
	return connections, nil
}

// Inventory reads what a connected server holds.
func (s *Service) Inventory(ctx context.Context, id int64) (Inventory, error) {
	client, err := s.client(ctx, id)
	if err != nil {
		return Inventory{}, err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	inventory, err := client.Inventory(ctx)
	return inventory, saved(err)
}

// client returns a client for a saved connection.
func (s *Service) client(ctx context.Context, id int64) (*Client, error) {
	var address, tokenID, fingerprint string
	var sealed []byte
	err := s.db.QueryRowContext(ctx, "SELECT address, token_id, secret, fingerprint FROM proxmox_connections WHERE id = ?", id).
		Scan(&address, &tokenID, &sealed, &fingerprint)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	secret, err := s.box.Open(sealed, purpose(address))
	if err != nil {
		return nil, ErrUnsealed
	}
	return NewClient(address, tokenID, secret, fingerprint), nil
}

// saved explains an error of a saved connection. Its certificate was either
// confirmed or trusted when it was added, so an untrusted one means a change.
func saved(err error) error {
	if errors.As(err, new(Untrusted)) {
		return ErrCertChanged
	}
	return err
}

// Remove forgets a connection and its token, and returns its address.
func (s *Service) Remove(ctx context.Context, id int64) (string, error) {
	var address string
	err := s.db.QueryRowContext(ctx, "DELETE FROM proxmox_connections WHERE id = ? RETURNING address", id).Scan(&address)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return address, err
}
