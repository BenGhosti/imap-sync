// Package zohox reads a Zoho Mail mailbox through the REST API. It is a
// pull-only source for accounts where Zoho does not offer IMAP (Free plan).
package zohox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BenGhosti/imap-sync/internal/secure"
)

// dataCenters lists the Zoho regions that expose the Mail API, following
// Zoho's data centre table. The Canada region lives under zohocloud.ca.
var dataCenters = []string{"eu", "com", "in", "com.au", "jp", "ca", "sa", "ae", "cn"}

// dcHosts maps a region to its OAuth and Mail API hosts.
var dcHosts = map[string]struct{ accounts, mail string }{
	"eu":     {"accounts.zoho.eu", "mail.zoho.eu"},
	"com":    {"accounts.zoho.com", "mail.zoho.com"},
	"in":     {"accounts.zoho.in", "mail.zoho.in"},
	"com.au": {"accounts.zoho.com.au", "mail.zoho.com.au"},
	"jp":     {"accounts.zoho.jp", "mail.zoho.jp"},
	"ca":     {"accounts.zohocloud.ca", "mail.zohocloud.ca"},
	"sa":     {"accounts.zoho.sa", "mail.zoho.sa"},
	"ae":     {"accounts.zoho.ae", "mail.zoho.ae"},
	"cn":     {"accounts.zoho.com.cn", "mail.zoho.com.cn"},
}

const (
	maxResponseBytes = 64 << 20
	maxAttempts      = 5
)

// ValidDC reports whether dc is a known Zoho data centre.
func ValidDC(dc string) bool {
	_, ok := dcHosts[strings.ToLower(strings.TrimSpace(dc))]
	return ok
}

// DataCenters returns the supported regions for the UI.
func DataCenters() []string { return append([]string(nil), dataCenters...) }

// Credentials are the three values an operator obtains once in the Zoho API
// console (Self Client) plus the refresh token derived from it.
type Credentials struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
}

// SealCredentials encrypts the credentials with the application key.
func SealCredentials(key []byte, c Credentials) ([]byte, error) {
	// #nosec G117 -- the JSON is immediately sealed with AES-GCM; it is never
	// written to disk or logged in plaintext.
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	return secure.Encrypt(key, raw)
}

// OpenCredentials decrypts a sealed credential blob.
func OpenCredentials(key, blob []byte) (Credentials, error) {
	if len(blob) == 0 {
		return Credentials{}, errors.New("no Zoho credentials stored for this account")
	}
	raw, err := secure.Decrypt(key, blob)
	if err != nil {
		return Credentials{}, fmt.Errorf("decrypt Zoho credentials: %w", err)
	}
	var c Credentials
	if err := json.Unmarshal(raw, &c); err != nil {
		return Credentials{}, fmt.Errorf("parse Zoho credentials: %w", err)
	}
	return c, nil
}

// TokenURL returns the OAuth endpoint for a region.
func TokenURL(dc string) (string, error) {
	dc = strings.ToLower(strings.TrimSpace(dc))
	host, ok := dcHosts[dc]
	if !ok {
		return "", fmt.Errorf("unknown Zoho data centre %q", dc)
	}
	return "https://" + host.accounts + "/oauth/v2/token", nil
}

// APIBase returns the Mail API root for a region.
func APIBase(dc string) (string, error) {
	dc = strings.ToLower(strings.TrimSpace(dc))
	host, ok := dcHosts[dc]
	if !ok {
		return "", fmt.Errorf("unknown Zoho data centre %q", dc)
	}
	return "https://" + host.mail + "/api", nil
}

// Options tunes the HTTP client.
type Options struct {
	HTTP *http.Client
	// MinInterval is the minimum pause between two API calls. It keeps a
	// first full sync of a large mailbox well below the Zoho rate limit.
	MinInterval time.Duration
}

// Client is a region-bound Zoho Mail API client with a cached access token.
type Client struct {
	creds       Credentials
	dc          string
	tokenURL    string
	apiBase     string
	http        *http.Client
	minInterval time.Duration

	mu       sync.Mutex
	token    string
	expiry   time.Time
	lastCall time.Time
}

// New validates the credentials and creates a client.
func New(creds Credentials, dc string, opts Options) (*Client, error) {
	dc = strings.ToLower(strings.TrimSpace(dc))
	tokenURL, err := TokenURL(dc)
	if err != nil {
		return nil, err
	}
	apiBase, err := APIBase(dc)
	if err != nil {
		return nil, err
	}
	return newClient(creds, dc, tokenURL, apiBase, opts)
}

// newClient builds a client for explicit endpoints. Tests use it to point the
// client at a local HTTP server.
func newClient(creds Credentials, dc, tokenURL, apiBase string, opts Options) (*Client, error) {
	creds.ClientID = strings.TrimSpace(creds.ClientID)
	creds.ClientSecret = strings.TrimSpace(creds.ClientSecret)
	creds.RefreshToken = strings.TrimSpace(creds.RefreshToken)
	if creds.ClientID == "" || creds.ClientSecret == "" {
		return nil, errors.New("Zoho client id and client secret are required")
	}
	if creds.RefreshToken == "" {
		return nil, errors.New("Zoho refresh token is required")
	}

	httpClient := opts.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 90 * time.Second}
	}
	return &Client{
		creds:       creds,
		dc:          dc,
		tokenURL:    tokenURL,
		apiBase:     apiBase,
		http:        httpClient,
		minInterval: opts.MinInterval,
	}, nil
}

// DC returns the region this client talks to.
func (c *Client) DC() string { return c.dc }

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
	Error        string `json:"error"`
}

// AccessToken returns a cached access token, refreshing it when needed.
func (c *Client) AccessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	if c.token != "" && time.Now().Before(c.expiry) {
		token := c.token
		c.mu.Unlock()
		return token, nil
	}
	c.mu.Unlock()

	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", c.creds.ClientID)
	form.Set("client_secret", c.creds.ClientSecret)
	form.Set("refresh_token", c.creds.RefreshToken)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("zoho token request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read zoho token response: %w", err)
	}

	var tr tokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return "", fmt.Errorf("parse zoho token response (HTTP %d): %s", resp.StatusCode, snippet(body))
	}
	if tr.Error != "" {
		return "", fmt.Errorf("zoho token: %s", tr.Error)
	}
	if tr.AccessToken == "" {
		return "", fmt.Errorf("zoho token: no access_token (HTTP %d): %s", resp.StatusCode, snippet(body))
	}

	ttl := time.Duration(tr.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = time.Hour
	}
	if ttl > 2*time.Minute {
		ttl -= 2 * time.Minute
	}

	c.mu.Lock()
	c.token = tr.AccessToken
	c.expiry = time.Now().Add(ttl)
	c.mu.Unlock()
	return tr.AccessToken, nil
}

func (c *Client) invalidateToken() {
	c.mu.Lock()
	c.token = ""
	c.expiry = time.Time{}
	c.mu.Unlock()
}

func (c *Client) pace(ctx context.Context) error {
	if c.minInterval <= 0 {
		return nil
	}
	c.mu.Lock()
	last := c.lastCall
	c.lastCall = time.Now()
	c.mu.Unlock()

	if last.IsZero() {
		return nil
	}
	wait := c.minInterval - time.Since(last)
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// GetJSON performs an authenticated GET and decodes the JSON body.
func (c *Client) GetJSON(ctx context.Context, path string, out any) error {
	body, err := c.GetBytes(ctx, path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("parse zoho response for %s: %w", path, err)
	}
	return nil
}

// GetBytes performs an authenticated GET and returns the raw body.
func (c *Client) GetBytes(ctx context.Context, path string) ([]byte, error) {
	target := c.apiBase + path
	refreshed := false
	for attempt := 0; ; attempt++ {
		if err := c.pace(ctx); err != nil {
			return nil, err
		}
		token, err := c.AccessToken(ctx)
		if err != nil {
			return nil, err
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Zoho-oauthtoken "+token)
		req.Header.Set("Accept", "application/json")

		resp, err := c.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("zoho GET %s: %w", path, err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read zoho response %s: %w", path, readErr)
		}

		switch {
		case resp.StatusCode >= 200 && resp.StatusCode < 300:
			return body, nil
		case resp.StatusCode == http.StatusUnauthorized && !refreshed:
			refreshed = true
			c.invalidateToken()
			continue
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
			if attempt+1 >= maxAttempts {
				return nil, fmt.Errorf("zoho GET %s: HTTP %d after %d attempts", path, resp.StatusCode, maxAttempts)
			}
			wait := retryDelay(resp, attempt)
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
			continue
		default:
			return nil, fmt.Errorf("zoho GET %s: HTTP %d: %s", path, resp.StatusCode, snippet(body))
		}
	}
}

func retryDelay(resp *http.Response, attempt int) time.Duration {
	if v := resp.Header.Get("Retry-After"); v != "" {
		if secs, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && secs > 0 && secs <= 300 {
			return time.Duration(secs) * time.Second
		}
	}
	delay := time.Duration(1<<uint(attempt)) * time.Second
	if delay > 30*time.Second {
		delay = 30 * time.Second
	}
	return delay
}

func snippet(body []byte) string {
	s := strings.TrimSpace(string(body))
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}
