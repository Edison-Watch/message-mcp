// Package secure encrypts message content and media at rest.
//
// The 256-bit key lives in the OS credential store (macOS Keychain, Windows
// Credential Manager, Linux Secret Service). Where none is available (headless
// Linux, containers) it falls back to a 0600 key file in the data directory
// and says so, so the user can decide whether that is acceptable.
package secure

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/zalando/go-keyring"
)

const (
	keyringService = "message-mcp"
	prefix         = "enc:v1:"
)

// Box seals and opens data with AES-256-GCM.
type Box struct {
	aead cipher.AEAD
	// KeySource says where the key came from: "keychain" or "file".
	KeySource string
}

// Open loads (or creates) the key for this data directory.
//
// MESSAGE_MCP_DATA_KEY (32 bytes, base64) takes precedence: on servers the key
// comes from a secret, so it never sits on the same disk as the data.
func Open(dataDir string) (*Box, error) {
	if env := os.Getenv("MESSAGE_MCP_DATA_KEY"); env != "" {
		key, err := base64.StdEncoding.DecodeString(env)
		if err != nil || len(key) != 32 {
			return nil, errors.New("MESSAGE_MCP_DATA_KEY must be 32 random bytes, base64-encoded (openssl rand -base64 32)")
		}
		return New(key, "env")
	}
	account := "data-key:" + dataDir
	keyFile := filepath.Join(dataDir, "data.key")
	var key []byte
	source := "keychain"

	if enc, err := keyring.Get(keyringService, account); err == nil {
		key, err = base64.StdEncoding.DecodeString(enc)
		if err != nil {
			return nil, fmt.Errorf("corrupt key in keychain: %w", err)
		}
	} else if raw, ferr := os.ReadFile(keyFile); ferr == nil {
		key, source = raw, "file"
	} else {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		if kerr := keyring.Set(keyringService, account, base64.StdEncoding.EncodeToString(key)); kerr != nil {
			source = "file"
			if err := os.WriteFile(keyFile, key, 0o600); err != nil {
				return nil, fmt.Errorf("no keychain (%v) and cannot write key file: %w", kerr, err)
			}
		}
	}
	if len(key) != 32 {
		return nil, errors.New("data key must be 32 bytes")
	}
	return New(key, source)
}

// New builds a Box from a raw key (used by tests).
func New(key []byte, source string) (*Box, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead, KeySource: source}, nil
}

// Seal encrypts raw bytes: nonce || ciphertext.
func (b *Box) Seal(plain []byte) []byte {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	return b.aead.Seal(nonce, nonce, plain, nil)
}

// OpenBytes reverses Seal.
func (b *Box) OpenBytes(sealed []byte) ([]byte, error) {
	n := b.aead.NonceSize()
	if len(sealed) < n {
		return nil, errors.New("ciphertext too short")
	}
	return b.aead.Open(nil, sealed[:n], sealed[n:], nil)
}

// SealString encrypts text for a database column.
func (b *Box) SealString(plain string) string {
	return prefix + base64.StdEncoding.EncodeToString(b.Seal([]byte(plain)))
}

// OpenString decrypts a column value; unprefixed values pass through, so
// databases written before encryption keep working.
func (b *Box) OpenString(v string) (string, error) {
	if !strings.HasPrefix(v, prefix) {
		return v, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(v, prefix))
	if err != nil {
		return "", err
	}
	plain, err := b.OpenBytes(raw)
	return string(plain), err
}
