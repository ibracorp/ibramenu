package pbs

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
)

// Connection is a Proxmox Backup Server that IBRAMENU can read. It never
// includes the secret of the token.
type Connection struct {
	ID      int64  `json:"id"`
	Address string `json:"address"`
	TokenID string `json:"tokenId"`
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
	// AllowMore accepts a token that can do more than read.
	AllowMore bool
}

// Service keeps the connections to Proxmox Backup Servers.
type Service struct {
	db  *sql.DB
	box *secrets.Box
}

// NewService returns a Service. box encrypts the secrets of the tokens.
func NewService(db *sql.DB, box *secrets.Box) *Service { return &Service{db: db, box: box} }

// Add checks a server and its token, and saves the connection. It returns
// proxmox.Untrusted or MoreThanRead when the person has to confirm
// something first.
func (s *Service) Add(ctx context.Context, in Request) (Connection, error) {
	address, err := proxmox.CleanAddressWithPort(in.Address, "8007")
	if err != nil {
		return Connection{}, ErrAddress
	}
	tokenID, secret := strings.TrimSpace(in.TokenID), strings.TrimSpace(in.Secret)
	if !proxmox.ValidTokenID(tokenID) {
		return Connection{}, ErrTokenID
	}
	if !proxmox.ValidSecret(secret) {
		return Connection{}, ErrSecret
	}
	fingerprint := strings.ToUpper(strings.TrimSpace(in.Fingerprint))
	if fingerprint != "" && !proxmox.ValidFingerprint(fingerprint) {
		return Connection{}, proxmox.ErrFingerprint
	}
	var exists bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pbs_connections WHERE address = ?)", address).Scan(&exists); err != nil {
		return Connection{}, err
	} else if exists {
		return Connection{}, ErrExists
	}

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client := newClient(address, tokenID, secret, fingerprint)
	defer client.close()
	// Reading the version needs no token, so a wrong token shows up with the
	// privileges, after the certificate is settled.
	version, err := client.version(ctx)
	if err != nil {
		return Connection{}, err
	}
	reading, changing, err := client.rights(ctx)
	if err != nil {
		return Connection{}, err
	}
	if len(reading)+len(changing) == 0 {
		return Connection{}, ErrNoRights
	}
	if len(changing) > 0 && !in.AllowMore {
		return Connection{}, MoreThanRead{changing}
	}

	result, err := s.db.ExecContext(ctx,
		"INSERT INTO pbs_connections (address, token_id, secret, fingerprint, created_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT DO NOTHING",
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

// purpose ties an encrypted secret to its server, so it cannot be made to go
// to another address by changing the database.
func purpose(address string) string { return "pbs:" + address }

// List returns all connections, and asks each server whether it answers.
func (s *Service) List(ctx context.Context) ([]Connection, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, address, token_id, fingerprint FROM pbs_connections ORDER BY address")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	connections := []Connection{}
	for rows.Next() {
		var c Connection
		if err := rows.Scan(&c.ID, &c.Address, &c.TokenID, &c.Fingerprint); err != nil {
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
				defer client.close()
				// The version is public, so the token is checked as well.
				if c.Version, err = client.version(ctx); err == nil {
					_, _, err = client.rights(ctx)
				}
			}
			if err = saved(err); err != nil {
				c.Version, c.Problem = "", problemText(err, c.Address)
				c.CertChanged = errors.Is(err, proxmox.ErrCertChanged)
			}
		})
	}
	wg.Wait()
	return connections, nil
}

// problemText is what a person is told about err.
func problemText(err error, address string) string {
	if ForPerson(err) {
		return err.Error()
	}
	slog.Error("a Proxmox Backup Server did not answer as expected", "address", address, "error", err)
	return "Something went wrong. The server's log has the details."
}

// client returns a client for a saved connection.
func (s *Service) client(ctx context.Context, id int64) (*client, error) {
	var address, tokenID, fingerprint string
	var sealed []byte
	err := s.db.QueryRowContext(ctx, "SELECT address, token_id, secret, fingerprint FROM pbs_connections WHERE id = ?", id).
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
	return newClient(address, tokenID, secret, fingerprint), nil
}

// saved explains an error of a saved connection. Its certificate was either
// confirmed or trusted when it was added, so an untrusted one means a change.
func saved(err error) error {
	if errors.As(err, new(proxmox.Untrusted)) {
		return proxmox.ErrCertChanged
	}
	return err
}

// SeenCertificate says which certificate a connected server shows now. It
// sends nothing to the server, and no token.
func (s *Service) SeenCertificate(ctx context.Context, id int64) (proxmox.Certificate, error) {
	var address, fingerprint string
	err := s.db.QueryRowContext(ctx, "SELECT address, fingerprint FROM pbs_connections WHERE id = ?", id).Scan(&address, &fingerprint)
	if errors.Is(err, sql.ErrNoRows) {
		return proxmox.Certificate{}, ErrNotFound
	} else if err != nil {
		return proxmox.Certificate{}, err
	}
	return proxmox.SeenCertificate(ctx, address, fingerprint)
}

// ConfirmCertificate makes the certificate that a connected server shows
// now the one IBRAMENU accepts for it, and returns the server's address.
// confirmed is the fingerprint the administrator saw and compared. The
// saved token is only sent to a server with exactly that certificate, and
// the change is only kept if that server accepts the token.
func (s *Service) ConfirmCertificate(ctx context.Context, id int64, confirmed string) (string, error) {
	var address, tokenID, fingerprint string
	var sealed []byte
	err := s.db.QueryRowContext(ctx, "SELECT address, token_id, secret, fingerprint FROM pbs_connections WHERE id = ?", id).
		Scan(&address, &tokenID, &sealed, &fingerprint)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	} else if err != nil {
		return "", err
	}
	pin, err := proxmox.PinFor(ctx, address, fingerprint, confirmed)
	if err != nil {
		return "", err
	}
	secret, err := s.box.Open(sealed, purpose(address))
	if err != nil {
		return "", ErrUnsealed
	}
	client := newClient(address, tokenID, secret, pin)
	defer client.close()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// The version is public, so the token is checked with its privileges.
	if _, err = client.version(ctx); err == nil {
		_, _, err = client.rights(ctx)
	}
	switch {
	case errors.Is(err, ErrRefused):
		return "", proxmox.ErrCertToken
	case errors.Is(err, proxmox.ErrCertChanged), errors.As(err, new(proxmox.Untrusted)):
		return "", proxmox.ErrCertMoved
	case err != nil:
		return "", err
	}
	_, err = s.db.ExecContext(ctx, "UPDATE pbs_connections SET fingerprint = ? WHERE id = ?", pin, id)
	return address, err
}

// Remove forgets a connection and its token, and returns its address.
func (s *Service) Remove(ctx context.Context, id int64) (string, error) {
	var address string
	err := s.db.QueryRowContext(ctx, "DELETE FROM pbs_connections WHERE id = ? RETURNING address", id).Scan(&address)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return address, err
}
