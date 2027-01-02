// Package proxmox connects IBRAMENU to Proxmox VE servers through their API.
package proxmox

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// These errors are written for the person who is connecting a server.
var (
	ErrAddress         = errors.New("Enter the address of the Proxmox server, such as pve.example.net or https://192.0.2.10:8006.")
	ErrTokenID         = errors.New("The token ID must look like user@realm!name, for example ibramenu@pve!ibramenu.")
	ErrSecret          = errors.New("Enter the token's secret. Proxmox showed it once, when the token was created.")
	ErrRefused         = errors.New("Proxmox rejected the token. Check the token ID and secret.")
	ErrNoRights        = errors.New("The token works, but it has no privileges, so it can't see anything. Give it the PVEAuditor role on the path /.")
	ErrForbidden       = errors.New("Proxmox won't let the token read this. Give it the PVEAuditor role on the path /.")
	ErrNotProxmox      = errors.New("The server at this address doesn't look like Proxmox VE.")
	ErrActionForbidden = errors.New("Proxmox won't let the action token do this.")
	ErrCertChanged     = errors.New("This server's certificate isn't the one you confirmed. Proxmox renews its own certificate from time to time, and you may have replaced it. An administrator can confirm the new one where this server is listed.")
)

// Unreachable says that no connection could be made.
type Unreachable struct {
	Address string
	Err     error
}

func (e Unreachable) Error() string {
	return fmt.Sprintf("Couldn't reach %s. Check the address, and that this server can connect to it.", e.Address)
}
func (e Unreachable) Unwrap() error { return e.Err }

// Untrusted says that the certificate of the server is not one the system
// trusts, which is normal for Proxmox. The person can confirm its fingerprint.
type Untrusted struct{ Fingerprint string }

func (e Untrusted) Error() string { return "This server's certificate needs to be confirmed first." }

var tokenIDPattern = regexp.MustCompile(`^[^\s!@/]+@[A-Za-z0-9._-]+![A-Za-z0-9._-]+$`)

// CleanAddress turns what a person typed into https://host:port.
func CleanAddress(typed string) (string, error) { return CleanAddressWithPort(typed, "8006") }

// CleanAddressWithPort is CleanAddress for a server whose usual port is
// another one, such as Proxmox Backup Server.
func CleanAddressWithPort(typed, usualPort string) (string, error) {
	typed = strings.TrimSpace(typed)
	if !strings.Contains(typed, "://") {
		typed = "https://" + typed
	}
	u, err := url.Parse(typed)
	// Only HTTPS, because the token must not cross the network unencrypted.
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return "", ErrAddress
	}
	port := u.Port()
	if port == "" {
		port = usualPort
	}
	return "https://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port), nil
}

// Client talks to one Proxmox server with an API token.
type Client struct {
	address string
	token   string
	http    *http.Client
}

// NewClient returns a client. If fingerprint is not empty, only a server with
// exactly that certificate is accepted. Otherwise the system decides.
func NewClient(address, tokenID, secret, fingerprint string) *Client {
	return &Client{address: address, token: "PVEAPIToken=" + tokenID + "=" + secret, http: HTTPClient(fingerprint, 10*time.Second)}
}

// HTTPClient returns what sends requests to a server of the Proxmox family.
// If fingerprint is not empty, only a server with exactly that certificate
// is accepted. Otherwise the system decides. It never follows a redirect.
func HTTPClient(fingerprint string, timeout time.Duration) *http.Client {
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	if fingerprint != "" {
		// The usual check is replaced by a stricter one: this certificate only.
		config.InsecureSkipVerify = true
		config.VerifyConnection = func(state tls.ConnectionState) error {
			if subtle.ConstantTimeCompare([]byte(fingerprintOf(state)), []byte(fingerprint)) != 1 {
				return ErrCertChanged
			}
			return nil
		}
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			TLSClientConfig:     config,
			TLSHandshakeTimeout: 5 * time.Second,
			MaxIdleConns:        1,
			IdleConnTimeout:     30 * time.Second,
		},
		// A redirect could send the token to another server.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Close ends the connections of the client.
func (c *Client) Close() { c.http.CloseIdleConnections() }

func fingerprintOf(state tls.ConnectionState) string {
	if len(state.PeerCertificates) == 0 {
		return ""
	}
	sum := sha256.Sum256(state.PeerCertificates[0].Raw)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":") // the form in which Proxmox shows it
}

// get reads one address of the API into into.
func (c *Client) get(ctx context.Context, path string, into any) error {
	return c.send(ctx, http.MethodGet, path, nil, into)
}

// change asks the server to do something, with POST or DELETE.
func (c *Client) change(ctx context.Context, method, path string, parameters url.Values, into any) error {
	return c.send(ctx, method, path, parameters, into)
}

func (c *Client) send(ctx context.Context, method, path string, parameters url.Values, into any) error {
	var body io.Reader
	if len(parameters) > 0 {
		body = strings.NewReader(parameters.Encode())
	}
	request, err := http.NewRequestWithContext(ctx, method, c.address+"/api2/json"+path, body)
	if err != nil {
		return err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	request.Header.Set("Authorization", c.token)
	response, err := c.http.Do(request)
	if err != nil {
		return c.explain(ctx, err)
	}
	defer response.Body.Close()
	var answer struct {
		Data    json.RawMessage
		Message string
	}
	decodeErr := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&answer)
	switch {
	case response.StatusCode == http.StatusUnauthorized:
		return ErrRefused
	case response.StatusCode == http.StatusForbidden && method == http.MethodGet:
		return ErrForbidden
	case response.StatusCode == http.StatusForbidden:
		// Proxmox names the path and the right after the code in the status line.
		reason := answer.Message
		if reason == "" {
			_, reason, _ = strings.Cut(response.Status, " ")
		}
		return forbidden{clean(reason)}
	case response.StatusCode != http.StatusOK && method != http.MethodGet:
		// Proxmox says why in the answer, or after the code in the status line.
		reason := answer.Message
		if reason == "" {
			_, reason, _ = strings.Cut(response.Status, " ")
		}
		return Declined{clean(reason)}
	case response.StatusCode != http.StatusOK:
		return fmt.Errorf("%w (code %d for %s)", ErrNotProxmox, response.StatusCode, path)
	}
	if decodeErr != nil || answer.Data == nil {
		return ErrNotProxmox
	}
	if err := json.Unmarshal(answer.Data, into); err != nil {
		return ErrNotProxmox
	}
	return nil
}

// ExplainConnection turns a failed connection to address into an error for the
// person: ErrCertChanged, Untrusted or Unreachable. The original error can
// name the token, so it is not passed on.
func ExplainConnection(ctx context.Context, address string, err error) error {
	return (&Client{address: address}).explain(ctx, err)
}

// forbidden says that Proxmox did not let a token change something. It
// counts as ErrActionForbidden, and keeps what Proxmox said about it.
type forbidden struct{ reason string }

func (e forbidden) Error() string        { return ErrActionForbidden.Error() }
func (e forbidden) Is(target error) bool { return target == ErrActionForbidden }

// Declined says that Proxmox would not do what was asked, in Proxmox's words.
type Declined struct{ Reason string }

func (e Declined) Error() string {
	if e.Reason == "" {
		return "Proxmox rejected the action."
	}
	return "Proxmox rejected the action: " + e.Reason
}

// Clean makes text from a server safe to keep and show: one line of limited
// length.
func Clean(text string) string { return clean(text) }

// clean makes text from a Proxmox server safe to keep and show: one line of
// limited length.
func clean(text string) string {
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return r < ' ' || r == 0x7f }), " ")
	text = strings.TrimSpace(text)
	if len(text) > 300 {
		text = strings.ToValidUTF8(text[:300], "") + "…"
	}
	return text
}

// explain turns a failed connection into an error for the person. The original
// error can name the token, so it is not passed on.
func (c *Client) explain(ctx context.Context, err error) error {
	if errors.Is(err, ErrCertChanged) {
		return ErrCertChanged
	}
	var untrusted *tls.CertificateVerificationError
	if errors.As(err, &untrusted) {
		if fingerprint, err := fetchFingerprint(ctx, c.address); err == nil {
			return Untrusted{fingerprint}
		}
	}
	var cause error = errors.New("no connection")
	var network net.Error
	if errors.As(err, &network) {
		cause = network
	}
	return Unreachable{c.address, cause}
}

// fetchFingerprint connects without sending anything, to read the certificate.
func fetchFingerprint(ctx context.Context, address string) (string, error) {
	dialer := tls.Dialer{Config: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := dialer.DialContext(ctx, "tcp", strings.TrimPrefix(address, "https://"))
	if err != nil {
		return "", err
	}
	defer conn.Close()
	return fingerprintOf(conn.(*tls.Conn).ConnectionState()), nil
}

// Version asks the server for its Proxmox VE version, such as "8.4.1".
func (c *Client) Version(ctx context.Context) (string, error) {
	var answer struct{ Version string }
	if err := c.get(ctx, "/version", &answer); err != nil {
		return "", err
	}
	if answer.Version == "" {
		return "", ErrNotProxmox
	}
	return answer.Version, nil
}

// Rights returns what the token may do, in two sorted lists: rights that only
// read, and all others. IBRAMENU only needs the first kind for now.
func (c *Client) Rights(ctx context.Context) (reading, changing []string, err error) {
	// Proxmox answers with path -> right -> whether it is passed on to paths
	// below. With no rights at all, some versions answer with an empty list.
	var raw json.RawMessage
	if err := c.get(ctx, "/access/permissions", &raw); err != nil {
		return nil, nil, err
	}
	var paths map[string]map[string]any
	if err := json.Unmarshal(raw, &paths); err != nil {
		var list []any
		if json.Unmarshal(raw, &list) != nil || len(list) != 0 {
			return nil, nil, ErrNotProxmox
		}
	}
	for _, rights := range paths {
		for right := range rights {
			// Every right of Proxmox that only reads ends in ".Audit".
			if strings.HasSuffix(right, ".Audit") {
				reading = add(reading, right)
			} else {
				changing = add(changing, right)
			}
		}
	}
	return reading, changing, nil
}

func add(sorted []string, value string) []string {
	if i, found := slices.BinarySearch(sorted, value); !found {
		return slices.Insert(sorted, i, value)
	}
	return sorted
}
