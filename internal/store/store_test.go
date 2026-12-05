package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestUsersAndSessions(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	n, err := st.CountUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("CountUsers = %d, want 0", n)
	}

	user, err := st.CreateUser(ctx, "admin", "$argon2id$dummy", []byte("sealed"), true)
	if err != nil {
		t.Fatal(err)
	}
	if !user.TOTPEnabled || user.Username != "admin" {
		t.Fatalf("unexpected user: %+v", user)
	}

	byName, err := st.UserByUsername(ctx, "ADMIN")
	if err != nil || byName == nil || byName.ID != user.ID {
		t.Fatalf("UserByUsername: %+v, %v", byName, err)
	}

	sess, raw, err := st.CreateSession(ctx, user.ID, StageAuth, time.Hour, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	if raw == "" || sess.TokenHash == "" {
		t.Fatal("empty session token")
	}
	loaded, err := st.SessionByToken(ctx, raw)
	if err != nil || loaded == nil || loaded.UserID != user.ID {
		t.Fatalf("SessionByToken: %+v, %v", loaded, err)
	}

	count, err := st.CountSessions(ctx, user.ID)
	if err != nil || count != 1 {
		t.Fatalf("CountSessions = %d, %v", count, err)
	}

	if err := st.DeleteSession(ctx, sess.TokenHash); err != nil {
		t.Fatal(err)
	}
	loaded, err = st.SessionByToken(ctx, raw)
	if err != nil || loaded != nil {
		t.Fatalf("session still present: %+v, %v", loaded, err)
	}
}

func TestAccountsAndStats(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	id, err := st.CreateAccount(ctx, &Account{
		Name: "Example", Email: "user@example.com", Host: "imap.example.com",
		Port: 993, Security: "tls", UsernameEnc: []byte("u"), PasswordEnc: []byte("p"),
		Enabled: true, SyncIntervalMinutes: 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	acc, err := st.AccountByID(ctx, id)
	if err != nil || acc == nil || acc.Name != "Example" || !acc.Enabled {
		t.Fatalf("AccountByID: %+v, %v", acc, err)
	}

	stats, err := st.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Accounts != 1 || stats.Enabled != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}

	if err := st.DeleteAccount(ctx, id); err != nil {
		t.Fatal(err)
	}
	acc, err = st.AccountByID(ctx, id)
	if err != nil || acc != nil {
		t.Fatalf("account still present: %+v, %v", acc, err)
	}
}

func TestSingleAdmin(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	if _, err := st.CreateUser(ctx, "admin", "$argon2id$dummy", []byte("sealed"), true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(ctx, "second", "$argon2id$dummy", []byte("sealed"), true); !errors.Is(err, ErrAlreadySetup) {
		t.Fatalf("second CreateUser error = %v, want ErrAlreadySetup", err)
	}
}

func TestConsumeTOTPStep(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	user, err := st.CreateUser(ctx, "admin", "$argon2id$dummy", []byte("sealed"), true)
	if err != nil {
		t.Fatal(err)
	}

	ok, err := st.ConsumeTOTPStep(ctx, user.ID, 100)
	if err != nil || !ok {
		t.Fatalf("first step = %v, %v; want true", ok, err)
	}
	if ok, err = st.ConsumeTOTPStep(ctx, user.ID, 100); err != nil || ok {
		t.Fatalf("replayed step = %v, %v; want false", ok, err)
	}
	if ok, err = st.ConsumeTOTPStep(ctx, user.ID, 99); err != nil || ok {
		t.Fatalf("older step = %v, %v; want false", ok, err)
	}
	if ok, err = st.ConsumeTOTPStep(ctx, user.ID, 101); err != nil || !ok {
		t.Fatalf("next step = %v, %v; want true", ok, err)
	}
}
