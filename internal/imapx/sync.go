package imapx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/BenGhosti/imap-sync/internal/mailstore"
	"github.com/BenGhosti/imap-sync/internal/secure"
	"github.com/BenGhosti/imap-sync/internal/store"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// ProgressFunc receives live counters during a sync.
type ProgressFunc func(newMessages, totalMessages int64)

const fetchBatchSize = 20

// SyncAccount performs a pull-only sync for one account. It never changes the
// source mailbox: the folder is selected read-only and bodies are fetched with
// BODY.PEEK.
func SyncAccount(ctx context.Context, st *store.Store, key []byte, account *store.Account, dataDir string, logger *slog.Logger, progress ProgressFunc) (err error) {
	runID, err := st.CreateSyncRun(ctx, account.ID)
	if err != nil {
		return fmt.Errorf("create sync run: %w", err)
	}
	if err := st.SetAccountSyncStatus(ctx, account.ID, "running", ""); err != nil {
		logger.Warn("set account status", "account", account.ID, "err", err)
	}
	defer func() {
		// The timeout context above may already be cancelled; persist the final
		// state with a context that still has values but no deadline.
		finalCtx := context.WithoutCancel(ctx)
		status, msg := "ok", ""
		if err != nil {
			status, msg = "error", err.Error()
		}
		_ = st.FinishSyncRun(finalCtx, runID, status, msg)
		_ = st.SetAccountSyncState(finalCtx, account.ID, status, msg, time.Now().Unix())
	}()

	username, err := secure.Decrypt(key, account.UsernameEnc)
	if err != nil {
		return fmt.Errorf("decrypt username: %w", err)
	}
	password, err := secure.Decrypt(key, account.PasswordEnc)
	if err != nil {
		return fmt.Errorf("decrypt password: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()

	client, err := Dial(ctx, Settings{
		Host:     account.Host,
		Port:     account.Port,
		Security: account.Security,
		Username: string(username),
		Password: string(password),
	})
	if err != nil {
		return err
	}
	defer client.Close()
	stopWatch := watch(ctx, client)
	defer stopWatch()

	folders, err := st.ListSelectedFolders(ctx, account.ID)
	if err != nil {
		return fmt.Errorf("load folders: %w", err)
	}
	if len(folders) == 0 {
		return fmt.Errorf("no folders selected for this account")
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
		selectData, err := client.Select(folder.Name, &imap.SelectOptions{ReadOnly: true}).Wait()
		if err != nil {
			folderErrs = append(folderErrs, fmt.Sprintf("%s: select: %v", folder.Name, err))
			logger.Warn("select folder failed", "account", account.ID, "folder", folder.Name, "err", err)
			continue
		}
		total += int64(selectData.NumMessages)
		folder.UIDNext = uint32(selectData.UIDNext)
		report()
		logger.Info("sync folder",
			"account", account.ID, "folder", folder.Name,
			"messages", selectData.NumMessages, "uid_validity", selectData.UIDValidity)

		if folder.UIDValidity != 0 && folder.UIDValidity != selectData.UIDValidity {
			logger.Warn("UIDVALIDITY changed, re-indexing folder",
				"account", account.ID, "folder", folder.Name,
				"old", folder.UIDValidity, "new", selectData.UIDValidity)
			if err := st.DeleteFolderMessages(ctx, folder.ID); err != nil {
				folderErrs = append(folderErrs, fmt.Sprintf("%s: reset index: %v", folder.Name, err))
				continue
			}
			folder.LastUID = 0
		}
		folder.UIDValidity = selectData.UIDValidity

		if err := sSyncFolder(ctx, st, client, account, folder, accountDir, &newMessages, report, logger); err != nil {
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

func sSyncFolder(ctx context.Context, st *store.Store, client *imapclient.Client, account *store.Account, folder *store.Folder, accountDir string, newMessages *int64, report func(), logger *slog.Logger) error {
	defer func() {
		_ = st.SetFolderSyncState(ctx, folder.ID, folder.UIDValidity, folder.UIDNext, folder.LastUID, time.Now().Unix())
	}()
	if folder.LastUID >= math.MaxUint32 {
		return nil
	}

	var searchSet imap.UIDSet
	searchSet.AddRange(imap.UID(folder.LastUID+1), imap.UID(math.MaxUint32))
	res, err := client.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{searchSet}}, nil).Wait()
	if err != nil {
		return fmt.Errorf("search UIDs: %w", err)
	}
	uids := res.AllUIDs()
	sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })
	if len(uids) == 0 {
		return st.SetFolderSyncState(ctx, folder.ID, folder.UIDValidity, folder.UIDNext, folder.LastUID, time.Now().Unix())
	}

	bodySection := &imap.FetchItemBodySection{Peek: true}
	for start := 0; start < len(uids); start += fetchBatchSize {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		end := start + fetchBatchSize
		if end > len(uids) {
			end = len(uids)
		}
		var set imap.UIDSet
		for _, uid := range uids[start:end] {
			set.AddNum(uid)
		}
		opts := &imap.FetchOptions{
			UID:          true,
			Envelope:     true,
			InternalDate: true,
			RFC822Size:   true,
			Flags:        true,
			BodySection:  []*imap.FetchItemBodySection{bodySection},
		}
		cmd := client.Fetch(set, opts)
		for {
			data := cmd.Next()
			if data == nil {
				break
			}
			buf, err := data.Collect()
			if err != nil {
				_ = cmd.Close()
				return fmt.Errorf("fetch message: %w", err)
			}
			raw := buf.FindBodySection(bodySection)
			if len(raw) == 0 {
				_ = cmd.Close()
				return fmt.Errorf("message UID %d has no body", buf.UID)
			}
			flags := make([]string, 0, len(buf.Flags))
			for _, f := range buf.Flags {
				flags = append(flags, string(f))
			}
			path, err := mailstore.WriteMessage(accountDir, folder.Slug, raw, flags)
			if err != nil {
				_ = cmd.Close()
				return err
			}
			sum := sha256.Sum256(raw)
			subject, from, to, messageID, sentAt := envelopeMeta(buf)
			size := buf.RFC822Size
			if size <= 0 {
				size = int64(len(raw))
			}
			inserted, err := st.InsertMessage(ctx, &store.Message{
				AccountID: account.ID,
				FolderID:  folder.ID,
				UID:       uint32(buf.UID),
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
				_ = cmd.Close()
				return fmt.Errorf("index message UID %d: %w", buf.UID, err)
			}
			if uint32(buf.UID) > folder.LastUID {
				folder.LastUID = uint32(buf.UID)
			}
			if inserted {
				*newMessages = *newMessages + 1
			}
		}
		if err := cmd.Close(); err != nil {
			return fmt.Errorf("close fetch: %w", err)
		}
		lastSynced := time.Now().Unix()
		if err := st.SetFolderSyncState(ctx, folder.ID, folder.UIDValidity, folder.UIDNext, folder.LastUID, lastSynced); err != nil {
			return fmt.Errorf("save folder progress: %w", err)
		}
		if report != nil {
			report()
		}
		logger.Debug("sync progress", "folder", folder.Name, "new", *newMessages, "last_uid", folder.LastUID)
	}
	return nil
}

func envelopeMeta(buf *imapclient.FetchMessageBuffer) (subject, from, to, messageID string, sentAt int64) {
	if buf.Envelope != nil {
		subject = buf.Envelope.Subject
		from = formatAddrs(buf.Envelope.From)
		to = formatAddrs(buf.Envelope.To)
		messageID = strings.Trim(buf.Envelope.MessageID, "<>")
		if !buf.Envelope.Date.IsZero() {
			sentAt = buf.Envelope.Date.Unix()
		}
	}
	if sentAt == 0 && !buf.InternalDate.IsZero() {
		sentAt = buf.InternalDate.Unix()
	}
	if sentAt == 0 {
		sentAt = time.Now().Unix()
	}
	return subject, from, to, messageID, sentAt
}

func formatAddrs(addrs []imap.Address) string {
	parts := make([]string, 0, len(addrs))
	for _, addr := range addrs {
		value := addr.Addr()
		if value == "" {
			continue
		}
		if addr.Name != "" {
			parts = append(parts, fmt.Sprintf("%s <%s>", addr.Name, value))
		} else {
			parts = append(parts, value)
		}
	}
	return strings.Join(parts, ", ")
}
