package provision

import (
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

var (
	ErrUnreachable = errUnreachable
	ErrHostKey     = errHostKey
)

// SetShell replaces the way to reach new servers, and how long to wait
// between tries.
func (s *Service) SetShell(shell Shell, pause time.Duration) {
	s.shell, s.shellPause, s.shellWait, s.settleWait = shell, pause, time.Millisecond, 0
}

func RealShell() Shell { return sshShell{} }

func NewTestSigner() (ssh.Signer, error) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(private)
}

// ServeTestSSH answers one SSH connection: it notes the command and what
// it was given, and ends it well unless the script says "exit".
func ServeTestSSH(conn net.Conn, config *ssh.ServerConfig, got chan<- string) {
	defer conn.Close()
	_, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	for incoming := range channels {
		channel, requests, err := incoming.Accept()
		if err != nil {
			return
		}
		for request := range requests {
			if request.Type != "exec" {
				request.Reply(false, nil)
				continue
			}
			var command struct{ Text string }
			ssh.Unmarshal(request.Payload, &command)
			request.Reply(true, nil)
			script, _ := io.ReadAll(channel)
			got <- command.Text + "|" + string(script)
			status := uint32(0)
			if strings.Contains(string(script), "exit") {
				status = 3
			} else {
				io.WriteString(channel, "it worked\n")
			}
			channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
			channel.Close()
		}
	}
}

var _ = testing.Short

// CrashNext makes the next looks at the clock crash, which stands for any
// fault of IBRAMENU's own while it works on a run.
func (s *Service) CrashNext(times int) {
	s.now = func() time.Time {
		if times--; times >= 0 {
			panic("a fault of IBRAMENU's own")
		}
		return time.Now()
	}
}
