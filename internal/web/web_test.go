package web_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/BenGhosti/imap-sync/internal/config"
	"github.com/BenGhosti/imap-sync/internal/secure"
	"github.com/BenGhosti/imap-sync/internal/store"
	"github.com/BenGhosti/imap-sync/internal/web"
	"github.com/pquerna/otp/totp"
)

var (
	csrfRe   = regexp.MustCompile(`name="_csrf" value="([^"]+)"`)
	secretRe = regexp.MustCompile(`id="totp-secret">([A-Z2-7]+)<`)
)

const testPassword = "Test-Password-12345"

type testClient struct {
	t    *testing.T
	base string
	c    *http.Client
}

func newTestClient(t *testing.T, base string) *testClient {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &testClient{
		t:    t,
		base: base,
		c: &http.Client{
			Jar: jar,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
			Timeout: 10 * time.Second,
		},
	}
}

func (c *testClient) get(path string) (int, string, http.Header) {
	c.t.Helper()
	resp, err := c.c.Get(c.base + path)
	if err != nil {
		c.t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), resp.Header
}

func (c *testClient) post(path string, form url.Values) (int, string, http.Header) {
	c.t.Helper()
	req, err := http.NewRequest(http.MethodPost, c.base+path, strings.NewReader(form.Encode()))
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// Browsers send Origin on POST; exercise the same-origin check.
	req.Header.Set("Origin", c.base)
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), resp.Header
}

func match(t *testing.T, re *regexp.Regexp, body, what string) string {
	t.Helper()
	m := re.FindStringSubmatch(body)
	if len(m) < 2 {
		t.Fatalf("%s not found in page", what)
	}
	return m[1]
}

func TestSetupLoginLogoutFlow(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir(), SyncConcurrency: 1}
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

	// --- first run setup ----------------------------------------------------
	status, body, _ := c.get("/setup")
	if status != http.StatusOK || !strings.Contains(body, "Create your admin account") {
		t.Fatalf("GET /setup = %d, body missing heading", status)
	}
	csrf := match(t, csrfRe, body, "setup csrf")

	status, _, hdr := c.post("/setup", url.Values{
		"_csrf":    {csrf},
		"username": {"admin"},
		"password": {testPassword},
		"confirm":  {testPassword},
	})
	if status != http.StatusSeeOther || hdr.Get("Location") != "/setup/2fa" {
		t.Fatalf("POST /setup = %d, location %q", status, hdr.Get("Location"))
	}

	status, body, _ = c.get("/setup/2fa")
	if status != http.StatusOK {
		t.Fatalf("GET /setup/2fa = %d", status)
	}
	secret := match(t, secretRe, body, "TOTP secret")
	if !strings.Contains(body, "data:image/png;base64,") {
		t.Fatal("TOTP QR code data URI missing")
	}
	csrf = match(t, csrfRe, body, "2fa csrf")
	code, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	status, _, hdr = c.post("/setup/2fa", url.Values{"_csrf": {csrf}, "code": {code}})
	if status != http.StatusSeeOther || hdr.Get("Location") != "/setup/done" {
		t.Fatalf("POST /setup/2fa = %d, location %q", status, hdr.Get("Location"))
	}

	status, body, _ = c.get("/setup/done")
	if status != http.StatusOK {
		t.Fatalf("GET /setup/done = %d", status)
	}
	if strings.Count(body, `class="recovery-code"`) != 10 {
		t.Fatalf("expected 10 recovery codes, got %d", strings.Count(body, `class="recovery-code"`))
	}
	csrf = match(t, csrfRe, body, "done csrf")

	status, body, _ = c.get("/")
	if status != http.StatusOK || !strings.Contains(body, "Dashboard") {
		t.Fatalf("GET / = %d", status)
	}
	csrf = match(t, csrfRe, body, "dashboard csrf")

	// --- logout -------------------------------------------------------------
	status, _, hdr = c.post("/logout", url.Values{"_csrf": {csrf}})
	if status != http.StatusSeeOther || hdr.Get("Location") != "/login" {
		t.Fatalf("POST /logout = %d, location %q", status, hdr.Get("Location"))
	}
	status, _, hdr = c.get("/")
	if status != http.StatusSeeOther || hdr.Get("Location") != "/login" {
		t.Fatalf("GET / after logout = %d, location %q", status, hdr.Get("Location"))
	}

	// --- login with password + TOTP ----------------------------------------
	status, body, _ = c.get("/login")
	if status != http.StatusOK {
		t.Fatalf("GET /login = %d", status)
	}
	csrf = match(t, csrfRe, body, "login csrf")

	status, _, hdr = c.post("/login", url.Values{
		"_csrf":    {csrf},
		"username": {"admin"},
		"password": {testPassword},
	})
	if status != http.StatusSeeOther || hdr.Get("Location") != "/login/2fa" {
		t.Fatalf("POST /login = %d, location %q", status, hdr.Get("Location"))
	}

	status, body, _ = c.get("/login/2fa")
	if status != http.StatusOK {
		t.Fatalf("GET /login/2fa = %d", status)
	}
	csrf = match(t, csrfRe, body, "login 2fa csrf")
	code, err = totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	status, _, hdr = c.post("/login/2fa", url.Values{"_csrf": {csrf}, "code": {code}})
	if status != http.StatusSeeOther || hdr.Get("Location") != "/" {
		t.Fatalf("POST /login/2fa = %d, location %q", status, hdr.Get("Location"))
	}
	status, body, _ = c.get("/")
	if status != http.StatusOK || !strings.Contains(body, "Dashboard") {
		t.Fatalf("GET / after login = %d", status)
	}
}

func TestCSRFRequired(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir(), SyncConcurrency: 1}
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
	status, _, _ := c.post("/setup", url.Values{
		"username": {"admin"},
		"password": {testPassword},
		"confirm":  {testPassword},
	})
	if status != http.StatusForbidden {
		t.Fatalf("POST /setup without CSRF = %d, want 403", status)
	}
}

func TestForeignOriginRejected(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir(), SyncConcurrency: 1}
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
	_, body, _ := c.get("/setup")
	csrf := match(t, csrfRe, body, "setup csrf")

	form := url.Values{
		"_csrf":    {csrf},
		"username": {"admin"},
		"password": {testPassword},
		"confirm":  {testPassword},
	}
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/setup", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://evil.example")
	resp, err := c.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign Origin POST = %d, want 403", resp.StatusCode)
	}
}
