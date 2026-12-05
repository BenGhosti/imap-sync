// Package imapx contains the IMAP client and the pull-only sync engine.
package imapx

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// Settings are the connection parameters for one IMAP account.
type Settings struct {
	Host     string
	Port     int
	Security string // tls | starttls | none
	Username string
	Password string
}

// FolderInfo describes a mailbox returned by the server.
type FolderInfo struct {
	Name       string
	Delimiter  string
	Selectable bool
}

// DefaultPort returns the conventional port for a security mode.
func DefaultPort(security string) int {
	switch security {
	case "tls":
		return 993
	case "starttls", "none":
		return 143
	default:
		return 993
	}
}

// Dial connects and logs in. The caller owns the client and must close it.
func Dial(ctx context.Context, s Settings) (*imapclient.Client, error) {
	host := strings.TrimSpace(s.Host)
	if host == "" {
		return nil, fmt.Errorf("IMAP host is empty")
	}
	port := s.Port
	if port <= 0 {
		port = DefaultPort(s.Security)
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))

	opts := &imapclient.Options{
		Dialer: &net.Dialer{Timeout: 15 * time.Second},
		TLSConfig: &tls.Config{
			ServerName: host,
			MinVersion: tls.VersionTLS12,
		},
	}

	var (
		c   *imapclient.Client
		err error
	)
	switch s.Security {
	case "starttls":
		c, err = imapclient.DialStartTLS(addr, opts)
	case "none":
		c, err = imapclient.DialInsecure(addr, opts)
	default:
		c, err = imapclient.DialTLS(addr, opts)
	}
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", addr, err)
	}

	if err := c.Login(s.Username, s.Password).Wait(); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("login as %q: %w", s.Username, err)
	}
	return c, nil
}

// watch closes the client when the context is cancelled. Call the returned
// function when the client is closed normally.
func watch(ctx context.Context, c *imapclient.Client) func() {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = c.Close()
		case <-done:
		}
	}()
	return func() { close(done) }
}

// ListFolders returns the mailboxes visible to the logged-in user.
func ListFolders(ctx context.Context, c *imapclient.Client) ([]FolderInfo, error) {
	data, err := c.List("", "*", nil).Collect()
	if err != nil {
		return nil, fmt.Errorf("list folders: %w", err)
	}
	out := make([]FolderInfo, 0, len(data))
	for _, d := range data {
		selectable := true
		for _, attr := range d.Attrs {
			if attr == imap.MailboxAttrNoSelect || attr == imap.MailboxAttrNonExistent {
				selectable = false
				break
			}
		}
		out = append(out, FolderInfo{
			Name:       d.Mailbox,
			Delimiter:  string(d.Delim),
			Selectable: selectable,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// TestConnection logs in, lists folders and logs out.
func TestConnection(ctx context.Context, s Settings) ([]FolderInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	c, err := Dial(ctx, s)
	if err != nil {
		return nil, err
	}
	stop := watch(ctx, c)
	defer func() {
		stop()
		_ = c.Logout().Wait()
		_ = c.Close()
	}()
	return ListFolders(ctx, c)
}
