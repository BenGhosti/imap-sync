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

func TestFoldersAndMessages(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	accountID, err := st.CreateAccount(ctx, &Account{
		Name: "Example", Email: "user@example.com", Host: "imap.example.com",
		Port: 993, Security: "tls", UsernameEnc: []byte("u"), PasswordEnc: []byte("p"),
		Enabled: true, SyncIntervalMinutes: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	account, err := st.AccountByID(ctx, accountID)
	if err != nil || account.Slug != "user-example-com" {
		t.Fatalf("account slug: %+v, %v", account, err)
	}

	inbox, err := st.EnsureFolder(ctx, accountID, "INBOX", "/", true)
	if err != nil || inbox.Slug != "inbox" {
		t.Fatalf("inbox: %+v, %v", inbox, err)
	}
	sent, err := st.EnsureFolder(ctx, accountID, "Sent Items", "/", true)
	if err != nil || sent.Slug != "sent-items" {
		t.Fatalf("sent: %+v, %v", sent, err)
	}
	// A colliding slug gets a numeric suffix.
	collision, err := st.EnsureFolder(ctx, accountID, "Sent/Items", "/", true)
	if err != nil || collision.Slug != "sent-items-2" {
		t.Fatalf("collision: %+v, %v", collision, err)
	}
	// Existing folders are returned, not duplicated.
	again, err := st.EnsureFolder(ctx, accountID, "INBOX", "/", true)
	if err != nil || again.ID != inbox.ID {
		t.Fatalf("ensure existing: %+v, %v", again, err)
	}

	if err := st.SetFolderSelected(ctx, inbox.ID, true); err != nil {
		t.Fatal(err)
	}
	selected, err := st.ListSelectedFolders(ctx, accountID)
	if err != nil || len(selected) != 1 || selected[0].ID != inbox.ID {
		t.Fatalf("selected: %+v, %v", selected, err)
	}

	if err := st.SetFolderSyncState(ctx, inbox.ID, 42, 10, 5, 1234); err != nil {
		t.Fatal(err)
	}
	reloaded, err := st.FolderByID(ctx, inbox.ID)
	if err != nil || reloaded.UIDValidity != 42 || reloaded.UIDNext != 10 || reloaded.LastUID != 5 {
		t.Fatalf("folder state: %+v, %v", reloaded, err)
	}

	msg := &Message{
		AccountID: accountID, FolderID: inbox.ID, UID: 5,
		MessageID: "one@example.com", Subject: "Hello", FromAddr: "a@example.com",
		ToAddr: "b@example.com", SentAt: 100, Size: 10, Flags: `\Seen`,
		Path: "/tmp/one", SHA256: "abc", CreatedAt: 100,
	}
	inserted, err := st.InsertMessage(ctx, msg)
	if err != nil || !inserted {
		t.Fatalf("insert: %v, %v", inserted, err)
	}
	inserted, err = st.InsertMessage(ctx, msg)
	if err != nil || inserted {
		t.Fatalf("duplicate insert: %v, %v", inserted, err)
	}
	if n, err := st.CountMessagesForFolder(ctx, inbox.ID); err != nil || n != 1 {
		t.Fatalf("count = %d, %v", n, err)
	}
	if err := st.DeleteFolderMessages(ctx, inbox.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := st.CountMessagesForFolder(ctx, inbox.ID); n != 0 {
		t.Fatalf("count after delete = %d", n)
	}
}

func TestSyncRunsAndInterruption(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	accountID, err := st.CreateAccount(ctx, &Account{
		Name: "Example", Email: "user@example.com", Host: "imap.example.com",
		Port: 993, Security: "tls", UsernameEnc: []byte("u"), PasswordEnc: []byte("p"),
		Enabled: true, SyncIntervalMinutes: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	runID, err := st.CreateSyncRun(ctx, accountID)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateSyncRunProgress(ctx, runID, 3, 10); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishSyncRun(ctx, runID, "ok", ""); err != nil {
		t.Fatal(err)
	}
	runs, err := st.ListSyncRuns(ctx, accountID, 5)
	if err != nil || len(runs) != 1 || runs[0].Status != "ok" || runs[0].NewMessages != 3 {
		t.Fatalf("runs: %+v, %v", runs, err)
	}
	if err := st.SetAccountSyncState(ctx, accountID, "ok", "", 100); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAccountSyncStatus(ctx, accountID, "running", ""); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkInterrupted(ctx); err != nil {
		t.Fatal(err)
	}
	account, err := st.AccountByID(ctx, accountID)
	if err != nil || account.LastSyncStatus != "error" {
		t.Fatalf("account after interruption: %+v, %v", account, err)
	}

	// A first sync (last_sync_at = 0) is never due automatically.
	freshID, err := st.CreateAccount(ctx, &Account{
		Name: "Fresh", Email: "fresh@example.com", Host: "imap.example.com",
		Port: 993, Security: "tls", UsernameEnc: []byte("u"), PasswordEnc: []byte("p"),
		Enabled: true, SyncIntervalMinutes: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if due, err := st.DueAccounts(ctx, 200); err != nil {
		t.Fatal(err)
	} else {
		for _, a := range due {
			if a.ID == freshID {
				t.Fatalf("fresh account is due before its first sync")
			}
		}
	}
	if err := st.SetAccountSyncState(ctx, freshID, "ok", "", 100); err != nil {
		t.Fatal(err)
	}
	due, err := st.DueAccounts(ctx, 200)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range due {
		if a.ID == freshID {
			found = true
		}
	}
	if !found {
		t.Fatalf("fresh account not due after its interval: %+v", due)
	}
}
