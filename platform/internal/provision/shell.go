package provision

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// Target is a new server that IBRAMENU signs in to, once, to set it up.
type Target struct {
	// Address is its IPv4 address. User is "root", or a user who may use
	// sudo without a password.
	Address, User string
	Signer        ssh.Signer
	// HostKey is the fingerprint the server showed before, or "" the first time.
	HostKey string
}

// Shell runs a script on a new server.
type Shell interface {
	// Run runs script as root and returns what it printed, and the
	// fingerprint of the key that the server showed.
	Run(ctx context.Context, target Target, script string) (output, hostKey string, err error)
}

// errUnreachable says that no connection could be made, which is normal
// while a new server is still starting.
var errUnreachable = errors.New("the server does not answer on port 22")

// errHostKey says that the server shows another key than before.
var errHostKey = errors.New("the server shows another key than before")

// sshShell signs in over SSH.
type sshShell struct{}

// limited keeps the end of what a script printed.
type limited struct {
	mu   sync.Mutex
	text []byte
}

func (l *limited) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.text = append(l.text, p...)
	if len(l.text) > 32<<10 {
		l.text = l.text[len(l.text)-(32<<10):]
	}
	return len(p), nil
}

func (sshShell) Run(ctx context.Context, target Target, script string) (string, string, error) {
	seen := ""
	config := &ssh.ClientConfig{
		User:    target.User,
		Auth:    []ssh.AuthMethod{ssh.PublicKeys(target.Signer)},
		Timeout: 10 * time.Second,
		// A new server has a key that nobody has seen yet. The first one is
		// noted, and from then on only that one is accepted.
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			seen = ssh.FingerprintSHA256(key)
			if target.HostKey != "" && seen != target.HostKey {
				return errHostKey
			}
			return nil
		},
	}
	dialer := net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(target.Address, "22"))
	if err != nil {
		return "", "", errUnreachable
	}
	defer conn.Close()
	// Ends the session when ctx ends.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetDeadline(time.Now().Add(20 * time.Second))
	c, channels, requests, err := ssh.NewClientConn(conn, target.Address, config)
	if errors.Is(err, errHostKey) {
		return "", seen, errHostKey
	} else if err != nil {
		// Also a server whose sign-in is not ready yet.
		return "", seen, errUnreachable
	}
	conn.SetDeadline(time.Time{})
	client := ssh.NewClient(c, channels, requests)
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		return "", seen, errUnreachable
	}
	defer session.Close()
	var output limited
	session.Stdout, session.Stderr = &output, &output
	session.Stdin = strings.NewReader(script)
	command := "sh -s"
	if target.User != "root" {
		command = "sudo -n sh -s"
	}
	err = session.Run(command)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return string(bytes.ToValidUTF8(output.text, nil)), seen, err
}
