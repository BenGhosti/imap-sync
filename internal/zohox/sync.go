package zohox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"mime"
	"net/mail"
	"strings"
	"time"

	"github.com/BenGhosti/imap-sync/internal/mailstore"
	"github.com/BenGhosti/imap-sync/internal/store"
)

// ProgressFunc receives live counters during a sync.
type ProgressFunc func(newMessages, totalMessages int64)

const (
	// pageSize is the folder listing page size of the Zoho API.
	pageSize = 200
	// maxPagesPerFolder bounds a single run (2000 * 200 = 400k messages).
	maxPagesPerFolder = 2000
	// minCallInterval paces the API so a first full sync stays well below
	// the Zoho rate limit.
	minCallInterval = 120 * time.Millisecond
)

// TestConnection verifies the credentials, resolves the account id and lists
// the folders. It is used by the account form.
func TestConnection(ctx context.Context, dc string, creds Credentials) (string, []Folder, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	client, err := New(creds, dc, Options{})
	if err != nil {
		return "", nil, err
	}
	accountID, err := client.ResolveAccountID(ctx, "")
	if err != nil {
		return "", nil, err
	}
	folders, err := client.Folders(ctx, accountID)
	if err != nil {
		return "", nil, err
	}
	return accountID, folders, nil
}

// SyncAccount performs a pull-only sync of one Zoho account. It never changes
// the source mailbox: the API is only read.
func SyncAccount(ctx context.Context, st *store.Store, key []byte, account *store.Account, dataDir string, logger *slog.Logger, progress ProgressFunc) error {
	creds, err := OpenCredentials(key, account.SecretEnc)
	if err != nil {
		return err
	}
	client, err := New(creds, account.ZohoDC, Options{MinInterval: minCallInterval})
	if err != nil {
		return err
	}
	return syncWithClient(ctx, st, client, account, dataDir, logger, progress)
}

func syncWithClient(ctx context.Context, st *store.Store, client *Client, account *store.Account, dataDir string, logger *slog.Logger, progress ProgressFunc) (err error) {
	runID, err := st.CreateSyncRun(ctx, account.ID)
	if err != nil {
		return fmt.Errorf("create sync run: %w", err)
	}
	if err := st.SetAccountSyncStatus(ctx, account.ID, "running", ""); err != nil {
		logger.Warn("set account status", "account", account.ID, "err", err)
	}
	defer func() {
		finalCtx := context.WithoutCancel(ctx)
		status, msg := "ok", ""
		if err != nil {
			status, msg = "error", err.Error()
		}
		_ = st.FinishSyncRun(finalCtx, runID, status, msg)
		_ = st.SetAccountSyncState(finalCtx, account.ID, status, msg, time.Now().Unix())
	}()

	logger.Info("zoho sync", "account", account.ID, "dc", client.DC())

	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()

	accountID, err := client.ResolveAccountID(ctx, account.ZohoAccountID)
	if err != nil {
		return fmt.Errorf("resolve Zoho account: %w", err)
	}
	if accountID != account.ZohoAccountID {
		if err := st.SetZohoAccountID(ctx, account.ID, accountID); err != nil {
			logger.Warn("store zoho account id", "account", account.ID, "err", err)
		}
	}

	folders, err := st.ListSelectedFolders(ctx, account.ID)
	if err != nil {
		return fmt.Errorf("load folders: %w", err)
	}
	if len(folders) == 0 {
		return fmt.Errorf("no folders selected for this account")
	}

	remoteFolders, err := client.Folders(ctx, accountID)
	if err != nil {
		return fmt.Errorf("list Zoho folders: %w", err)
	}
	byID := make(map[string]Folder, len(remoteFolders))
	byName := make(map[string]Folder, len(remoteFolders))
	for _, f := range remoteFolders {
		byID[f.ID] = f
		byName[strings.ToLower(f.Name)] = f
	}

	accountDir := mailstore.AccountDir(dataDir, account.ID, account.Slug)
	var (
		newMessages int64
		total       int64
		folderErrs  []string
	)
	report := func() {
		_ = st.UpdateSyncRunProgress(ctx, runID, newMessages, total)
		if progress != nil {
			progress(newMessages, total)
		}
	}
	if progress != nil {
		progress(0, 0)
	}

	for _, folder := range folders {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		remote, ok := byID[folder.RemoteID]
		if folder.RemoteID == "" {
			remote, ok = byName[strings.ToLower(folder.Name)]
			if ok {
				if err := st.SetFolderRemoteID(ctx, folder.ID, remote.ID); err != nil {
					logger.Warn("store folder id", "folder", folder.ID, "err", err)
				}
			}
		}
		if !ok || remote.ID == "" {
			folderErrs = append(folderErrs, fmt.Sprintf("%s: no longer present in Zoho", folder.Name))
			logger.Warn("folder vanished", "account", account.ID, "folder", folder.Name)
			continue
		}

		logger.Info("sync folder", "account", account.ID, "folder", folder.Name, "remote_id", remote.ID)
		if err := syncFolder(ctx, st, client, account, accountID, folder, remote.ID, accountDir, &newMessages, &total, report, logger); err != nil {
			folderErrs = append(folderErrs, fmt.Sprintf("%s: %v", folder.Name, err))
			logger.Warn("folder sync failed", "account", account.ID, "folder", folder.Name, "err", err)
		}
	}

	if len(folderErrs) > 0 {
		return fmt.Errorf("%s", strings.Join(folderErrs, "; "))
	}
	logger.Info("sync finished", "account", account.ID, "new_messages", newMessages, "total", total)
	return nil
}

func syncFolder(ctx context.Context, st *store.Store, client *Client, account *store.Account, accountID string,
	folder *store.Folder, remoteFolderID, accountDir string, newMessages, total *int64, report func(), logger *slog.Logger) error {
	maxUID := folder.LastUID
	defer func() {
		_ = st.SetFolderSyncState(context.WithoutCancel(ctx), folder.ID, 0, 0, maxUID, time.Now().Unix())
	}()

	for page := 0; page < maxPagesPerFolder; page++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		start := page*pageSize + 1
		messages, err := client.Messages(ctx, accountID, remoteFolderID, start, pageSize)
		if err != nil {
			return fmt.Errorf("list messages: %w", err)
		}
		if len(messages) == 0 {
			return nil
		}

		ids := make([]string, 0, len(messages))
		for _, m := range messages {
			ids = append(ids, m.ID)
		}
		existing, err := st.ExistingRemoteIDs(ctx, folder.ID, ids)
		if err != nil {
			return fmt.Errorf("check indexed messages: %w", err)
		}

		for _, m := range messages {
			if existing[m.ID] {
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			raw, err := client.OriginalMessage(ctx, accountID, m.ID)
			if err != nil {
				return fmt.Errorf("fetch message %s: %w", m.ID, err)
			}
			uid, err := st.NextFolderUID(ctx, folder.ID)
			if err != nil {
				return fmt.Errorf("allocate uid: %w", err)
			}
			if uid > maxUID {
				maxUID = uid
			}
			flags := messageFlags(m)
			path, err := mailstore.WriteMessage(accountDir, folder.Slug, raw, flags)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(raw)
			subject, from, to, messageID, sentAt := describe(raw, m)
			size := m.Size
			if size <= 0 {
				size = int64(len(raw))
			}
			inserted, err := st.InsertMessage(ctx, &store.Message{
				AccountID: account.ID,
				FolderID:  folder.ID,
				UID:       uid,
				RemoteID:  m.ID,
				MessageID: messageID,
				Subject:   subject,
				FromAddr:  from,
				ToAddr:    to,
				SentAt:    sentAt,
				Size:      size,
				Flags:     strings.Join(flags, " "),
				Path:      path,
				SHA256:    hex.EncodeToString(sum[:]),
				CreatedAt: time.Now().Unix(),
			})
			if err != nil {
				return fmt.Errorf("index message %s: %w", m.ID, err)
			}
			if inserted {
				*newMessages = *newMessages + 1
			}
			*total = *total + 1
			if report != nil {
				report()
			}
		}

		if len(messages) < pageSize {
			return nil
		}
		logger.Debug("sync progress", "folder", folder.Name, "page", page+1, "new", *newMessages)
	}
	return fmt.Errorf("folder has more than %d messages; split it or raise maxPagesPerFolder", maxPagesPerFolder*pageSize)
}

func messageFlags(m Message) []string {
	flags := make([]string, 0, 2)
	if m.Seen {
		flags = append(flags, `\Seen`)
	}
	if m.Flagged {
		flags = append(flags, `\Flagged`)
	}
	return flags
}

// describe prefers the API metadata and falls back to the raw header for the
// message id and date.
func describe(raw []byte, m Message) (subject, from, to, messageID string, sentAt int64) {
	subject, from, to = m.Subject, m.From, m.To
	sentAt = m.ReceivedTime

	header, err := mail.ReadMessage(bytes.NewReader(raw))
	if err == nil {
		if messageID == "" {
			messageID = strings.Trim(header.Header.Get("Message-Id"), "<> ")
		}
		if subject == "" {
			subject = decodeHeader(header.Header.Get("Subject"))
		}
		if from == "" {
			from = decodeHeader(header.Header.Get("From"))
		}
		if to == "" {
			to = decodeHeader(header.Header.Get("To"))
		}
		if sentAt == 0 {
			if date, err := header.Header.Date(); err == nil {
				sentAt = date.Unix()
			}
		}
	}
	if sentAt == 0 {
		sentAt = time.Now().Unix()
	}
	return subject, from, to, messageID, sentAt
}

func decodeHeader(value string) string {
	if value == "" {
		return ""
	}
	decoded, err := new(mime.WordDecoder).DecodeHeader(value)
	if err != nil {
		return value
	}
	return decoded
}
