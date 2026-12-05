package secure

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestEncryptDecryptRoundTrip(t *testing.T) {
	key := make([]byte, KeySize)
	for i := range key {
		key[i] = byte(i)
	}

	blob, err := Encrypt(key, []byte("hunter2"))
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if bytes.Contains(blob, []byte("hunter2")) {
		t.Fatal("ciphertext contains plaintext")
	}
	got, err := Decrypt(key, blob)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if string(got) != "hunter2" {
		t.Fatalf("got %q, want hunter2", got)
	}
}

func TestDecryptRejectsTampering(t *testing.T) {
	key := make([]byte, KeySize)
	blob, err := Encrypt(key, []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	blob[len(blob)-1] ^= 0x01
	if _, err := Decrypt(key, blob); err == nil {
		t.Fatal("tampered ciphertext was accepted")
	}

	other := make([]byte, KeySize)
	other[0] = 1
	good, _ := Encrypt(key, []byte("secret"))
	if _, err := Decrypt(other, good); err == nil {
		t.Fatal("wrong key was accepted")
	}
}

func TestPasswordHashing(t *testing.T) {
	hash, err := HashPasswordWithParams("correct horse battery staple", Argon2Params{
		Memory: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$") {
		t.Fatalf("unexpected hash format: %s", hash)
	}
	ok, err := VerifyPassword(hash, "correct horse battery staple")
	if err != nil || !ok {
		t.Fatalf("VerifyPassword(correct) = %v, %v", ok, err)
	}
	ok, err = VerifyPassword(hash, "wrong")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("wrong password was accepted")
	}
}

func TestRecoveryCodes(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	code := RecoveryCode()
	if len(code) != 14 {
		t.Fatalf("code length = %d, want 14", len(code))
	}
	if !strings.Contains(code, "-") {
		t.Fatalf("code %q has no separators", code)
	}
	hash := RecoveryHash(key, code)
	if !VerifyRecoveryHash(key, strings.ToLower(code), hash) {
		t.Fatal("normalized code did not verify")
	}
	if VerifyRecoveryHash(key, "AAAA-BBBB-CCCC", hash) {
		t.Fatal("wrong code verified")
	}
}

func TestPasswordTooLong(t *testing.T) {
	long := strings.Repeat("a", MaxPasswordBytes+1)
	if _, err := HashPassword(long); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("HashPassword(long) error = %v, want ErrPasswordTooLong", err)
	}
	hash, err := HashPasswordWithParams("short", Argon2Params{
		Memory: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
	})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := VerifyPassword(hash, long); err != nil || ok {
		t.Fatalf("VerifyPassword(long) = %v, %v; want false, nil", ok, err)
	}
}
