package webtls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestMakesACertificateOnceAndKeepsIt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "https")
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	first, err := open(Options{Dir: dir}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	info := first.Info()
	if info.Own || len(info.Fingerprint) != 95 {
		t.Errorf("info = %+v", info)
	}
	for _, name := range []string{"localhost", "127.0.0.1", "::1"} {
		if !slices.Contains(info.Names, name) {
			t.Errorf("names %v lack %s", info.Names, name)
		}
	}
	if got := info.NotAfter.Sub(now); got != lifetime {
		t.Errorf("valid for %v, want %v", got, lifetime)
	}
	if leaf := first.current.Leaf; leaf.IsCA || leaf.VerifyHostname("localhost") != nil {
		t.Error("the certificate must be for this server only, and not an authority")
	}
	if file, err := os.Stat(filepath.Join(dir, "key.pem")); err != nil || file.Mode().Perm() != 0o600 {
		t.Errorf("the key must be readable by IBRAMENU only: %v %v", file, err)
	}

	// A restart, a year later: browsers know this certificate, so it stays.
	later := now.Add(365 * 24 * time.Hour)
	second, err := open(Options{Dir: dir}, func() time.Time { return later })
	if err != nil {
		t.Fatal(err)
	}
	if second.Info().Fingerprint != info.Fingerprint {
		t.Error("a restart replaced the certificate")
	}
}

func TestRenewsBeforeTheEndAndKeepsTheKey(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	c, err := open(Options{Dir: dir}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	before := c.Info()
	key := c.current.PrivateKey.(*ecdsa.PrivateKey)

	// Served while running: the check happens when a browser connects.
	now = now.Add(lifetime - renewBefore + time.Hour)
	cert, err := c.Config().GetCertificate(nil)
	if err != nil {
		t.Fatal(err)
	}
	after := c.Info()
	if after.Fingerprint == before.Fingerprint || !after.NotAfter.After(before.NotAfter) {
		t.Error("the certificate was not renewed")
	}
	if !key.Equal(cert.PrivateKey) {
		t.Error("renewing replaced the key")
	}
	again, err := open(Options{Dir: dir}, func() time.Time { return now })
	if err != nil || again.Info().Fingerprint != after.Fingerprint {
		t.Errorf("the renewed certificate was not saved: %v", err)
	}
}

func TestAddsNamesFromTheSettings(t *testing.T) {
	dir := t.TempDir()
	plain, err := Open(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	named, err := Open(Options{Dir: dir, Names: []string{"Ibramenu.lan", "192.168.1.20"}})
	if err != nil {
		t.Fatal(err)
	}
	info := named.Info()
	if !slices.Contains(info.Names, "ibramenu.lan") || !slices.Contains(info.Names, "192.168.1.20") {
		t.Errorf("names = %v", info.Names)
	}
	if info.Fingerprint == plain.Info().Fingerprint {
		t.Error("the certificate did not change")
	}
	// The same names again: nothing to do.
	same, err := Open(Options{Dir: dir, Names: []string{"ibramenu.lan", "192.168.1.20"}})
	if err != nil || same.Info().Fingerprint != info.Fingerprint {
		t.Errorf("the certificate changed without a reason: %v", err)
	}
}

func TestReplacesAnUnreadableCertificate(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "certificate.pem"), []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(Options{Dir: dir}); err != nil {
		t.Fatal(err)
	}
}

// ownPair writes a certificate and key the way another tool would.
func ownPair(t *testing.T, dir, name string) (certFile, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := selfSigned(key, []string{name}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	certFile, keyFile = filepath.Join(dir, "fullchain.pem"), filepath.Join(dir, "privkey.pem")
	os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}), 0o600)
	os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600)
	return certFile, keyFile
}

func TestUsesYourOwnCertificateAndPicksUpARenewal(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile := ownPair(t, dir, "ibramenu.example.com")
	now := time.Now()
	c, err := open(Options{Dir: filepath.Join(dir, "unused"), CertFile: certFile, KeyFile: keyFile}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	first := c.Info()
	if !first.Own || !slices.Contains(first.Names, "ibramenu.example.com") {
		t.Errorf("info = %+v", first)
	}
	if _, err := os.Stat(filepath.Join(dir, "unused")); err == nil {
		t.Error("IBRAMENU made a certificate of its own although one was given")
	}

	// The renewal tool replaces the files. Within the minute nothing is read.
	ownPair(t, dir, "ibramenu.example.com")
	os.Chtimes(certFile, now.Add(time.Hour), now.Add(time.Hour))
	c.Config().GetCertificate(nil)
	if c.Info().Fingerprint != first.Fingerprint {
		t.Error("the files were read again too soon")
	}
	now = now.Add(2 * checkEvery)
	c.Config().GetCertificate(nil)
	if c.Info().Fingerprint == first.Fingerprint {
		t.Error("the renewed certificate was not picked up")
	}

	// A renewal that goes wrong leaves the working one in use.
	renewed := c.Info().Fingerprint
	os.WriteFile(certFile, []byte("half written"), 0o600)
	now = now.Add(2 * checkEvery)
	if cert, err := c.Config().GetCertificate(nil); err != nil || cert == nil || c.Info().Fingerprint != renewed {
		t.Errorf("a damaged file took HTTPS down: %v", err)
	}
}

func TestRefusesAHalfGivenOrBrokenOwnCertificate(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile := ownPair(t, dir, "a.example.com")
	if _, err := Open(Options{Dir: dir, CertFile: certFile}); err == nil {
		t.Error("a certificate without a key was accepted")
	}
	other := t.TempDir()
	_, otherKey := ownPair(t, other, "b.example.com")
	if _, err := Open(Options{Dir: dir, CertFile: certFile, KeyFile: otherKey}); err == nil {
		t.Error("a key that does not fit was accepted")
	}
	if _, err := Open(Options{Dir: dir, CertFile: certFile, KeyFile: keyFile}); err != nil {
		t.Error(err)
	}
}

func TestParseNames(t *testing.T) {
	got, err := ParseNames(" ibramenu.lan, 192.168.1.20 ,, fd00::5 ")
	if err != nil || !slices.Equal(got, []string{"ibramenu.lan", "192.168.1.20", "fd00::5"}) {
		t.Errorf("got %v, %v", got, err)
	}
	for _, bad := range []string{"https://ibramenu.lan", "ibramenu.lan:8090", "a b", "-x.lan", "*.lan"} {
		if _, err := ParseNames(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestOnePortAnswersHTTPSAndPlainHTTP(t *testing.T) {
	certificates, err := Open(Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener := Listen(inner, certificates.Config())
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "encrypted=%v %s", r.TLS != nil, r.Proto)
	})}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(listener) }()
	address := listener.Addr().String()

	get := func(client *http.Client, url string) string {
		t.Helper()
		response, err := client.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		return string(body)
	}
	if got := get(&http.Client{Transport: &http.Transport{}}, "http://"+address); got != "encrypted=false HTTP/1.1" {
		t.Errorf("plain: %s", got)
	}

	// A browser that was told to trust exactly this certificate.
	pool := x509.NewCertPool()
	pool.AddCert(certificates.current.Leaf)
	for _, http2 := range []bool{false, true} {
		transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}, ForceAttemptHTTP2: http2}
		want := "encrypted=true HTTP/1.1"
		if http2 {
			want = "encrypted=true HTTP/2.0"
		}
		if got := get(&http.Client{Transport: transport}, "https://"+address); got != want {
			t.Errorf("HTTPS: %s, want %s", got, want)
		}
		transport.CloseIdleConnections()
	}

	// A connection that says nothing does not hold up the next one.
	silent, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	if got := get(&http.Client{Transport: &http.Transport{}, Timeout: 3 * time.Second}, "http://"+address); got != "encrypted=false HTTP/1.1" {
		t.Errorf("behind a silent connection: %s", got)
	}

	srv.Close()
	if err := <-served; err != http.ErrServerClosed {
		t.Errorf("stopping: %v", err)
	}
	if _, err := listener.Accept(); err == nil {
		t.Error("a closed port still accepts")
	}
}
