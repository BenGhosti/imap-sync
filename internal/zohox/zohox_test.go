package zohox

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BenGhosti/imap-sync/internal/store"
)

func rawMessage(subject, messageID string) string {
	return "Return-Path: <sender@example.com>\r\n" +
		"From: Sender <sender@example.com>\r\n" +
		"To: someone@example.com\r\n" +
		"Subject: " + subject + "\r\n" +
		"Message-ID: <" + messageID + ">\r\n" +
		"Date: Mon, 01 Dec 2025 10:00:00 +0000\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"\r\n" +
		"Body of " + subject + "\r\n"
}

func fakeServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()

	mux.HandleFunc("/oauth/v2/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("token form: %v", err)
		}
		if r.PostFormValue("grant_type") != "refresh_token" || r.PostFormValue("refresh_token") != "rt" {
			t.Errorf("unexpected token request: %v", r.PostForm)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"access-1","expires_in":3600,"token_type":"Bearer"}`)
	})

	mux.HandleFunc("/api/accounts", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Zoho-oauthtoken access-1" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"data":[{"accountId":"A1","primaryEmailAddress":"a@example.com"}]}`)
	})

	mux.HandleFunc("/api/accounts/A1/folders", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[
			{"folderId":"F1","folderName":"Inbox","folderType":"Inbox","parentFolderId":"0"},
			{"folderId":"F2","folderName":"Archive","folderType":"Inbox","parentFolderId":"0"},
			{"folderId":"F3","folderName":"2024","folderType":"Inbox","parentFolderId":"F2"}
		]}`)
	})

	mux.HandleFunc("/api/accounts/A1/messages/view", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("folderId") != "F1" {
			fmt.Fprint(w, `{"data":[]}`)
			return
		}
		if r.URL.Query().Get("start") != "1" {
			fmt.Fprint(w, `{"data":[]}`)
			return
		}
		fmt.Fprint(w, `{"data":[
			{"messageId":"M1","folderId":"F1","subject":"First","fromAddress":"sender@example.com","toAddress":"someone@example.com","receivedTime":"1764583200000","status":"1","flagid":"important"},
			{"messageId":"M2","folderId":"F1","subject":"Second","fromAddress":"sender@example.com","toAddress":"someone@example.com","receivedTime":"","sentDateInGMT":"1764583200000","status":1,"flagid":""},
			{"messageId":"M3","folderId":"F1","subject":"","fromAddress":"","toAddress":"","receivedTime":0,"status":"0","flagid":""}
		]}`)
	})

	mux.HandleFunc("/api/accounts/A1/messages/M1/originalmessage", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"data":{"content":%q}}`, rawMessage("First", "m1@example"))
	})
	mux.HandleFunc("/api/accounts/A1/messages/M2/originalmessage", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"data":{"content":%q}}`, rawMessage("Second", "m2@example"))
	})
	mux.HandleFunc("/api/accounts/A1/messages/M3/originalmessage", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"data":{"content":%q}}`, rawMessage("Third from header", "m3@example"))
	})

	return httptest.NewServer(mux)
}

func newTestClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	client, err := newClient(
		Credentials{ClientID: "cid", ClientSecret: "secret", RefreshToken: "rt"},
		"eu", srv.URL+"/oauth/v2/token", srv.URL+"/api", Options{},
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return client
}

func TestDataCentreEndpoints(t *testing.T) {
	cases := map[string]string{
		"eu":  "https://mail.zoho.eu/api",
		"com": "https://mail.zoho.com/api",
		"ca":  "https://mail.zohocloud.ca/api",
		"ae":  "https://mail.zoho.ae/api",
		"cn":  "https://mail.zoho.com.cn/api",
	}
	for dc, want := range cases {
		got, err := APIBase(dc)
		if err != nil {
			t.Fatalf("APIBase(%q): %v", dc, err)
		}
		if got != want {
			t.Errorf("APIBase(%q) = %q, want %q", dc, got, want)
		}
	}
	tokenURL, err := TokenURL("ca")
	if err != nil {
		t.Fatalf("TokenURL(ca): %v", err)
	}
	if tokenURL != "https://accounts.zohocloud.ca/oauth/v2/token" {
		t.Errorf("TokenURL(ca) = %q", tokenURL)
	}
	for _, bad := range []string{"uae", "uk", "sg", "xx"} {
		if ValidDC(bad) {
			t.Errorf("ValidDC(%q) = true, want false", bad)
		}
	}
}

func TestFoldersBuildParentPaths(t *testing.T) {
	srv := fakeServer(t)
	defer srv.Close()
	client := newTestClient(t, srv)

	folders, err := client.Folders(context.Background(), "A1")
	if err != nil {
		t.Fatalf("folders: %v", err)
	}
	got := map[string]string{}
	for _, f := range folders {
		got[f.ID] = f.Name
	}
	if got["F2"] != "Archive" {
		t.Errorf("F2 name = %q", got["F2"])
	}
	if got["F3"] != "Archive/2024" {
		t.Errorf("nested folder name = %q, want Archive/2024", got["F3"])
	}
}

func TestSyncStoresMessagesAndDeduplicates(t *testing.T) {
	srv := fakeServer(t)
	defer srv.Close()

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	accountID, err := st.CreateAccount(ctx, &store.Account{
		Name:          "Zoho",
		Email:         "a@example.com",
		Provider:      store.ProviderZoho,
		ZohoDC:        "eu",
		ZohoAccountID: "A1",
		Enabled:       true,
	})
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	folder, err := st.EnsureFolder(ctx, accountID, "Inbox", "/", true)
	if err != nil {
		t.Fatalf("ensure folder: %v", err)
	}
	if err := st.SetFolderSelected(ctx, folder.ID, true); err != nil {
		t.Fatalf("select folder: %v", err)
	}
	if err := st.SetFolderRemoteID(ctx, folder.ID, "F1"); err != nil {
		t.Fatalf("set remote id: %v", err)
	}

	account, err := st.AccountByID(ctx, accountID)
	if err != nil || account == nil {
		t.Fatalf("load account: %v", err)
	}

	client := newTestClient(t, srv)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dataDir := t.TempDir()

	if err := syncWithClient(ctx, st, client, account, dataDir, logger, nil); err != nil {
		t.Fatalf("first sync: %v", err)
	}

	count, err := st.CountMessagesForFolder(ctx, folder.ID)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 3 {
		t.Fatalf("stored %d messages, want 3", count)
	}

	messages, err := st.ListMessagesForFolder(ctx, folder.ID, 0, 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(messages) != 3 {
		t.Fatalf("listed %d messages", len(messages))
	}
	if messages[0].UID != 1 || messages[2].UID != 3 {
		t.Errorf("unexpected uids: %d..%d", messages[0].UID, messages[2].UID)
	}
	if messages[0].MessageID != "m1@example" {
		t.Errorf("message id = %q", messages[0].MessageID)
	}
	if messages[0].Subject != "First" {
		t.Errorf("subject = %q", messages[0].Subject)
	}
	if !strings.Contains(messages[0].Flags, `\Seen`) || !strings.Contains(messages[0].Flags, `\Flagged`) {
		t.Errorf("flags = %q", messages[0].Flags)
	}
	// M3 has no API metadata: subject and message id come from the header.
	if messages[2].Subject != "Third from header" {
		t.Errorf("fallback subject = %q", messages[2].Subject)
	}
	if messages[2].MessageID != "m3@example" {
		t.Errorf("fallback message id = %q", messages[2].MessageID)
	}
	if messages[0].SentAt == 0 {
		t.Error("sent_at not set")
	}
	if messages[1].SentAt == 0 {
		t.Error("sentDateInGMT fallback not parsed")
	}

	// Second run must not duplicate anything.
	if err := syncWithClient(ctx, st, client, account, dataDir, logger, nil); err != nil {
		t.Fatalf("second sync: %v", err)
	}
	count, err = st.CountMessagesForFolder(ctx, folder.ID)
	if err != nil {
		t.Fatalf("count after second sync: %v", err)
	}
	if count != 3 {
		t.Fatalf("second sync stored %d messages, want 3", count)
	}
}

func TestSyncWithoutSelectedFoldersFails(t *testing.T) {
	srv := fakeServer(t)
	defer srv.Close()

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	accountID, err := st.CreateAccount(ctx, &store.Account{
		Name: "Empty", Email: "b@example.com", Provider: store.ProviderZoho, ZohoDC: "eu", Enabled: true,
	})
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	account, _ := st.AccountByID(ctx, accountID)

	err = syncWithClient(ctx, st, newTestClient(t, srv), account, t.TempDir(),
		slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	if err == nil || !strings.Contains(err.Error(), "no folders selected") {
		t.Fatalf("err = %v, want no folders selected", err)
	}
}
