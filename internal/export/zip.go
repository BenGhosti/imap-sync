package export

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/BenGhosti/imap-sync/internal/naming"
	"github.com/BenGhosti/imap-sync/internal/store"
)

// WriteAccountZIP streams an account export as ZIP. Format "mbox" creates one
// ".mbox" per folder; format "eml" creates one ".eml" per message in folder
// subdirectories.
func WriteAccountZIP(ctx context.Context, w io.Writer, st *store.Store, account *store.Account, folders []*store.Folder, format string) error {
	zw := zip.NewWriter(w)

	manifest, err := zw.Create("README.txt")
	if err == nil {
		_, _ = fmt.Fprintf(manifest,
			"imap-sync export\naccount: %s\nemail: %s\nexported: %s\nformat: %s\nfolders: %d\n",
			account.Name, account.Email, time.Now().Format(time.RFC3339), format, len(folders))
	}

	for _, folder := range folders {
		switch format {
		case "eml":
			if err := writeFolderEML(ctx, zw, st, folder); err != nil {
				return err
			}
		default:
			messages, err := st.ListMessagesForFolder(ctx, folder.ID, 0, 0)
			if err != nil {
				return err
			}
			entry, err := zw.Create(naming.Slugify(folder.Slug) + ".mbox")
			if err != nil {
				return err
			}
			if _, _, err := WriteMBOX(entry, messages); err != nil {
				return err
			}
		}
	}
	return zw.Close()
}

func writeFolderEML(ctx context.Context, zw *zip.Writer, st *store.Store, folder *store.Folder) error {
	messages, err := st.ListMessagesForFolder(ctx, folder.ID, 0, 0)
	if err != nil {
		return err
	}
	dir := naming.Slugify(folder.Slug)
	for _, m := range messages {
		raw, err := os.ReadFile(m.Path)
		if err != nil {
			continue
		}
		name := fmt.Sprintf("%s/%d.eml", dir, m.UID)
		entry, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err := entry.Write(raw); err != nil {
			return err
		}
	}
	return nil
}

// SanitizeFilename makes a slug safe for Content-Disposition.
func SanitizeFilename(s string) string {
	s = naming.Slugify(s)
	s = strings.Trim(s, "-")
	if s == "" {
		return "export"
	}
	return s
}
