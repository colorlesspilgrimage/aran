// Package secrets seals per-org credentials (provider keys, OAuth tokens, mail
// and lookup credentials) at rest with AES-256-GCM under a master key.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

var (
	ErrNoKey     = errors.New("secrets: no master key")
	ErrBadCipher = errors.New("secrets: ciphertext is corrupt or the key is wrong")
)

// Sealer seals and opens secrets with one master key.
type Sealer struct {
	aead cipher.AEAD
}

// New builds a sealer from a 32-byte key.
func New(key []byte) (*Sealer, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("secrets: key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead: aead}, nil
}

// ParseKey accepts 64 hex chars or base64 (raw or std) of 32 bytes.
func ParseKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, ErrNoKey
	}
	if b, err := hex.DecodeString(s); err == nil && len(b) == 32 {
		return b, nil
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == 32 {
			return b, nil
		}
	}
	return nil, errors.New("secrets: key must be 32 bytes as 64 hex chars or base64")
}

// FromEnv loads the master key from ARAN_MASTER_KEY.
func FromEnv() (*Sealer, error) {
	key, err := ParseKey(os.Getenv("ARAN_MASTER_KEY"))
	if err != nil {
		return nil, err
	}
	return New(key)
}

// FromFile loads the master key from a file (hex or base64, trailing newline ok).
func FromFile(path string) (*Sealer, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := ParseKey(string(b))
	if err != nil {
		return nil, err
	}
	return New(key)
}

// GenerateKey returns a fresh random 32-byte key.
func GenerateKey() ([]byte, error) {
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	return key, nil
}

// Seal encrypts plaintext; the org id is bound as additional data so a
// ciphertext cannot be replayed against another org's row.
func (s *Sealer) Seal(orgID string, plaintext []byte) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	out := append([]byte("v1:"), nonce...)
	out = s.aead.Seal(out, nonce, plaintext, []byte(orgID))
	return out, nil
}

// Open decrypts a sealed value bound to orgID.
func (s *Sealer) Open(orgID string, ciphertext []byte) ([]byte, error) {
	if len(ciphertext) < 4 || string(ciphertext[:3]) != "v1:" {
		return nil, ErrBadCipher
	}
	body := ciphertext[3:]
	ns := s.aead.NonceSize()
	if len(body) < ns {
		return nil, ErrBadCipher
	}
	nonce, ct := body[:ns], body[ns:]
	pt, err := s.aead.Open(nil, nonce, ct, []byte(orgID))
	if err != nil {
		return nil, ErrBadCipher
	}
	return pt, nil
}
