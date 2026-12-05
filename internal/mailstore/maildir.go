// Package mailstore writes raw RFC 822 messages into a Maildir layout.
package mailstore

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/BenGhosti/imap-sync/internal/naming"
	"github.com/BenGhosti/imap-sync/internal/secure"
)

// AccountDir returns the archive directory for an account. The slug is
// normalised again so a corrupted database cannot escape the data directory.
func AccountDir(dataDir string, accountID int64, slug string) string {
	return filepath.Join(dataDir, "accounts", fmt.Sprintf("%d-%s", accountID, naming.Slugify(slug)))
}

// FolderDir returns the Maildir for one folder.
func FolderDir(accountDir, folderSlug string) string {
	return filepath.Join(accountDir, "mail", naming.Slugify(folderSlug))
}

// EnsureFolder creates cur/new/tmp for a Maildir folder.
func EnsureFolder(accountDir, folderSlug string) error {
	dir := FolderDir(accountDir, folderSlug)
	for _, sub := range []string{"cur", "new", "tmp"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return fmt.Errorf("create maildir %s: %w", dir, err)
		}
	}
	return nil
}

// WriteMessage atomically writes a raw message into cur/ with Maildir flags.
// It returns the absolute path of the stored file.
func WriteMessage(accountDir, folderSlug string, raw []byte, flags []string) (string, error) {
	if err := EnsureFolder(accountDir, folderSlug); err != nil {
		return "", err
	}
	dir := FolderDir(accountDir, folderSlug)
	name := uniqueName()
	tmpPath := filepath.Join(dir, "tmp", name)
	finalPath := filepath.Join(dir, "cur", name+maildirFlagSeparator()+maildirFlags(flags))

	// #nosec G304 -- tmpPath is under DATA_DIR and uses a generated name.
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", fmt.Errorf("create message: %w", err)
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("write message: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("sync message: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("close message: %w", err)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("deliver message: %w", err)
	}
	return finalPath, nil
}

func uniqueName() string {
	return fmt.Sprintf("%d.%d.%s", time.Now().UnixNano(), os.Getpid(), secure.RandomHex(8))
}

// maildirFlagSeparator uses the standard ":2," marker on Unix. Windows does
// not allow ':' in file names, so local development uses "!2," instead.
func maildirFlagSeparator() string {
	if runtime.GOOS == "windows" {
		return "!2,"
	}
	return ":2,"
}

// maildirFlags converts IMAP flags to the Maildir flag suffix.
func maildirFlags(flags []string) string {
	set := make(map[byte]bool, 5)
	for _, f := range flags {
		switch strings.ToLower(f) {
		case `\draft`:
			set['D'] = true
		case `\flagged`:
			set['F'] = true
		case `\answered`:
			set['R'] = true
		case `\seen`:
			set['S'] = true
		case `\deleted`:
			set['T'] = true
		}
	}
	var b strings.Builder
	for _, c := range []byte{'D', 'F', 'R', 'S', 'T'} {
		if set[c] {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// FlagsFromMaildir converts a Maildir flags suffix back to IMAP-style flags.
func FlagsFromMaildir(suffix string) []string {
	var out []string
	for _, c := range suffix {
		switch c {
		case 'D':
			out = append(out, `\Draft`)
		case 'F':
			out = append(out, `\Flagged`)
		case 'R':
			out = append(out, `\Answered`)
		case 'S':
			out = append(out, `\Seen`)
		case 'T':
			out = append(out, `\Deleted`)
		}
	}
	return out
}
