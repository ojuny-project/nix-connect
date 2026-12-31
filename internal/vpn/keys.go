package vpn

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/curve25519"
)

const keySize = 32

// GenerateKey creates a WireGuard private/public pair encoded as base64.
func GenerateKey() (private, public string, err error) {
	raw := make([]byte, keySize)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	raw[0] &= 248
	raw[31] &= 127
	raw[31] |= 64
	derived, err := curve25519.X25519(raw, curve25519.Basepoint)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(raw), base64.StdEncoding.EncodeToString(derived), nil
}

// PublicFromPrivate derives the public key from a base64 WireGuard private key.
func PublicFromPrivate(private string) (string, error) {
	raw, err := decodeKey(private)
	if err != nil {
		return "", err
	}
	derived, err := curve25519.X25519(raw, curve25519.Basepoint)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(derived), nil
}

func decodeKey(text string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil {
		return nil, err
	}
	if len(raw) != keySize {
		return nil, fmt.Errorf("vpn: key is %d bytes, want %d", len(raw), keySize)
	}
	return raw, nil
}

// ValidateKey checks a base64 WireGuard key.
func ValidateKey(text string) error {
	_, err := decodeKey(text)
	return err
}

// LoadOrCreateKey loads a base64 private key file or creates a new one.
func LoadOrCreateKey(path string) (private, public string, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", "", err
	}
	data, err := os.ReadFile(path)
	if err == nil {
		private = strings.TrimSpace(string(data))
		if err := ValidateKey(private); err != nil {
			return "", "", fmt.Errorf("vpn: parse key %s: %w", path, err)
		}
		public, err = PublicFromPrivate(private)
		return private, public, err
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", "", err
	}
	private, public, err = GenerateKey()
	if err != nil {
		return "", "", err
	}
	if err := os.WriteFile(path, []byte(private+"\n"), 0o600); err != nil {
		return "", "", err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return "", "", err
	}
	return private, public, nil
}
