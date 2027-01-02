package proxmox

import (
	"context"
	"crypto/tls"
	"errors"
	"strings"
	"time"
)

var (
	ErrCertSame  = errors.New("This server still shows the certificate you confirmed, so there's nothing to confirm.")
	ErrCertMoved = errors.New("The server now shows a different certificate from the one on this page. Check the new fingerprint, then confirm again.")
	ErrCertToken = errors.New("The server with the new certificate rejected the saved token, so this isn't the server IBRAMENU knew, or it was reinstalled. If you reinstalled it, remove the connection and add it again.")
)

// Certificate is what a server at an address shows now, for an administrator
// who has to decide whether it is still their server.
type Certificate struct {
	// Fingerprint is the SHA-256 fingerprint of the certificate, in the form
	// in which Proxmox shows it.
	Fingerprint string `json:"fingerprint"`
	// Trusted says that the system trusts the certificate, as it does one
	// from Let's Encrypt. Nothing needs comparing then, and it is not pinned,
	// because such certificates are renewed every few months.
	Trusted bool `json:"trusted"`
	// Changed is false if the server shows what was confirmed before.
	Changed bool `json:"changed"`
	// Was is the fingerprint that was confirmed before, if any.
	Was string `json:"was,omitempty"`
}

// SeenCertificate connects to a server of the Proxmox family without
// sending anything, and says which certificate it shows. pinned is the
// fingerprint that was confirmed for it, or "".
func SeenCertificate(ctx context.Context, address, pinned string) (Certificate, error) {
	fingerprint, err := fetchFingerprint(ctx, address)
	if err != nil {
		return Certificate{}, Unreachable{address, errors.New("no connection")}
	}
	seen := Certificate{Fingerprint: fingerprint, Trusted: systemTrusts(ctx, address), Was: pinned}
	seen.Changed = pinned != fingerprint
	if pinned == "" {
		seen.Changed = !seen.Trusted
	}
	return seen, nil
}

// PinFor checks the certificate that an administrator confirmed against the
// one the server shows at this moment, and returns what to save for the
// connection: the fingerprint, or "" for a certificate the system trusts.
func PinFor(ctx context.Context, address, pinned, confirmed string) (string, error) {
	confirmed = strings.ToUpper(strings.TrimSpace(confirmed))
	if !fingerprintPattern.MatchString(confirmed) {
		return "", ErrFingerprint
	}
	seen, err := SeenCertificate(ctx, address, pinned)
	switch {
	case err != nil:
		return "", err
	case !seen.Changed:
		return "", ErrCertSame
	case seen.Fingerprint != confirmed:
		return "", ErrCertMoved
	case seen.Trusted:
		return "", nil
	}
	return confirmed, nil
}

// systemTrusts reports whether the system accepts the certificate of the
// server at address for its name. Nothing is sent.
func systemTrusts(ctx context.Context, address string) bool {
	dialer := tls.Dialer{Config: &tls.Config{MinVersion: tls.VersionTLS12}}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := dialer.DialContext(ctx, "tcp", strings.TrimPrefix(address, "https://"))
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// SeenCertificate says which certificate a connected server shows now. It
// sends nothing to the server, and no token.
func (s *Service) SeenCertificate(ctx context.Context, id int64) (Certificate, error) {
	c, err := s.connection(ctx, id)
	if err != nil {
		return Certificate{}, err
	}
	return SeenCertificate(ctx, c.Address, c.Fingerprint)
}

// ConfirmCertificate makes the certificate that a connected server shows
// now the one IBRAMENU accepts for it. confirmed is the fingerprint the
// administrator saw and compared. The saved token is only sent to a server
// with exactly that certificate, and the change is only kept if that server
// accepts the token. Everything else about the connection stays: its other
// tokens, its history and the jobs that are running.
func (s *Service) ConfirmCertificate(ctx context.Context, id int64, confirmed string) (Connection, error) {
	c, err := s.connection(ctx, id)
	if err != nil {
		return Connection{}, err
	}
	pin, err := PinFor(ctx, c.Address, c.Fingerprint, confirmed)
	if err != nil {
		return Connection{}, err
	}
	var sealed []byte
	if err := s.db.QueryRowContext(ctx, "SELECT secret FROM proxmox_connections WHERE id = ?", id).Scan(&sealed); err != nil {
		return Connection{}, err
	}
	secret, err := s.box.Open(sealed, purpose(c.Address))
	if err != nil {
		return Connection{}, ErrUnsealed
	}
	client := NewClient(c.Address, c.TokenID, secret, pin)
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	switch c.Version, err = client.Version(ctx); {
	case errors.Is(err, ErrRefused):
		return Connection{}, ErrCertToken
	case errors.Is(err, ErrCertChanged), errors.As(err, new(Untrusted)):
		return Connection{}, ErrCertMoved // it changed again in this very moment
	case err != nil:
		return Connection{}, err
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE proxmox_connections SET fingerprint = ? WHERE id = ?", pin, id); err != nil {
		return Connection{}, err
	}
	c.Fingerprint = pin
	return c, nil
}
