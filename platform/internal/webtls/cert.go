// Package webtls gives the web interface HTTPS: a certificate that IBRAMENU
// makes for itself or that the owner supplies, and a port that answers both
// HTTPS and plain HTTP, so that an existing address keeps working.
package webtls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// lifetime is how long a certificate that IBRAMENU makes is valid. Apple's
	// systems refuse to trust one that is valid for longer than 825 days.
	lifetime = 825 * 24 * time.Hour
	// renewBefore is how long before the end a new one is made.
	renewBefore = 30 * 24 * time.Hour
	// checkEvery limits how often the files are looked at while serving.
	checkEvery = time.Minute
)

// Options say which certificate the web interface uses.
type Options struct {
	// Dir is where IBRAMENU keeps the certificate it makes for itself.
	Dir string
	// CertFile and KeyFile name the owner's own certificate and its key,
	// in PEM form. Both empty: IBRAMENU makes one.
	CertFile, KeyFile string
	// Names are more names and addresses for the certificate that IBRAMENU
	// makes, on top of the ones it finds by itself.
	Names []string
}

// Info describes the certificate in use.
type Info struct {
	// Own is true for a certificate that the owner supplied.
	Own bool
	// Fingerprint is the SHA-256 of the certificate, as browsers show it.
	Fingerprint string
	Names       []string
	NotAfter    time.Time
}

// Certificates holds the certificate in use and keeps it current: the owner's
// files are read again when they change, and IBRAMENU's own is replaced
// before it ends.
type Certificates struct {
	options Options
	now     func() time.Time

	mu      sync.Mutex
	current *tls.Certificate
	checked time.Time
	// stamp tells whether the owner's files changed since they were read.
	stamp string
}

// Open loads the certificate, or makes one on the first start.
func Open(options Options) (*Certificates, error) {
	return open(options, time.Now)
}

func open(options Options, now func() time.Time) (*Certificates, error) {
	if (options.CertFile == "") != (options.KeyFile == "") {
		return nil, errors.New("IBRAMENU_HTTPS_CERT and IBRAMENU_HTTPS_KEY belong together: set both, or neither")
	}
	c := &Certificates{options: options, now: now}
	if err := c.refresh(); err != nil {
		return nil, err
	}
	return c, nil
}

// Config returns the settings for the HTTPS side of the web port.
func (c *Certificates) Config() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"h2", "http/1.1"},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.now().Sub(c.checked) >= checkEvery {
				// The one in use still works if this fails.
				if err := c.refresh(); err != nil {
					slog.Warn("couldn't refresh the HTTPS certificate, so the previous one stays in use", "error", err)
				}
			}
			return c.current, nil
		},
	}
}

// Info describes the certificate in use.
func (c *Certificates) Info() Info {
	c.mu.Lock()
	defer c.mu.Unlock()
	leaf := c.current.Leaf
	return Info{
		Own:         c.options.CertFile != "",
		Fingerprint: Fingerprint(leaf.Raw),
		Names:       namesOf(leaf),
		NotAfter:    leaf.NotAfter,
	}
}

// Fingerprint formats the SHA-256 of a certificate the way browsers do.
func Fingerprint(raw []byte) string {
	sum := sha256.Sum256(raw)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = strings.ToUpper(hex.EncodeToString([]byte{b}))
	}
	return strings.Join(parts, ":")
}

// refresh loads or renews the certificate. The caller holds mu, except in open.
func (c *Certificates) refresh() error {
	c.checked = c.now()
	if c.options.CertFile != "" {
		return c.loadOwn()
	}
	return c.loadMade()
}

func (c *Certificates) loadOwn() error {
	stamp, err := fileStamp(c.options.CertFile, c.options.KeyFile)
	if err != nil {
		return fmt.Errorf("read your HTTPS certificate: %w", err)
	}
	if c.current != nil && stamp == c.stamp {
		return nil
	}
	cert, err := tls.LoadX509KeyPair(c.options.CertFile, c.options.KeyFile)
	if err != nil {
		return fmt.Errorf("read your HTTPS certificate: %w", err)
	}
	if c.current != nil {
		slog.Info("the HTTPS certificate changed and is in use now", "fingerprint", Fingerprint(cert.Leaf.Raw))
	}
	c.current, c.stamp = &cert, stamp
	return nil
}

func fileStamp(names ...string) (string, error) {
	var stamp strings.Builder
	for _, name := range names {
		info, err := os.Stat(name)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&stamp, "%d %d;", info.Size(), info.ModTime().UnixNano())
	}
	return stamp.String(), nil
}

func (c *Certificates) loadMade() error {
	certFile := filepath.Join(c.options.Dir, "certificate.pem")
	keyFile := filepath.Join(c.options.Dir, "key.pem")
	now := c.now()

	if c.current == nil {
		if cert, err := tls.LoadX509KeyPair(certFile, keyFile); err == nil {
			c.current = &cert
		} else if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("couldn't read IBRAMENU's HTTPS certificate, so a new one is made", "error", err)
		}
	}
	var key *ecdsa.PrivateKey
	if c.current != nil {
		leaf := c.current.Leaf
		if now.Before(leaf.NotAfter.Add(-renewBefore)) && covers(leaf, c.options.Names) {
			return nil
		}
		// The key stays, so only the certificate around it changes.
		key, _ = c.current.PrivateKey.(*ecdsa.PrivateKey)
	}
	if key == nil {
		var err error
		if key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
			return err
		}
	}
	raw, err := selfSigned(key, append(foundNames(), c.options.Names...), now)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.options.Dir, 0o700); err != nil {
		return err
	}
	if err := writeFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})); err != nil {
		return err
	}
	if err := writeFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})); err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(raw)
	if err != nil {
		return err
	}
	if c.current != nil {
		slog.Info("IBRAMENU made a new HTTPS certificate, so browsers warn once more", "fingerprint", Fingerprint(raw))
	}
	c.current = &tls.Certificate{Certificate: [][]byte{raw}, PrivateKey: key, Leaf: leaf}
	return nil
}

// writeFile replaces a file in one step, readable only by IBRAMENU.
func writeFile(name string, content []byte) error {
	temporary := name + ".new"
	if err := os.WriteFile(temporary, content, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, name)
}

func selfSigned(key *ecdsa.PrivateKey, names []string, now time.Time) ([]byte, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "IBRAMENU", Organization: []string{"IBRAMENU on this server"}},
		// An hour back, for browsers whose clock runs behind.
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(lifetime),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		// Not an authority: this certificate cannot vouch for other sites,
		// even on a device that was told to trust it.
		IsCA: false,
	}
	seen := map[string]bool{}
	for _, name := range names {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if ip := net.ParseIP(name); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
		} else {
			template.DNSNames = append(template.DNSNames, name)
		}
	}
	return x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
}

// foundNames lists how this machine is likely to be addressed: by its name
// and by the addresses it has now. In a container these are the container's
// own, which is why more names can be given in the settings.
func foundNames() []string {
	names := []string{"localhost", "127.0.0.1", "::1"}
	if host, err := os.Hostname(); err == nil && ValidName(host) {
		names = append(names, host)
	}
	addresses, _ := net.InterfaceAddrs()
	for _, address := range addresses {
		if network, ok := address.(*net.IPNet); ok && !network.IP.IsLoopback() && !network.IP.IsLinkLocalUnicast() {
			names = append(names, network.IP.String())
		}
	}
	return names
}

// ValidName reports whether text can stand in a certificate as a name or an address.
func ValidName(text string) bool {
	if net.ParseIP(text) != nil {
		return true
	}
	if text == "" || len(text) > 253 {
		return false
	}
	for _, label := range strings.Split(text, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

// ParseNames reads the setting with more names for the certificate,
// separated by commas.
func ParseNames(text string) ([]string, error) {
	var names []string
	for _, part := range strings.Split(text, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		if !ValidName(part) {
			return nil, fmt.Errorf("%q is not a name such as ibramenu.lan or an address such as 192.168.1.20", part)
		}
		names = append(names, part)
	}
	return names, nil
}

func namesOf(leaf *x509.Certificate) []string {
	names := slices.Clone(leaf.DNSNames)
	for _, ip := range leaf.IPAddresses {
		names = append(names, ip.String())
	}
	return names
}

// covers reports whether the certificate has every name that was asked for.
func covers(leaf *x509.Certificate, wanted []string) bool {
	have := map[string]bool{}
	for _, name := range leaf.DNSNames {
		have[strings.ToLower(name)] = true
	}
	for _, ip := range leaf.IPAddresses {
		have[ip.String()] = true
	}
	for _, name := range wanted {
		key := strings.ToLower(name)
		if ip := net.ParseIP(name); ip != nil {
			key = ip.String()
		}
		if !have[key] {
			return false
		}
	}
	return true
}
