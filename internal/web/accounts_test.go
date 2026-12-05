package web_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BenGhosti/imap-sync/internal/config"
	"github.com/BenGhosti/imap-sync/internal/secure"
	"github.com/BenGhosti/imap-sync/internal/store"
	"github.com/BenGhosti/imap-sync/internal/web"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/pquerna/otp/totp"
)

type testLiteral struct {
	*bytes.Reader
	size int64
}

func (l *testLiteral) Size() int64 { return l.size }

func startWebTestIMAP(t *testing.T) (string, int, *imapmemserver.User) {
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
	return host, port, user
}

func appendWebMessage(t *testing.T, user *imapmemserver.User, mailbox, id, subject string) {
	t.Helper()
	raw := "From: Alice <alice@example.com>\r\n" +
		"To: Bob <bob@example.com>\r\n" +
		"Subject: " + subject + "\r\n" +
		"Date: Mon, 02 Jan 2006 15:04:05 -0700\r\n" +
		"Message-ID: <" + id + "@example.com>\r\n" +
		"\r\n" +
		subject + " body\r\n"
	body := []byte(raw)
	if _, err := user.Append(mailbox, &testLiteral{Reader: bytes.NewReader(body), size: int64(len(body))}, &imap.AppendOptions{}); err != nil {
		t.Fatal(err)
	}
}

func setupAdminForTest(t *testing.T, c *testClient) string {
	t.Helper()
	status, body, _ := c.get("/setup")
	if status != http.StatusOK {
		t.Fatalf("GET /setup = %d", status)
	}
	csrf := match(t, csrfRe, body, "setup csrf")
	status, _, hdr := c.post("/setup", url.Values{
		"_csrf":    {csrf},
		"username": {"admin"},
		"password": {testPassword},
		"confirm":  {testPassword},
	})
	if status != http.StatusSeeOther || hdr.Get("Location") != "/setup/2fa" {
		t.Fatalf("POST /setup = %d, %q", status, hdr.Get("Location"))
	}
	_, body, _ = c.get("/setup/2fa")
	secret := match(t, secretRe, body, "totp secret")
	csrf = match(t, csrfRe, body, "2fa csrf")
	code, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	status, _, hdr = c.post("/setup/2fa", url.Values{"_csrf": {csrf}, "code": {code}})
	if status != http.StatusSeeOther || hdr.Get("Location") != "/setup/done" {
		t.Fatalf("POST /setup/2fa = %d, %q", status, hdr.Get("Location"))
	}
	_, body, _ = c.get("/")
	return match(t, csrfRe, body, "dashboard csrf")
}

func TestAccountCreateConnectionTestAndSync(t *testing.T) {
	host, port, imapUser := startWebTestIMAP(t)
	if err := imapUser.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	if err := imapUser.Create("Archive", nil); err != nil {
		t.Fatal(err)
	}
	appendWebMessage(t, imapUser, "INBOX", "one", "First")
	appendWebMessage(t, imapUser, "INBOX", "two", "Second")
	appendWebMessage(t, imapUser, "Archive", "three", "Archived")

	cfg := config.Config{DataDir: t.TempDir(), SyncConcurrency: 2}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	key, err := secure.LoadOrCreateKey(cfg.SecretsKeyPath())
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ts := httptest.NewServer(web.New(cfg, st, key, logger, "test").Handler())
	t.Cleanup(ts.Close)

	c := newTestClient(t, ts.URL)
	csrf := setupAdminForTest(t, c)

	// The HTMX connection test returns the folder picker without saving anything.
	status, body, _ := c.post("/accounts/test", url.Values{
		"_csrf": {csrf}, "host": {host}, "port": {strconv.Itoa(port)},
		"security": {"none"}, "username": {"user"}, "password": {"pass"},
	})
	if status != http.StatusOK {
		t.Fatalf("POST /accounts/test = %d", status)
	}
	if !strings.Contains(body, `name="folders"`) || !strings.Contains(body, "INBOX") {
		t.Fatalf("folder picker missing folders: %s", body)
	}

	// Create the account and select INBOX only.
	status, body, hdr := c.post("/accounts", url.Values{
		"_csrf":                 {csrf},
		"name":                  {"Test account"},
		"email":                 {"user@example.com"},
		"host":                  {host},
		"port":                  {strconv.Itoa(port)},
		"security":              {"none"},
		"username":              {"user"},
		"password":              {"pass"},
		"sync_interval_minutes": {"60"},
		"enabled":               {"1"},
		"folders":               {"INBOX"},
		"folder_selection":      {"1"},
	})
	if status != http.StatusSeeOther {
		t.Fatalf("POST /accounts = %d: %s", status, body)
	}
	location := hdr.Get("Location")
	if !strings.HasPrefix(location, "/accounts/") {
		t.Fatalf("unexpected location %q", location)
	}

	accounts, err := st.ListAccounts(context.Background())
	if err != nil || len(accounts) != 1 {
		t.Fatalf("accounts: %+v, %v", accounts, err)
	}
	account := accounts[0]
	if account.Name != "Test account" || account.Slug != "user-example-com" {
		t.Fatalf("unexpected account: %+v", account)
	}

	// The detail page renders the account and the first manual sync button.
	status, body, _ = c.get(location)
	if status != http.StatusOK {
		t.Fatalf("GET %s = %d", location, status)
	}
	if !strings.Contains(body, "INBOX") || !strings.Contains(body, "Sync now") {
		t.Fatalf("detail page missing content")
	}
	csrf = match(t, csrfRe, body, "detail csrf")

	// Trigger the sync.
	status, _, hdr = c.post(location+"/sync", url.Values{"_csrf": {csrf}})
	if status != http.StatusSeeOther {
		t.Fatalf("POST sync = %d", status)
	}

	// Wait for the background sync to finish.
	deadline := time.Now().Add(10 * time.Second)
	var lastStatus string
	for time.Now().Before(deadline) {
		a, err := st.AccountByID(context.Background(), account.ID)
		if err != nil {
			t.Fatal(err)
		}
		lastStatus = a.LastSyncStatus
		if lastStatus == "ok" || lastStatus == "error" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if lastStatus != "ok" {
		runs, _ := st.ListSyncRuns(context.Background(), account.ID, 5)
		t.Fatalf("sync status = %q, runs: %+v", lastStatus, runs)
	}

	folders, err := st.ListFolders(context.Background(), account.ID)
	if err != nil {
		t.Fatal(err)
	}
	var inboxID int64
	for _, f := range folders {
		if f.Name == "INBOX" {
			inboxID = f.ID
		}
	}
	if inboxID == 0 {
		t.Fatal("INBOX not stored")
	}
	if n, err := st.CountMessagesForFolder(context.Background(), inboxID); err != nil || n != 2 {
		t.Fatalf("INBOX messages = %d, %v", n, err)
	}

	// The status fragment reports the run and the UI can poll it.
	status, body, _ = c.get(location + "/status")
	if status != http.StatusOK || !strings.Contains(body, ">2<") {
		t.Fatalf("status fragment = %d: %s", status, body)
	}

	// Raw messages exist on disk.
	rows, err := st.DB().QueryContext(context.Background(), `SELECT path FROM messages`)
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
	if len(paths) != 2 {
		t.Fatalf("stored paths = %d, want 2", len(paths))
	}
	for _, p := range paths {
		if !strings.HasPrefix(p, filepath.Join(cfg.DataDir, "accounts")) {
			t.Fatalf("path outside data dir: %s", p)
		}
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("stored file missing: %v", err)
		}
	}

	// Transfer and export pages render with the account in place.
	status, body, _ = c.get("/transfer")
	if status != http.StatusOK || !strings.Contains(body, "Transfer to another mailbox") {
		t.Fatalf("GET /transfer = %d", status)
	}
	status, body, _ = c.get("/tools")
	if status != http.StatusOK || !strings.Contains(body, "Export the local archive") {
		t.Fatalf("GET /tools = %d", status)
	}

	// The job page and its polling fragment parse correctly.
	payload := `{"request":{"source_folder_id":1,"target_account_id":1,"target_folder":"INBOX","dry_run":true},"source_label":"Demo / INBOX","target_label":"Demo / INBOX"}`
	jobID, err := st.CreateJob(context.Background(), "transfer", payload)
	if err != nil {
		t.Fatal(err)
	}
	status, body, _ = c.get(fmt.Sprintf("/transfer/%d", jobID))
	if status != http.StatusOK || !strings.Contains(body, "Transfer #") {
		t.Fatalf("GET /transfer/%d = %d: %s", jobID, status, body)
	}
	status, body, _ = c.get(fmt.Sprintf("/transfer/%d/status", jobID))
	if status != http.StatusOK || !strings.Contains(body, "queued") {
		t.Fatalf("GET /transfer/%d/status = %d: %s", jobID, status, body)
	}
}
