package export

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BenGhosti/imap-sync/internal/store"
)

func TestWriteMBOXAndEscape(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "message.eml")
	raw := "From: Alice <alice@example.com>\r\nSubject: Test\r\n\r\nHello\r\nFrom here on it is body\r\n"
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	written, skipped, err := WriteMBOX(&buf, []*store.Message{{
		Path: path, FromAddr: "Alice <alice@example.com>", SentAt: 1700000000,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if written != 1 || skipped != 0 {
		t.Fatalf("written=%d skipped=%d", written, skipped)
	}
	out := buf.String()
	if !strings.HasPrefix(out, "From Alice <alice@example.com> ") {
		t.Fatalf("missing mbox separator: %q", out)
	}
	if !strings.Contains(out, "\n>From here on it is body") {
		t.Fatalf("From line was not escaped: %q", out)
	}
	if !strings.HasSuffix(out, "\n\n") {
		t.Fatalf("missing message terminator: %q", out)
	}

	if _, skipped, err = WriteMBOX(&buf, []*store.Message{{Path: filepath.Join(dir, "missing.eml")}}); err != nil {
		t.Fatal(err)
	} else if skipped != 1 {
		t.Fatalf("missing file skipped=%d, want 1", skipped)
	}
}

func TestWriteAccountZIP(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	accountID, err := st.CreateAccount(ctx, &store.Account{
		Name: "Example", Email: "user@example.com", Host: "imap.example.com",
		Port: 993, Security: "tls", UsernameEnc: []byte("u"), PasswordEnc: []byte("p"),
		Enabled: true, SyncIntervalMinutes: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	account, _ := st.AccountByID(ctx, accountID)
	folder, err := st.EnsureFolder(ctx, accountID, "INBOX", "/", true)
	if err != nil {
		t.Fatal(err)
	}
	raw := "From: Alice <alice@example.com>\r\nSubject: Test\r\n\r\nBody\r\n"
	path := filepath.Join(t.TempDir(), "message.eml")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.InsertMessage(ctx, &store.Message{
		AccountID: accountID, FolderID: folder.ID, UID: 1,
		MessageID: "one@example.com", Subject: "Test", FromAddr: "alice@example.com",
		SentAt: time.Now().Unix(), Size: int64(len(raw)), Path: path,
		SHA256: "abc", CreatedAt: time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := WriteAccountZIP(ctx, &buf, st, account, []*store.Folder{folder}, "mbox"); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range zr.File {
		if f.Name != "inbox.mbox" {
			continue
		}
		found = true
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(rc)
		rc.Close()
		if !bytes.Contains(data, []byte("Subject: Test")) {
			t.Fatalf("mbox entry missing message: %q", data)
		}
	}
	if !found {
		t.Fatal("inbox.mbox not present in zip")
	}
}
