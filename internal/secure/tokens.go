package secure

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

// RandomToken returns n cryptographically random bytes encoded as base64url
// without padding. It is suitable for session identifiers and CSRF tokens.
func RandomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("secure: crypto/rand failed: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// RandomHex returns n random bytes as a hex string.
func RandomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("secure: crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// HashToken hashes a high-entropy token for storage (SHA-256, hex).
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// recoveryAlphabet avoids ambiguous characters (0/O, 1/I/L).
const recoveryAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

// RecoveryCode returns a human-friendly recovery code in the form
// XXXX-XXXX-XXXX.
func RecoveryCode() string {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		panic("secure: crypto/rand failed: " + err.Error())
	}
	out := make([]byte, 0, 14)
	for i, b := range raw {
		if i == 4 || i == 8 {
			out = append(out, '-')
		}
		out = append(out, recoveryAlphabet[int(b)%len(recoveryAlphabet)])
	}
	return string(out)
}

// NormalizeRecoveryCode uppercases a code and strips spaces and dashes so that
// user input is accepted in a forgiving way.
func NormalizeRecoveryCode(code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	code = strings.ReplaceAll(code, "-", "")
	code = strings.ReplaceAll(code, " ", "")
	return code
}

// RecoveryHash derives a keyed hash for a recovery code. A keyed hash is
// appropriate here because the codes carry high entropy and verification must
// stay cheap enough to try every stored code.
func RecoveryHash(key []byte, code string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("recovery:" + NormalizeRecoveryCode(code)))
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyRecoveryHash compares a candidate code against a stored hash in
// constant time.
func VerifyRecoveryHash(key []byte, code, want string) bool {
	return hmac.Equal([]byte(RecoveryHash(key, code)), []byte(want))
}
