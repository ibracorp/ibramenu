package webtls

import (
	"crypto/tls"
	"net"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/guard"
)

// firstByteWait is how long a new connection gets to say anything.
const firstByteWait = 10 * time.Second

// Listen makes one port answer both HTTPS and plain HTTP. A connection that
// opens the way HTTPS does is encrypted with config. Any other is passed on
// as it is, and the caller decides what a plain request may still do.
//
// One port for both means that the address people already use, and the port
// that existing installs already publish, keep working.
func Listen(inner net.Listener, config *tls.Config) net.Listener {
	l := &listener{Listener: inner, config: config, ready: make(chan net.Conn), stopped: make(chan struct{})}
	go l.accept()
	return l
}

type listener struct {
	net.Listener
	config *tls.Config
	ready  chan net.Conn
	// stopped is closed when the port no longer takes connections, and
	// failed then says why.
	stopped chan struct{}
	failed  error
}

func (l *listener) accept() {
	defer close(l.stopped)
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			l.failed = err
			return
		}
		// Each connection waits for its first byte by itself, so a silent
		// one does not hold up the others.
		go l.sort(conn)
	}
}

func (l *listener) sort(conn net.Conn) {
	defer guard.Recover("taking a connection", nil)
	first := make([]byte, 1)
	conn.SetReadDeadline(time.Now().Add(firstByteWait))
	if _, err := conn.Read(first); err != nil {
		conn.Close()
		return
	}
	conn.SetReadDeadline(time.Time{})
	var sorted net.Conn = &replay{Conn: conn, first: first}
	// Every HTTPS connection starts with a handshake record, which is this
	// byte. No HTTP request starts with it.
	if first[0] == 0x16 {
		sorted = tls.Server(sorted, l.config)
	}
	select {
	case l.ready <- sorted:
	case <-l.stopped:
		conn.Close()
	}
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.ready:
		return conn, nil
	case <-l.stopped:
		return nil, l.failed
	}
}

// replay hands out the byte that was read to sort the connection, and then
// the rest of the connection.
type replay struct {
	net.Conn
	first []byte
}

func (r *replay) Read(p []byte) (int, error) {
	if len(r.first) > 0 && len(p) > 0 {
		p[0] = r.first[0]
		r.first = nil
		return 1, nil
	}
	return r.Conn.Read(p)
}
