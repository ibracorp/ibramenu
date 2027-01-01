package alerts

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// How the connection to a mail server is protected.
const (
	// StartTLS begins unprotected and switches to encryption before
	// anything is sent. Mail servers offer it on port 587.
	StartTLS = "starttls"
	// TLS encrypts from the first byte. Mail servers offer it on port 465.
	TLS = "tls"
	// None sends everything readable, for a relay on the same network.
	// IBRAMENU never sends a password this way.
	None = "none"
)

// maxRecipients is the most addresses one channel sends to.
const maxRecipients = 10

// trusted are the certificate authorities that a mail server's certificate
// must come from. Nil means the ones this computer trusts. Tests change it.
var trusted *x509.CertPool

// address reads one email address that a person typed, and returns it
// without a name around it.
func address(typed string) (string, bool) {
	typed = strings.TrimSpace(typed)
	parsed, err := mail.ParseAddress(typed)
	// What the person typed must be the address itself, so that no line
	// break or second address rides along.
	if err != nil || parsed.Address != typed || len(typed) > 254 || strings.ContainsAny(typed, " \t\r\n<>,;\"") {
		return "", false
	}
	return parsed.Address, true
}

// check reads the mail settings that a person entered.
func (e *EmailSettings) check() error {
	e.Host = strings.ToLower(strings.TrimSpace(e.Host))
	valid := e.Host != "" && len(e.Host) <= 253
	for _, r := range e.Host {
		// Names, and addresses in either form.
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == ':') {
			valid = false
		}
	}
	if !valid {
		return Invalid{"Enter the mail server's name, such as smtp.gmail.com."}
	}
	if e.Port < 1 || e.Port > 65535 {
		return Invalid{"Enter the mail server's port, such as 587."}
	}
	if e.Security != StartTLS && e.Security != TLS && e.Security != None {
		return Invalid{"Choose how the connection is protected."}
	}
	e.Username = strings.TrimSpace(e.Username)
	if len(e.Username) > 254 || strings.ContainsAny(e.Username, "\r\n\x00") {
		return Invalid{"That user name isn't valid."}
	}
	if e.Username != "" && e.Security == None {
		return Invalid{"IBRAMENU won't send a password over an unencrypted connection. Choose STARTTLS or TLS, or leave the user name empty if the mail server doesn't need one."}
	}
	from, ok := address(e.From)
	if !ok {
		return Invalid{"Enter the address the alerts are sent from, such as ibramenu@example.com."}
	}
	e.From = from
	to := []string{}
	for _, typed := range e.To {
		if strings.TrimSpace(typed) == "" {
			continue
		}
		one, ok := address(typed)
		if !ok {
			return Invalid{fmt.Sprintf("“%s” isn't an email address.", clean(typed, 60))}
		}
		if !slices.Contains(to, one) {
			to = append(to, one)
		}
	}
	if len(to) == 0 {
		return Invalid{"Enter at least one address to send the alerts to."}
	}
	if len(to) > maxRecipients {
		return Invalid{fmt.Sprintf("Enter at most %d addresses.", maxRecipients)}
	}
	e.To = to
	return nil
}

// loginAuth signs in the way that some mail servers ask for instead of
// PLAIN. Like PLAIN, it only runs on an encrypted connection.
type loginAuth struct{ username, password string }

func (a loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, errors.New("unencrypted connection")
	}
	return "LOGIN", nil, nil
}

func (a loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSuffix(strings.TrimSpace(string(fromServer)), ":")) {
	case "username":
		return []byte(a.username), nil
	case "password":
		return []byte(a.password), nil
	}
	return nil, errors.New("unexpected question from the mail server")
}

// said is what a mail server answered, shortened for the person.
func said(err error) string { return clean(err.Error(), 200) }

func sendEmail(ctx context.Context, e EmailSettings, password string, m message, now time.Time) error {
	where := net.JoinHostPort(e.Host, strconv.Itoa(e.Port))
	conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", where)
	if err != nil {
		return NotSent{fmt.Sprintf("Couldn't connect to the mail server %s. Check its name and port. (%s)", where, said(err))}
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	config := &tls.Config{ServerName: e.Host, MinVersion: tls.VersionTLS12, RootCAs: trusted}
	untrusted := func(err error) error {
		return NotSent{fmt.Sprintf("Couldn't set up an encrypted connection to %s. Its certificate must be valid for that name. (%s)", where, said(err))}
	}
	if e.Security == TLS {
		secure := tls.Client(conn, config)
		if err := secure.HandshakeContext(ctx); err != nil {
			if errors.As(err, new(tls.RecordHeaderError)) {
				return NotSent{fmt.Sprintf("%s doesn't encrypt from the start. If this is port 587, choose STARTTLS.", where)}
			}
			return untrusted(err)
		}
		conn = secure
	}
	client, err := smtp.NewClient(conn, e.Host)
	if err != nil {
		hint := ""
		if e.Security != TLS {
			hint = " If this is port 465, choose TLS."
		}
		return NotSent{fmt.Sprintf("%s didn't answer like a mail server.%s (%s)", where, hint, said(err))}
	}
	defer client.Close()
	if e.Security == StartTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return NotSent{fmt.Sprintf("%s doesn't offer STARTTLS. If this is port 465, choose TLS.", where)}
		}
		if err := client.StartTLS(config); err != nil {
			return untrusted(err)
		}
	}
	if e.Username != "" {
		var auth smtp.Auth = smtp.PlainAuth("", e.Username, password, e.Host)
		if ok, kinds := client.Extension("AUTH"); !ok {
			return NotSent{"The mail server doesn't accept a user name and password on this port."}
		} else if offered := strings.Fields(strings.ToUpper(kinds)); !slices.Contains(offered, "PLAIN") && slices.Contains(offered, "LOGIN") {
			auth = loginAuth{e.Username, password}
		}
		if err := client.Auth(auth); err != nil {
			return NotSent{fmt.Sprintf("The mail server refused the user name or password. Many providers need an app password instead of your normal one. (%s)", said(err))}
		}
	}
	if err := client.Mail(e.From); err != nil {
		return NotSent{fmt.Sprintf("The mail server refused the sender %s. (%s)", e.From, said(err))}
	}
	for _, to := range e.To {
		if err := client.Rcpt(to); err != nil {
			return NotSent{fmt.Sprintf("The mail server refused the recipient %s. (%s)", to, said(err))}
		}
	}
	body, err := client.Data()
	if err == nil {
		if _, err = body.Write(compose(e, m, now)); err == nil {
			err = body.Close()
		}
	}
	if err != nil {
		return NotSent{fmt.Sprintf("The mail server didn't accept the message. (%s)", said(err))}
	}
	client.Quit()
	return nil
}

// compose writes the message as it goes over the wire.
func compose(e EmailSettings, m message, now time.Time) []byte {
	var out bytes.Buffer
	header := func(name, value string) { fmt.Fprintf(&out, "%s: %s\r\n", name, value) }
	domain := "ibramenu.invalid"
	if at := strings.LastIndex(e.From, "@"); at >= 0 {
		domain = e.From[at+1:]
	}
	id := make([]byte, 12)
	rand.Read(id)
	header("From", (&mail.Address{Name: "IBRAMENU", Address: e.From}).String())
	header("To", strings.Join(e.To, ", "))
	header("Subject", mime.QEncoding.Encode("utf-8", "[IBRAMENU] "+clean(m.Title, 200)))
	header("Date", now.Format(time.RFC1123Z))
	header("Message-ID", "<"+hex.EncodeToString(id)+"@"+domain+">")
	header("MIME-Version", "1.0")
	header("Content-Type", "text/plain; charset=utf-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	// Tells out-of-office replies and mailing lists that no person wrote this.
	header("Auto-Submitted", "auto-generated")
	out.WriteString("\r\n")
	text := quotedprintable.NewWriter(&out)
	fmt.Fprintf(text, "%s\n", clean(m.Title, 200))
	if len(m.Lines) > 0 {
		fmt.Fprint(text, "\n")
	}
	for _, line := range m.Lines {
		fmt.Fprintf(text, "- %s\n", line)
	}
	if m.Link != "" {
		fmt.Fprintf(text, "\nOpen IBRAMENU: %s\n", m.Link)
	}
	fmt.Fprint(text, "\n-- \nSent by IBRAMENU. To change or stop these emails, open the Alerts page.\n")
	text.Close()
	return out.Bytes()
}
