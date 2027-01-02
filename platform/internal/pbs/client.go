// Package pbs reads Proxmox Backup Server through its API: how full the
// datastores are, whether the backups in them were verified, and how the
// jobs that look after them went. IBRAMENU only reads there. It never
// changes retention, and never deletes or verifies anything itself.
package pbs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

// These errors are written for the person who is connecting a server.
var (
	ErrAddress   = errors.New("Enter the address of the Proxmox Backup Server, such as pbs.example.net or https://192.0.2.20:8007.")
	ErrTokenID   = errors.New("The token ID must look like user@realm!name, for example ibramenu@pbs!ibramenu.")
	ErrSecret    = errors.New("Enter the token's secret. Proxmox Backup Server showed it once, when the token was created.")
	ErrRefused   = errors.New("Proxmox Backup Server rejected the token. Check the token ID and secret.")
	ErrNoRights  = errors.New("The token works, but it has no privileges, so it can't see anything. Give both the user and the token the Audit role on the path /.")
	ErrForbidden = errors.New("Proxmox Backup Server won't let the token read this. Give both the user and the token the Audit role on the path /.")
	ErrNotPBS    = errors.New("The server at this address doesn't look like Proxmox Backup Server. It usually listens on port 8007. Port 8006 is Proxmox VE.")
	ErrExists    = errors.New("This Proxmox Backup Server is already connected.")
	ErrNotFound  = errors.New("This connection no longer exists.")
	ErrUnsealed  = errors.New("Couldn't read the saved token. Remove this connection and add it again.")
	ErrNoStore   = errors.New("That datastore no longer exists on the server.")
)

// Answered says that the server refused a request, in the server's words.
type Answered struct{ Reason string }

func (e Answered) Error() string {
	if e.Reason == "" {
		return "Proxmox Backup Server returned an error."
	}
	return "Proxmox Backup Server returned an error: " + e.Reason
}

// MoreThanRead says that a token has privileges beyond reading, which
// IBRAMENU does not need. The person can decide to use it anyway.
type MoreThanRead struct{ Rights []string }

func (e MoreThanRead) Error() string { return "This token can do more than read." }

// ForPerson reports whether the text of an error is meant for the person, and
// is safe to show them.
func ForPerson(err error) bool {
	for _, known := range []error{ErrAddress, ErrTokenID, ErrSecret, ErrRefused, ErrNoRights, ErrForbidden, ErrNotPBS,
		ErrExists, ErrNotFound, ErrUnsealed, ErrNoStore, proxmox.ErrFingerprint, proxmox.ErrCertChanged,
		proxmox.ErrCertSame, proxmox.ErrCertMoved, proxmox.ErrCertToken} {
		if errors.Is(err, known) {
			return true
		}
	}
	return errors.As(err, new(Answered)) || errors.As(err, new(MoreThanRead)) ||
		errors.As(err, new(proxmox.Unreachable)) || errors.As(err, new(proxmox.Untrusted))
}

// The most that one answer may hold. A list of every snapshot of a large
// datastore is long.
const answerLimit = 64 << 20

// client talks to one Proxmox Backup Server with an API token.
type client struct {
	address string
	token   string
	http    *http.Client
}

// newClient returns a client. If fingerprint is not empty, only a server
// with exactly that certificate is accepted. Otherwise the system decides.
func newClient(address, tokenID, secret, fingerprint string) *client {
	// The form is in the server's documentation, under "API Tokens":
	// Authorization: PBSAPIToken=TOKENID:TOKENSECRET
	return &client{address: address, token: "PBSAPIToken=" + tokenID + ":" + secret,
		http: proxmox.HTTPClient(fingerprint, 60*time.Second)}
}

func (c *client) close() { c.http.CloseIdleConnections() }

// get reads one address of the API into into. Only GET exists here: nothing
// in this package can change a backup server.
func (c *client) get(ctx context.Context, path string, query url.Values, into any) error {
	address := c.address + "/api2/json" + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", c.token)
	response, err := c.http.Do(request)
	if err != nil {
		return proxmox.ExplainConnection(ctx, c.address, err)
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return ErrRefused
	case http.StatusForbidden:
		return ErrForbidden
	default:
		// The server says why in plain text.
		text, _ := io.ReadAll(io.LimitReader(response.Body, 2000))
		if response.StatusCode == http.StatusNotFound && path == "/version" {
			return ErrNotPBS
		}
		return Answered{proxmox.Clean(string(text))}
	}
	var answer struct{ Data json.RawMessage }
	if err := json.NewDecoder(io.LimitReader(response.Body, answerLimit)).Decode(&answer); err != nil || answer.Data == nil {
		return ErrNotPBS
	}
	if err := json.Unmarshal(answer.Data, into); err != nil {
		return ErrNotPBS
	}
	return nil
}

// version asks the server for its version, such as "4.1.2".
func (c *client) version(ctx context.Context) (string, error) {
	var answer struct{ Version, Release string }
	if err := c.get(ctx, "/version", nil, &answer); err != nil {
		var answered Answered
		if errors.As(err, &answered) {
			return "", ErrNotPBS
		}
		return "", err
	}
	if answer.Version == "" {
		return "", ErrNotPBS
	}
	return answer.Version, nil
}

// rights returns what the token may do, in two sorted lists: privileges that
// only read, and all others.
func (c *client) rights(ctx context.Context) (reading, changing []string, err error) {
	// The server answers with path -> privilege -> whether it is passed on to
	// the paths below.
	var paths map[string]map[string]any
	if err := c.get(ctx, "/access/permissions", nil, &paths); err != nil {
		return nil, nil, err
	}
	for _, rights := range paths {
		for right := range rights {
			// Every privilege of the server that only looks ends in ".Audit".
			// Datastore.Read is not one of them: it can download backups.
			list := &changing
			if strings.HasSuffix(right, ".Audit") {
				list = &reading
			}
			if i, found := slices.BinarySearch(*list, right); !found {
				*list = slices.Insert(*list, i, right)
			}
		}
	}
	return reading, changing, nil
}

// optional reads something that an older server may not have, or that the
// token may not be allowed to see. It reports whether there was an answer.
func (c *client) optional(ctx context.Context, path string, query url.Values, into any) (bool, error) {
	err := c.get(ctx, path, query, into)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, ErrForbidden), errors.As(err, new(Answered)), errors.Is(err, ErrNotPBS):
		return false, nil
	}
	return false, err
}

// upidTime reads when a task started from its name. The fifth field of a
// UPID is that time, in hexadecimal. 0 if the name has another form.
func upidTime(upid string) int64 {
	parts := strings.Split(upid, ":")
	if len(parts) < 7 || parts[0] != "UPID" {
		return 0
	}
	var at int64
	if _, err := fmt.Sscanf(parts[5], "%X", &at); err != nil || at < 0 {
		return 0
	}
	return at
}
