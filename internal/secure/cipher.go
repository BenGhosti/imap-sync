// Package secure contains the cryptographic building blocks used by imap-sync:
// the app key, AES-GCM sealing, Argon2id password hashing, random tokens and
// TOTP helpers.
package secure

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// KeySize is the size of the application key in bytes (AES-256).
const KeySize = 32

var (
	// ErrInvalidKey is returned when a key file does not contain exactly 32 bytes.
	ErrInvalidKey = errors.New("invalid key length")
	// ErrDecrypt is returned when a ciphertext cannot be authenticated.
	ErrDecrypt = errors.New("decryption failed")
)

// LoadOrCreateKey loads a raw 32-byte key from path, creating it with mode 0600
// when it does not exist yet. The parent directory is created if necessary.
func LoadOrCreateKey(path string) ([]byte, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("create key directory: %w", err)
		}
	}

	// #nosec G304 -- path is derived from DATA_DIR, not from user input.
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if len(data) != KeySize {
			return nil, fmt.Errorf("%w: %s has %d bytes, want %d", ErrInvalidKey, path, len(data), KeySize)
		}
		return data, nil
	case !errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("read key: %w", err)
	}

	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate key: %w", err)
	}

	// #nosec G304 -- path is derived from DATA_DIR, not from user input.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create key: %w", err)
	}
	defer f.Close()
	if _, err := f.Write(key); err != nil {
		return nil, fmt.Errorf("write key: %w", err)
	}
	if err := f.Sync(); err != nil {
		return nil, fmt.Errorf("sync key: %w", err)
	}
	return key, nil
}

// Encrypt seals plaintext with AES-256-GCM. The returned blob is
// version(1) || nonce || ciphertext.
func Encrypt(key, plaintext []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}
	out := make([]byte, 0, 1+len(nonce)+len(plaintext)+gcm.Overhead())
	out = append(out, 1) // format version, also used as AAD
	out = append(out, nonce...)
	out = gcm.Seal(out, nonce, plaintext, out[:1])
	return out, nil
}

// Decrypt opens a blob created by Encrypt.
func Decrypt(key, blob []byte) ([]byte, error) {
	if len(blob) < 2 {
		return nil, ErrDecrypt
	}
	if blob[0] != 1 {
		return nil, fmt.Errorf("%w: unsupported version %d", ErrDecrypt, blob[0])
	}
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	if len(blob) < 1+gcm.NonceSize() {
		return nil, ErrDecrypt
	}
	nonce := blob[1 : 1+gcm.NonceSize()]
	ciphertext := blob[1+gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, blob[:1])
	if err != nil {
		return nil, ErrDecrypt
	}
	return plaintext, nil
}

// EncryptString seals a string and returns base64url encoding.
func EncryptString(key []byte, s string) (string, error) {
	blob, err := Encrypt(key, []byte(s))
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(blob), nil
}

// DecryptString opens a base64url string created by EncryptString.
func DecryptString(key []byte, s string) (string, error) {
	blob, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return "", ErrDecrypt
	}
	plaintext, err := Decrypt(key, blob)
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}

// SealJSON serialises v as JSON and seals it.
func SealJSON(key []byte, v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return EncryptString(key, string(raw))
}

// OpenJSON opens a sealed JSON value into v.
func OpenJSON(key []byte, s string, v any) error {
	raw, err := DecryptString(key, s)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), v)
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, ErrInvalidKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
