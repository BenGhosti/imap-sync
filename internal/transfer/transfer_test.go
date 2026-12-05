package transfer

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/BenGhosti/imap-sync/internal/imapx"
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

func startTestIMAP(t *testing.T) (*imapmemserver.Server, string, int) {
	t.Helper()
	mem := imapmemserver.New()
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(conn *imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), &imapserver.GreetingData{}, nil
		},
		InsecureAuth: true,
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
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
	return mem, host, port
}

func appendMessage(t *testing.T, user *imapmemserver.User, id string) {
	t.Helper()
	raw := "From: Alice <alice@example.com>\r\n" +
		"To: Bob <bob@example.com>\r\n" +
		"Subject: " + id + "\r\n" +
		"Date: Mon, 02 Jan 2006 15:04:05 -0700\r\n" +
		"Message-ID: <" + id + "@example.com>\r\n" +
		"\r\nbody " + id + "\r\n"
	data := []byte(raw)
	if _, err := user.Append("INBOX", &literalReader{Reader: bytes.NewReader(data), size: int64(len(data))}, &imap.AppendOptions{}); err != nil {
		t.Fatal(err)
	}
}

func targetCount(t *testing.T, user *imapmemserver.User) int {
	t.Helper()
	status, err := user.Status("INBOX", &imap.StatusOptions{NumMessages: true})
	if err != nil {
		t.Fatal(err)
	}
	if status.NumMessages == nil {
		return 0
	}
	return int(*status.NumMessages)
}

func TestTransferWithDedupeSimulation(t *testing.T) {
	mem, host, port := startTestIMAP(t)
	sourceUser := imapmemserver.NewUser("source", "pass")
	targetUser := imapmemserver.NewUser("target", "pass")
	mem.AddUser(sourceUser)
	mem.AddUser(targetUser)
	if err := sourceUser.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	if err := targetUser.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	appendMessage(t, sourceUser, "one")
	appendMessage(t, sourceUser, "two")
	appendMessage(t, sourceUser, "three")

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	key := bytes.Repeat([]byte{9}, 32)

	enc := func(s string) []byte {
		b, err := secure.Encrypt(key, []byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	sourceID, err := st.CreateAccount(ctx, &store.Account{
		Name: "Source", Email: "source@example.com", Host: host, Port: port,
		Security: "none", UsernameEnc: enc("source"), PasswordEnc: enc("pass"),
		Enabled: true, SyncIntervalMinutes: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	targetID, err := st.CreateAccount(ctx, &store.Account{
		Name: "Target", Email: "target@example.com", Host: host, Port: port,
		Security: "none", UsernameEnc: enc("target"), PasswordEnc: enc("pass"),
		Enabled: true, SyncIntervalMinutes: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	sourceAccount, _ := st.AccountByID(ctx, sourceID)
	sourceFolder, err := st.EnsureFolder(ctx, sourceID, "INBOX", "/", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetFolderSelected(ctx, sourceFolder.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnsureFolder(ctx, targetID, "INBOX", "/", true); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := imapx.SyncAccount(ctx, st, key, sourceAccount, t.TempDir(), logger, nil); err != nil {
		t.Fatalf("source sync: %v", err)
	}

	req := Request{
		SourceFolderID:  sourceFolder.ID,
		TargetAccountID: targetID,
		TargetFolder:    "INBOX",
		DryRun:          true,
	}
	dry, err := Run(ctx, st, key, req, logger, nil)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if dry.Appended != 3 || dry.Skipped != 0 {
		t.Fatalf("dry result = %+v", dry)
	}
	if n := targetCount(t, targetUser); n != 0 {
		t.Fatalf("target count after dry run = %d", n)
	}

	req.DryRun = false
	first, err := Run(ctx, st, key, req, logger, nil)
	if err != nil {
		t.Fatalf("transfer: %v", err)
	}
	if first.Appended != 3 || first.Skipped != 0 {
		t.Fatalf("first result = %+v", first)
	}
	if n := targetCount(t, targetUser); n != 3 {
		t.Fatalf("target count after transfer = %d", n)
	}

	second, err := Run(ctx, st, key, req, logger, nil)
	if err != nil {
		t.Fatalf("second transfer: %v", err)
	}
	if second.Appended != 0 || second.Skipped != 3 {
		t.Fatalf("second result = %+v", second)
	}
	if n := targetCount(t, targetUser); n != 3 {
		t.Fatalf("target count after second transfer = %d", n)
	}
}
