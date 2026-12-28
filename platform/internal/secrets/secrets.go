// Package secrets encrypts what must not be readable in the database, such as
// API tokens. The key is in a file of its own, so a copy of the database alone
// does not reveal them.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

const keyBytes = 32 // AES-256

// Box encrypts and decrypts with one key.
type Box struct{ aead cipher.AEAD }

// Load reads the key file, and creates it with a new key if it does not exist.
func Load(path string) (*Box, error) {
	key, err := readKey(path)
	if errors.Is(err, fs.ErrNotExist) {
		key, err = createKey(path)
	}
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead}, nil
}

func readKey(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("other users can read the key file: run chmod 600 %s", path)
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(text)))
	if err != nil || len(key) != keyBytes {
		return nil, fmt.Errorf("the key file %s is damaged", path)
	}
	return key, nil
}

func createKey(path string) ([]byte, error) {
	key := make([]byte, keyBytes)
	rand.Read(key) // never fails; Go stops the program if there is no randomness
	// O_EXCL: never replace a key, because that would make saved secrets unreadable.
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := file.WriteString(base64.StdEncoding.EncodeToString(key) + "\n"); err != nil {
		file.Close()
		return nil, err
	}
	return key, file.Close()
}

// Seal encrypts a secret. purpose says what it is for, and the same purpose is
// needed to read it, so a secret cannot be moved to another place in the database.
func (b *Box) Seal(secret, purpose string) []byte {
	nonce := make([]byte, b.aead.NonceSize())
	rand.Read(nonce)
	return b.aead.Seal(nonce, nonce, []byte(secret), []byte(purpose))
}

// Open decrypts what Seal made.
func (b *Box) Open(sealed []byte, purpose string) (string, error) {
	size := b.aead.NonceSize()
	if len(sealed) < size {
		return "", errors.New("the saved secret is damaged")
	}
	secret, err := b.aead.Open(nil, sealed[:size], sealed[size:], []byte(purpose))
	if err != nil {
		return "", errors.New("the saved secret cannot be read with this key file")
	}
	return string(secret), nil
}
