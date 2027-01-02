// Package trust holds the identity keys and the pinned TLS settings that the
// agent and the server use to recognise each other.
//
// There is no certificate authority. Each side has one Ed25519 key, and the
// other side remembers the fingerprint of its public half. The certificates
// only carry the keys, so their names and dates are never checked.
package trust

import (
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"regexp"
	"time"
)

// NewKey makes a new identity key.
func NewKey() (ed25519.PrivateKey, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	return key, err
}

// Pin returns the fingerprint of a public key, in the form that curl's
// --pinnedpubkey option takes: "sha256//" and the base64 SHA-256 of the key.
func Pin(pub crypto.PublicKey) (string, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(der)
	return "sha256//" + base64.StdEncoding.EncodeToString(sum[:]), nil
}

// PinOfCert returns the fingerprint of the key in a certificate.
func PinOfCert(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return "sha256//" + base64.StdEncoding.EncodeToString(sum[:])
}

// SamePin compares two fingerprints without leaking where they differ.
func SamePin(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// Certificate wraps a key in a self-signed certificate for TLS.
func Certificate(key ed25519.PrivateKey, name string) (tls.Certificate, error) {
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(50, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

// ClientConfig is the agent's TLS setting. It accepts only a server whose
// key has the pinned fingerprint, and checks that before any request is sent.
func ClientConfig(cert tls.Certificate, serverPin string) *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		// The usual name and authority checks do not apply to a pinned key.
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("the server sent no certificate")
			}
			if !SamePin(PinOfCert(cs.PeerCertificates[0]), serverPin) {
				return errors.New("the server's key does not match the pinned fingerprint")
			}
			return nil
		},
	}
}

// ServerConfig is the server's TLS setting for the agent port. A client that
// presents a key must prove that it holds it. Which keys are known is decided
// per request. A client without a key gets only the public pages, such as
// the installer download.
func ServerConfig(cert tls.Certificate) *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.RequestClientCert,
	}
}

// EncodeKey writes a key as PEM text.
func EncodeKey(key ed25519.PrivateKey) (string, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), nil
}

// DecodeKey reads a key that EncodeKey wrote.
func DecodeKey(text string) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("there is no key in the text")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("it is another kind of key")
	}
	return key, nil
}

// SaveKey writes a key to a new file that only its owner can read. It never
// replaces a file.
func SaveKey(path string, key ed25519.PrivateKey) error {
	text, err := EncodeKey(key)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.WriteString(text); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// LoadKey reads a key written by SaveKey.
func LoadKey(path string) (ed25519.PrivateKey, error) {
	// Root reads it too, for "ibramenu-agent server", from a folder that
	// is not root's: a link there is not followed.
	raw, err := ReadPlain(path)
	if err != nil {
		return nil, err
	}
	key, err := DecodeKey(string(raw))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return key, nil
}

var pinRE = regexp.MustCompile(`^sha256//[A-Za-z0-9+/]{43}=$`)

// ValidPin reports whether text has the form of a fingerprint.
func ValidPin(text string) bool { return pinRE.MatchString(text) }
