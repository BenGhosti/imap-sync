package imapx

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/BenGhosti/imap-sync/internal/secure"
	"github.com/BenGhosti/imap-sync/internal/store"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

type literalReader struct {
	*bytes.Reader
	size int64
}

func (l *literalReader) Size() int64 { return l.size }

func newLiteral(raw string) *literalReader {
	body := []byte(raw)
	return &literalReader{Reader: bytes.NewReader(body), size: int64(len(body))}
}

func startTestIMAP(t *testing.T) (string, int, *imapmemserver.User) {
	t.Helper()
	mem := imapmemserver.New()
	user := imapmemserver.NewUser("user", "pass")
	mem.AddUser(user)

	srv := imapserver.New(&imapserver.Options{
		NewSession: func(conn *imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), &imapserver.GreetingData{}, nil
		},
		InsecureAuth: true,
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = ln.Close()
	})

	host, portString, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portString)
	if err != nil {
		t.Fatal(err)
	}
	return host, port, user
}

func appendMessage(t *testing.T, user *imapmemserver.User, mailbox, raw string) {
	t.Helper()
	if _, err := user.Append(mailbox, newLiteral(raw), &imap.AppendOptions{}); err != nil {
		t.Fatalf("append to %s: %v", mailbox, err)
	}
}

func testMessage(id, subject, body string) string {
	return "From: Alice <alice@example.com>\r\n" +
		"To: Bob <bob@example.com>\r\n" +
		"Subject: " + subject + "\r\n" +
		"Date: Mon, 02 Jan 2006 15:04:05 -0700\r\n" +
		"Message-ID: <" + id + "@example.com>\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"\r\n" +
		body + "\r\n"
}

func TestTestConnection(t *testing.T) {
	host, port, user := startTestIMAP(t)
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	if err := user.Create("Archive", nil); err != nil {
		t.Fatal(err)
	}

	infos, err := TestConnection(context.Background(), Settings{
		Host: host, Port: port, Security: "none", Username: "user", Password: "pass",
	})
	if err != nil {
		t.Fatalf("TestConnection: %v", err)
	}
	names := make(map[string]bool)
	for _, info := range infos {
		names[info.Name] = info.Selectable
	}
	if !names["INBOX"] || !names["Archive"] {
		t.Fatalf("folders not listed: %+v", infos)
	}

	if _, err := TestConnection(context.Background(), Settings{
		Host: host, Port: port, Security: "none", Username: "user", Password: "wrong",
	}); err == nil {
		t.Fatal("wrong password was accepted")
	}
}

func TestSyncAccountSimulation(t *testing.T) {
	host, port, user := startTestIMAP(t)
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	if err := user.Create("Archive", nil); err != nil {
		t.Fatal(err)
	}
	appendMessage(t, user, "INBOX", testMessage("one@example.com", "First", "first body"))
	appendMessage(t, user, "INBOX", testMessage("two@example.com", "Second", "second body"))
	appendMessage(t, user, "Archive", testMessage("three@example.com", "Archived", "third body"))

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	key := bytes.Repeat([]byte{7}, 32)
	userEnc, err := secure.Encrypt(key, []byte("user"))
	if err != nil {
		t.Fatal(err)
	}
	passEnc, err := secure.Encrypt(key, []byte("pass"))
	if err != nil {
		t.Fatal(err)
	}
	accountID, err := st.CreateAccount(ctx, &store.Account{
		Name: "Test", Email: "user@example.com", Host: host, Port: port,
		Security: "none", UsernameEnc: userEnc, PasswordEnc: passEnc,
		Enabled: true, SyncIntervalMinutes: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	account, err := st.AccountByID(ctx, accountID)
	if err != nil || account == nil {
		t.Fatalf("account: %+v, %v", account, err)
	}
	inbox, err := st.EnsureFolder(ctx, accountID, "INBOX", "/", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetFolderSelected(ctx, inbox.ID, true); err != nil {
		t.Fatal(err)
	}
	archive, err := st.EnsureFolder(ctx, accountID, "Archive", "/", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetFolderSelected(ctx, archive.ID, true); err != nil {
		t.Fatal(err)
	}

	dataDir := t.TempDir()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	if err := SyncAccount(ctx, st, key, account, dataDir, logger, nil); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if n, err := st.CountMessagesForFolder(ctx, inbox.ID); err != nil || n != 2 {
		t.Fatalf("INBOX count = %d, %v", n, err)
	}
	if n, err := st.CountMessagesForFolder(ctx, archive.ID); err != nil || n != 1 {
		t.Fatalf("Archive count = %d, %v", n, err)
	}

	reloaded, err := st.AccountByID(ctx, accountID)
	if err != nil || reloaded.LastSyncStatus != "ok" || reloaded.LastSyncAt == 0 {
		t.Fatalf("account state: %+v, %v", reloaded, err)
	}
	runs, err := st.ListSyncRuns(ctx, accountID, 10)
	if err != nil || len(runs) != 1 || runs[0].Status != "ok" || runs[0].NewMessages != 3 {
		t.Fatalf("runs: %+v, %v", runs, err)
	}

	rows, err := st.DB().QueryContext(ctx, `SELECT path FROM messages ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	rows.Close()
	if len(paths) != 3 {
		t.Fatalf("stored paths = %d, want 3", len(paths))
	}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		if !strings.Contains(string(data), "body") {
			t.Fatalf("message %s has no body", p)
		}
	}

	// A second sync must be incremental and not duplicate anything.
	if err := SyncAccount(ctx, st, key, account, dataDir, logger, nil); err != nil {
		t.Fatalf("second sync: %v", err)
	}
	if n, _ := st.CountMessagesForFolder(ctx, inbox.ID); n != 2 {
		t.Fatalf("INBOX count after second sync = %d, want 2", n)
	}
	runs, _ = st.ListSyncRuns(ctx, accountID, 10)
	if len(runs) == 0 || runs[0].NewMessages != 0 {
		t.Fatalf("second run new messages = %+v", runs)
	}

	// A new server message is picked up on the next sync.
	appendMessage(t, user, "INBOX", testMessage("four@example.com", "Third", "fourth body"))
	if err := SyncAccount(ctx, st, key, account, dataDir, logger, nil); err != nil {
		t.Fatalf("third sync: %v", err)
	}
	if n, _ := st.CountMessagesForFolder(ctx, inbox.ID); n != 3 {
		t.Fatalf("INBOX count after third sync = %d, want 3", n)
	}
	runs, _ = st.ListSyncRuns(ctx, accountID, 10)
	if len(runs) == 0 || runs[0].NewMessages != 1 {
		t.Fatalf("third run new messages = %+v", runs)
	}
}
