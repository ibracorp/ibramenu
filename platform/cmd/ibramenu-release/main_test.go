package main

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/agent/release"
)

// signed writes a release with one program for each kind of processor, and
// returns the folders that attach is given.
func signed(t *testing.T, version string) (publicFile, sigDir, agentDir string, key []byte) {
	t.Helper()
	dir := t.TempDir()
	private, public, err := release.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	key, _ = release.PrivateKey(private)
	publicFile = filepath.Join(dir, "public-key")
	sigDir, agentDir = filepath.Join(dir, "signatures"), filepath.Join(dir, "agents")
	write(t, publicFile, "# The release key of the project.\n\n  "+public+"\n")
	for _, arch := range architectures {
		program := []byte("the agent for " + arch)
		signature, err := release.Sign(key, version, arch, program)
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(agentDir, "ibramenu-agent-linux-"+arch), string(program))
		write(t, filepath.Join(sigDir, version, "ibramenu-agent-linux-"+arch+".sig"), string(signature))
	}
	return publicFile, sigDir, agentDir, key
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAttachPutsCheckedSignaturesBesideTheAgents(t *testing.T) {
	publicFile, sigDir, agentDir, _ := signed(t, "3.0.0-preview.1")
	if err := attach(publicFile, sigDir, "3.0.0-preview.1", agentDir); err != nil {
		t.Fatal(err)
	}
	for _, arch := range architectures {
		name := "ibramenu-agent-linux-" + arch
		got, err := os.ReadFile(filepath.Join(agentDir, name+".sig"))
		want, _ := os.ReadFile(filepath.Join(sigDir, "3.0.0-preview.1", name+".sig"))
		if err != nil || string(got) != string(want) {
			t.Errorf("%s has no signature beside it: %v", name, err)
		}
	}
}

func TestAttachRefusesWhatWasNotSigned(t *testing.T) {
	const version = "3.0.0-preview.1"
	for _, test := range []struct {
		name   string
		change func(t *testing.T, publicFile, sigDir, agentDir string)
		want   string
	}{
		{"no release key", func(t *testing.T, publicFile, _, _ string) { os.Remove(publicFile) }, "no release key yet"},
		{"an empty key file", func(t *testing.T, publicFile, _, _ string) { write(t, publicFile, "# nothing yet\n") }, "holds no release key"},
		{"another key", func(t *testing.T, publicFile, _, _ string) {
			_, public, _ := release.NewKey()
			write(t, publicFile, public+"\n")
		}, "not signed by the project's release key"},
		{"no signature for one kind of processor", func(t *testing.T, _, sigDir, _ string) {
			os.Remove(filepath.Join(sigDir, version, "ibramenu-agent-linux-arm64.sig"))
		}, "is not signed for arm64"},
		{"a program that changed", func(t *testing.T, _, _, agentDir string) {
			write(t, filepath.Join(agentDir, "ibramenu-agent-linux-amd64"), "something else")
		}, "not the one that was signed"},
		{"the signature of the other kind of processor", func(t *testing.T, _, sigDir, agentDir string) {
			other, _ := os.ReadFile(filepath.Join(sigDir, version, "ibramenu-agent-linux-arm64.sig"))
			program, _ := os.ReadFile(filepath.Join(agentDir, "ibramenu-agent-linux-arm64"))
			write(t, filepath.Join(sigDir, version, "ibramenu-agent-linux-amd64.sig"), string(other))
			write(t, filepath.Join(agentDir, "ibramenu-agent-linux-amd64"), string(program))
		}, "is for arm64"},
	} {
		publicFile, sigDir, agentDir, _ := signed(t, version)
		test.change(t, publicFile, sigDir, agentDir)
		err := attach(publicFile, sigDir, version, agentDir)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: got %v, want an error with %q", test.name, err, test.want)
		}
		if _, err := os.Stat(filepath.Join(agentDir, "ibramenu-agent-linux-arm64.sig")); err == nil {
			t.Errorf("%s: a signature was put beside an agent all the same", test.name)
		}
	}
}

// The signatures of one version must not pass for another, or an old
// release could be published again under a new number.
func TestAttachRefusesTheSignaturesOfAnotherVersion(t *testing.T) {
	publicFile, sigDir, agentDir, _ := signed(t, "3.0.0-preview.1")
	if err := os.Rename(filepath.Join(sigDir, "3.0.0-preview.1"), filepath.Join(sigDir, "3.0.0-preview.2")); err != nil {
		t.Fatal(err)
	}
	err := attach(publicFile, sigDir, "3.0.0-preview.2", agentDir)
	if err == nil || !strings.Contains(err.Error(), "is for version 3.0.0-preview.1") {
		t.Errorf("got %v", err)
	}
}

// The image must build the agents with the version of Go that go.mod names,
// which is the one release/build-agents.sh uses on the computer that signs.
// With another version the programs differ and the signatures do not fit.
func TestTheImageUsesTheSameGoAsTheSigningComputer(t *testing.T) {
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	dockerfile, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	version := regexp.MustCompile(`(?m)^go (\d+\.\d+\.\d+)$`).FindSubmatch(mod)
	if version == nil {
		t.Fatal("go.mod names no exact version of Go, such as 1.27.5")
	}
	// The image is named by its version and by its exact contents.
	want := regexp.MustCompile(`golang:` + regexp.QuoteMeta(string(version[1])) + `-alpine@sha256:[0-9a-f]{64} AS build`)
	if !want.Match(dockerfile) {
		t.Errorf("the Dockerfile does not build with golang:%s-alpine@sha256:..., named by its contents", version[1])
	}
}

func TestTheProjectKeyIsWrittenAsItsPublicHalfOnly(t *testing.T) {
	file := filepath.Join(t.TempDir(), "public-key")
	if err := projectKey(file); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "PRIVATE") {
		t.Fatal("the private key was written to the file")
	}
	if trusted, err := release.Trusted(publicKeys(string(raw))); err != nil || len(trusted) != 1 {
		t.Fatalf("the file does not hold one public key: %v", err)
	}
	// A second key is never made over the first.
	if err := projectKey(file); err == nil || !strings.Contains(err.Error(), "exists already") {
		t.Errorf("got %v", err)
	}
	if again, _ := os.ReadFile(file); string(again) != string(raw) {
		t.Error("the public key was replaced")
	}
}

// The two halves of a key look alike. A private key in the place of the
// public one must be refused loudly, never built into an agent.
func TestAPrivateKeyIsRefusedWhereAPublicOneBelongs(t *testing.T) {
	private, public, err := release.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(private, release.PrivatePrefix) || strings.HasPrefix(public, release.PrivatePrefix) {
		t.Fatal("the halves of a new key cannot be told apart")
	}
	if _, err := release.Trusted(publicKeys(private + "\n")); err == nil || !strings.Contains(err.Error(), "PRIVATE") {
		t.Errorf("got %v", err)
	}
	// A key from before the prefix existed still signs.
	if _, err := release.PrivateKey(strings.TrimPrefix(private, release.PrivatePrefix)); err != nil {
		t.Error(err)
	}
	// The project's own file, once it exists.
	if raw, err := os.ReadFile("../../release/public-key"); err == nil {
		if trusted, err := release.Trusted(publicKeys(string(raw))); err != nil || len(trusted) == 0 {
			t.Errorf("release/public-key does not hold a public key: %v", err)
		}
	}
}

// A spare key is added below the first, and agents accept a release signed
// with either. Nothing private is written.
func TestASpareKeyIsAddedBesideTheFirst(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "public-key")
	if err := spareKey(file); err == nil {
		t.Fatal("a spare was made for a project without a key")
	}
	first, firstPublic, err := release.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(firstPublic), 0o644); err != nil { // no line break at the end
		t.Fatal(err)
	}
	if err := spareKey(file); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(file)
	if strings.Contains(string(raw), "PRIVATE") {
		t.Fatal("a private key was written to the file")
	}
	trusted, err := release.Trusted(publicKeys(string(raw)))
	if err != nil || len(trusted) != 2 {
		t.Fatalf("the file does not hold two public keys: %v\n%s", err, raw)
	}
	// The first key still signs what agents with both keys accept.
	key, err := release.PrivateKey(first)
	if err != nil {
		t.Fatal(err)
	}
	program := []byte("an agent")
	signature, err := release.Sign(key, "3.0.1", "amd64", program)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := release.Verify(signature, program, trusted, "3.0.0", "amd64"); err != nil {
		t.Errorf("signed with the first key: %v", err)
	}
	// And so does a key that is only second in the list.
	if _, err := release.Verify(signature, program, []ed25519.PublicKey{trusted[1], trusted[0]}, "3.0.0", "amd64"); err != nil {
		t.Errorf("with the keys the other way round: %v", err)
	}
	if _, err := release.Verify(signature, program, trusted[1:], "3.0.0", "amd64"); err == nil {
		t.Error("the spare alone accepted what the first key signed")
	}
	// Never a third: a spare for the spare is a decision, not a slip.
	if err := spareKey(file); err == nil || !strings.Contains(err.Error(), "holds 2 keys") {
		t.Errorf("a second spare: %v", err)
	}
	if again, _ := os.ReadFile(file); string(again) != string(raw) {
		t.Error("the file changed")
	}
}
