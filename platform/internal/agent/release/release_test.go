package release

import (
	"crypto/ed25519"
	"strings"
	"testing"
)

func key(t *testing.T) (ed25519.PrivateKey, []ed25519.PublicKey) {
	t.Helper()
	private, public, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	priv, err := PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	trusted, err := Trusted(" ," + public + ",")
	if err != nil || len(trusted) != 1 || Public(priv) != public {
		t.Fatalf("keys: %v %v", trusted, err)
	}
	return priv, trusted
}

func TestASignedReleaseIsAccepted(t *testing.T) {
	priv, trusted := key(t)
	program := []byte("the new agent")
	sig, err := Sign(priv, "3.1.0", "amd64", program)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := Verify(sig, program, trusted, "3.0.9", "amd64")
	if err != nil || manifest.Version != "3.1.0" || manifest.Size != int64(len(program)) {
		t.Fatalf("got %+v, %v", manifest, err)
	}
	// A development version counts as the version it is named after.
	if _, err := Verify(sig, program, trusted, "3.0.0-dev", "amd64"); err != nil {
		t.Error(err)
	}
	if shown, err := ReadManifest(sig); err != nil || shown != manifest {
		t.Errorf("shown: %+v %v", shown, err)
	}
}

func TestWhatIsNotAccepted(t *testing.T) {
	priv, trusted := key(t)
	other, otherTrusted := key(t)
	program := []byte("the new agent")
	sig, _ := Sign(priv, "3.1.0", "amd64", program)
	forged, _ := Sign(other, "3.1.0", "amd64", program)
	// The manifest says a newer version, the signature is for the old one.
	edited := []byte(strings.Replace(string(sig), `\"3.1.0\"`, `\"9.0.0\"`, 1))
	if string(edited) == string(sig) {
		t.Fatal("the test did not change the manifest")
	}

	for _, test := range []struct {
		name          string
		sig, program  []byte
		trusted       []ed25519.PublicKey
		current, arch string
		want          string
	}{
		{"a program that was changed", sig, []byte("the new agent!"), trusted, "3.0.0", "amd64", "not the one that was signed"},
		{"another program of the same size", sig, []byte("the bad agent"), trusted, "3.0.0", "amd64", "not the one that was signed"},
		{"a signature by another key", forged, program, trusted, "3.0.0", "amd64", "not signed by the project's release key"},
		{"a manifest that was changed", edited, program, trusted, "3.0.0", "amd64", "not signed by the project's release key"},
		{"an older version", sig, program, trusted, "3.2.0", "amd64", "never goes back"},
		{"the same version", sig, program, trusted, "3.1.0", "amd64", "is not newer"},
		{"the same version in development", sig, program, trusted, "3.1.0-dev", "amd64", "is not newer"},
		{"another kind of processor", sig, program, trusted, "3.0.0", "arm64", "is for amd64"},
		{"an agent without a release key", sig, program, nil, "3.0.0", "amd64", "built without a release key"},
		{"a key that the agent does not trust", sig, program, otherTrusted, "3.0.0", "amd64", "not signed"},
		{"no signature", nil, program, trusted, "3.0.0", "amd64", "cannot be read"},
		{"a signature that is not one", []byte(`{"manifest":"{}","signature":"AAAA"}`), program, trusted, "3.0.0", "amd64", "not signed"},
		{"a current version that cannot be read", sig, program, trusted, "latest", "amd64", "is not a version"},
	} {
		if _, err := Verify(test.sig, test.program, test.trusted, test.current, test.arch); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v", test.name, err)
		}
	}
}

func TestVersions(t *testing.T) {
	for _, test := range []struct {
		a, b  string
		newer bool
	}{
		{"3.0.1", "3.0.0", true}, {"3.1.0", "3.0.9", true}, {"4.0.0", "3.9.9", true}, {"3.0.10", "3.0.9", true},
		{"3.0.0", "3.0.0", false}, {"3.0.0", "3.0.1", false}, {"2.9.9", "3.0.0", false}, {"3.0.1-dev", "3.0.1", false},
		// Previews come in the order of their numbers, before the version they are named after.
		{"3.0.0-preview.2", "3.0.0-preview.1", true}, {"3.0.0-preview.10", "3.0.0-preview.9", true},
		{"3.0.0", "3.0.0-preview.9", true}, {"3.0.0-dev", "3.0.0-preview.9", true}, {"3.0.1-preview.1", "3.0.0", true},
		{"3.0.0-preview.1", "3.0.0-preview.1", false}, {"3.0.0-preview.1", "3.0.0-preview.2", false},
		{"3.0.0-preview.9", "3.0.0", false}, {"3.0.0-preview.9", "3.0.0-dev", false}, {"3.0.0-preview.9", "3.0.1-preview.1", false},
	} {
		if got, err := Newer(test.a, test.b); err != nil || got != test.newer {
			t.Errorf("Newer(%s, %s) = %v, %v", test.a, test.b, got, err)
		}
	}
	for _, bad := range []string{"", "3", "3.0", "3.0.0.1", "v3.0.0", "3.0.x", "3.-1.0", "03.0.0", "3.0.1234567",
		"3.0.0-preview.", "3.0.0-preview.0", "3.0.0-preview.01", "3.0.0-preview.x", "3.0.0-preview.1.2", "3.0.0-preview.-1", "3.0.0-preview.1234567"} {
		if _, err := Newer(bad, "3.0.0"); err == nil {
			t.Errorf("%q passed as a version", bad)
		}
		if _, err := Sign(ed25519.NewKeyFromSeed(make([]byte, 32)), bad, "amd64", []byte("x")); err == nil {
			t.Errorf("%q was signed", bad)
		}
	}
	if _, err := PrivateKey("not a key"); err == nil {
		t.Error("a wrong private key passed")
	}
	if _, err := Trusted("AAAA"); err == nil {
		t.Error("a wrong public key passed")
	}
}
