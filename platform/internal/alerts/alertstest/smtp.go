// Package alertstest has a fake mail server for tests.
package alertstest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"math/big"
	"net"
	"net/textproto"
	"strings"
	"sync"
	"time"
)

// Mail is one message that the fake mail server took.
type Mail struct {
	From string
	To   []string
	// Text is the message as it came over the wire, headers first.
	Text string
	// Encrypted says whether the connection was encrypted when it came.
	Encrypted bool
	// User is who signed in, or empty.
	User string
}

// SMTP is a fake mail server on this computer.
type SMTP struct {
	// Username and Password are the sign-in it accepts. With an empty
	// Username it asks for none.
	Username, Password string
	// LoginOnly makes it offer the sign-in "LOGIN" and not "PLAIN".
	LoginOnly bool
	// Refuse makes it refuse this recipient.
	Refuse string

	listener net.Listener
	config   *tls.Config
	roots    *x509.CertPool
	mu       sync.Mutex
	mails    []Mail
}

// NewSMTP starts a fake mail server. It offers STARTTLS with a certificate
// for 127.0.0.1 that only Roots trusts.
func NewSMTP() (*SMTP, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fake mail server"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(raw)
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &SMTP{listener: listener, roots: x509.NewCertPool(),
		config: &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: key}}}}
	s.roots.AddCert(cert)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s, nil
}

// Close stops the server.
func (s *SMTP) Close() { s.listener.Close() }

// Port is the port it listens on, at 127.0.0.1.
func (s *SMTP) Port() int { return s.listener.Addr().(*net.TCPAddr).Port }

// Roots trusts the server's certificate.
func (s *SMTP) Roots() *x509.CertPool { return s.roots }

// Mails returns a copy of what the server took, oldest first.
func (s *SMTP) Mails() []Mail {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Mail{}, s.mails...)
}

func (s *SMTP) serve(conn net.Conn) {
	defer func() { conn.Close() }()
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	text := textproto.NewConn(conn)
	text.PrintfLine("220 fake ESMTP")
	var mail Mail
	for {
		line, err := text.ReadLine()
		if err != nil {
			return
		}
		verb, rest, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO", "HELO":
			kinds := "PLAIN LOGIN"
			if s.LoginOnly {
				kinds = "LOGIN"
			}
			if mail.Encrypted {
				text.PrintfLine("250-fake")
			} else {
				text.PrintfLine("250-fake\r\n250-STARTTLS")
			}
			text.PrintfLine("250 AUTH %s", kinds)
		case "STARTTLS":
			text.PrintfLine("220 go ahead")
			secure := tls.Server(conn, s.config)
			if secure.Handshake() != nil {
				return
			}
			conn, text, mail.Encrypted = secure, textproto.NewConn(secure), true
		case "AUTH":
			kind, first, _ := strings.Cut(rest, " ")
			user, password := "", ""
			if strings.EqualFold(kind, "PLAIN") && !s.LoginOnly {
				raw, _ := base64.StdEncoding.DecodeString(first)
				if parts := strings.Split(string(raw), "\x00"); len(parts) == 3 {
					user, password = parts[1], parts[2]
				}
			} else if strings.EqualFold(kind, "LOGIN") {
				ask := func(what string) string {
					text.PrintfLine("334 %s", base64.StdEncoding.EncodeToString([]byte(what)))
					answer, _ := text.ReadLine()
					raw, _ := base64.StdEncoding.DecodeString(answer)
					return string(raw)
				}
				user = ask("Username:")
				password = ask("Password:")
			}
			if s.Username == "" || user != s.Username || password != s.Password {
				text.PrintfLine("535 5.7.8 Username and Password not accepted")
				continue
			}
			mail.User = user
			text.PrintfLine("235 welcome")
		case "MAIL":
			if s.Username != "" && mail.User == "" {
				text.PrintfLine("530 5.7.0 Authentication Required")
				continue
			}
			mail.From = between(rest)
			text.PrintfLine("250 ok")
		case "RCPT":
			to := between(rest)
			if s.Refuse != "" && to == s.Refuse {
				text.PrintfLine("550 5.1.1 No such user here")
				continue
			}
			mail.To = append(mail.To, to)
			text.PrintfLine("250 ok")
		case "DATA":
			text.PrintfLine("354 send it")
			lines, err := text.ReadDotLines()
			if err != nil {
				return
			}
			mail.Text = strings.Join(lines, "\n")
			s.mu.Lock()
			s.mails = append(s.mails, mail)
			s.mu.Unlock()
			mail.From, mail.To, mail.Text = "", nil, ""
			text.PrintfLine("250 taken")
		case "QUIT":
			text.PrintfLine("221 bye")
			return
		default:
			text.PrintfLine("502 unknown")
		}
	}
}

// between returns the address in "FROM:<address>".
func between(text string) string {
	_, text, _ = strings.Cut(text, "<")
	text, _, _ = strings.Cut(text, ">")
	return text
}
