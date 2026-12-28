package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func TestVerify(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	_, otherKey, _ := ed25519.GenerateKey(nil)
	file := []byte("the new agent")
	sum := sha256.Sum256(file)
	manifest := func(version, arch string) []byte {
		raw, _ := json.Marshal(Manifest{Version: version, SHA256: hex.EncodeToString(sum[:]), OS: "linux", Arch: arch})
		return raw
	}
	good := manifest("1.2.0", "amd64")

	cases := []struct {
		name     string
		manifest []byte
		sig      []byte
		file     []byte
		wantErr  string
	}{
		{"a signed, newer release", good, ed25519.Sign(key, good), file, ""},
		{"signed by another key, as a taken-over server would", good, ed25519.Sign(otherKey, good), file, "not signed"},
		{"manifest changed after signing", manifest("9.9.9", "amd64"), ed25519.Sign(key, good), file, "not signed"},
		{"another file under a real signature", good, ed25519.Sign(key, good), []byte("something else"), "does not match"},
		{"an older release replayed", manifest("1.0.0", "amd64"), ed25519.Sign(key, manifest("1.0.0", "amd64")), file, "not newer"},
		{"the same release again", manifest("1.1.0", "amd64"), ed25519.Sign(key, manifest("1.1.0", "amd64")), file, "not newer"},
		{"a release for another machine", manifest("1.2.0", "arm64"), ed25519.Sign(key, manifest("1.2.0", "arm64")), file, "not for this machine"},
	}
	for _, c := range cases {
		_, err := Verify(pub, c.manifest, c.sig, c.file, "1.1.0", "linux", "amd64")
		if c.wantErr == "" && err != nil {
			t.Errorf("%s: refused: %v", c.name, err)
		}
		if c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
			t.Errorf("%s: got %v, want an error with %q", c.name, err, c.wantErr)
		}
	}
	if _, err := Verify(nil, good, ed25519.Sign(key, good), file, "1.1.0", "linux", "amd64"); err == nil {
		t.Error("an agent without a release key accepted an update")
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"1.10.0", "1.9.9", true}, {"1.0.0", "1.0.0", false}, {"0.9.0", "1.0.0", false}, {"2.0.0", "1.99.99", true}} {
		if got, err := Newer(c.a, c.b); err != nil || got != c.want {
			t.Errorf("Newer(%s, %s) = %v, %v", c.a, c.b, got, err)
		}
	}
	if _, err := Newer("1.0", "1.0.0"); err == nil {
		t.Error("a malformed version was accepted")
	}
}
