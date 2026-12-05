// Package transfer copies messages from the local archive into another IMAP
// account using APPEND. It never deletes anything on either side.
package transfer

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"os"
	"strings"
	"time"

	"github.com/BenGhosti/imap-sync/internal/imapx"
	"github.com/BenGhosti/imap-sync/internal/secure"
	"github.com/BenGhosti/imap-sync/internal/store"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// Request describes one transfer run.
type Request struct {
	SourceFolderID  int64  `json:"source_folder_id"`
	TargetAccountID int64  `json:"target_account_id"`
	TargetFolder    string `json:"target_folder"`
	Since           int64  `json:"since"`
	Until           int64  `json:"until"`
	DryRun          bool   `json:"dry_run"`
	CreateFolder    bool   `json:"create_folder"`
}

// Result summarises a transfer.
type Result struct {
	Total    int      `json:"total"`
	Appended int      `json:"appended"`
	Skipped  int      `json:"skipped"`
	Failed   int      `json:"failed"`
	DryRun   bool     `json:"dry_run"`
	Errors   []string `json:"errors,omitempty"`
}

// ProgressFunc is called after each message.
type ProgressFunc func(done, total int)

// Run executes the transfer. Per-message failures are collected in Result;
// connection, folder and protocol failures are returned as errors.
func Run(ctx context.Context, st *store.Store, key []byte, req Request, logger *slog.Logger, progress ProgressFunc) (*Result, error) {
	sourceFolder, err := st.FolderByID(ctx, req.SourceFolderID)
	if err != nil {
		return nil, fmt.Errorf("load source folder: %w", err)
	}
	if sourceFolder == nil {
		return nil, fmt.Errorf("source folder not found")
	}
	targetAccount, err := st.AccountByID(ctx, req.TargetAccountID)
	if err != nil {
		return nil, fmt.Errorf("load target account: %w", err)
	}
	if targetAccount == nil {
		return nil, fmt.Errorf("target account not found")
	}
	targetFolder := strings.TrimSpace(req.TargetFolder)
	if targetFolder == "" {
		return nil, fmt.Errorf("target folder is empty")
	}
	if sourceFolder.AccountID == req.TargetAccountID && strings.EqualFold(sourceFolder.Name, targetFolder) {
		return nil, fmt.Errorf("source and target are the same folder")
	}

	messages, err := st.ListMessagesForFolder(ctx, sourceFolder.ID, req.Since, req.Until)
	if err != nil {
		return nil, fmt.Errorf("load source messages: %w", err)
	}
	result := &Result{Total: len(messages), DryRun: req.DryRun}
	if len(messages) == 0 {
		return result, nil
	}

	username, err := secure.Decrypt(key, targetAccount.UsernameEnc)
	if err != nil {
		return nil, fmt.Errorf("decrypt target username: %w", err)
	}
	password, err := secure.Decrypt(key, targetAccount.PasswordEnc)
	if err != nil {
		return nil, fmt.Errorf("decrypt target password: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()

	client, err := imapx.Dial(ctx, imapx.Settings{
		Host:     targetAccount.Host,
		Port:     targetAccount.Port,
		Security: targetAccount.Security,
		Username: string(username),
		Password: string(password),
	})
	if err != nil {
		return nil, err
	}
	defer client.Close()
	stop := imapx.Watch(ctx, client)
	defer stop()

	if _, err := client.Select(targetFolder, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		if !req.CreateFolder {
			return nil, fmt.Errorf("select target folder %q: %w", targetFolder, err)
		}
		if err := client.Create(targetFolder, nil).Wait(); err != nil {
			return nil, fmt.Errorf("create target folder %q: %w", targetFolder, err)
		}
		if _, err := client.Select(targetFolder, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
			return nil, fmt.Errorf("select target folder %q after create: %w", targetFolder, err)
		}
	}

	targetIDs, err := collectTargetIDs(client)
	if err != nil {
		return nil, fmt.Errorf("read target message IDs: %w", err)
	}
	logger.Info("transfer started",
		"source_folder", sourceFolder.Name,
		"target_account", targetAccount.Email,
		"target_folder", targetFolder,
		"messages", len(messages),
		"dry_run", req.DryRun)

	if progress != nil {
		progress(0, len(messages))
	}
	done := 0
	for _, m := range messages {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		done++
		id := strings.Trim(strings.TrimSpace(m.MessageID), "<>")
		if id != "" && targetIDs[id] {
			result.Skipped++
			callProgress(progress, done, result.Total)
			continue
		}
		if req.DryRun {
			result.Appended++
			callProgress(progress, done, result.Total)
			continue
		}
		raw, err := os.ReadFile(m.Path)
		if err != nil {
			addError(result, fmt.Sprintf("UID %d: read archive file: %v", m.UID, err))
			callProgress(progress, done, result.Total)
			continue
		}
		date := time.Unix(m.SentAt, 0)
		if m.SentAt <= 0 {
			date = time.Now()
		}
		cmd := client.Append(targetFolder, int64(len(raw)), &imap.AppendOptions{
			Flags: appendFlags(m.Flags),
			Time:  date,
		})
		if _, err := cmd.Write(raw); err != nil {
			_ = cmd.Close()
			return result, fmt.Errorf("append UID %d: write: %w", m.UID, err)
		}
		if err := cmd.Close(); err != nil {
			return result, fmt.Errorf("append UID %d: close: %w", m.UID, err)
		}
		if _, err := cmd.Wait(); err != nil {
			addError(result, fmt.Sprintf("UID %d: append: %v", m.UID, err))
			callProgress(progress, done, result.Total)
			continue
		}
		if id != "" {
			targetIDs[id] = true
		}
		result.Appended++
		callProgress(progress, done, result.Total)
	}
	logger.Info("transfer finished",
		"target_account", targetAccount.Email,
		"folder", targetFolder,
		"appended", result.Appended,
		"skipped", result.Skipped,
		"failed", result.Failed,
		"dry_run", result.DryRun)
	return result, nil
}

func collectTargetIDs(client *imapclient.Client) (map[string]bool, error) {
	ids := make(map[string]bool)
	var set imap.UIDSet
	set.AddRange(1, imap.UID(math.MaxUint32))
	cmd := client.Fetch(set, &imap.FetchOptions{UID: true, Envelope: true})
	for {
		data := cmd.Next()
		if data == nil {
			break
		}
		buf, err := data.Collect()
		if err != nil {
			_ = cmd.Close()
			return nil, err
		}
		if buf.Envelope != nil {
			id := strings.Trim(strings.TrimSpace(buf.Envelope.MessageID), "<>")
			if id != "" {
				ids[id] = true
			}
		}
	}
	if err := cmd.Close(); err != nil {
		return nil, err
	}
	return ids, nil
}

func appendFlags(flags string) []imap.Flag {
	allowed := map[string]string{
		`\seen`:     `\Seen`,
		`\answered`: `\Answered`,
		`\flagged`:  `\Flagged`,
		`\draft`:    `\Draft`,
	}
	var out []imap.Flag
	for _, f := range strings.Fields(flags) {
		if canonical, ok := allowed[strings.ToLower(f)]; ok {
			out = append(out, imap.Flag(canonical))
		}
	}
	return out
}

func addError(result *Result, msg string) {
	result.Failed++
	if len(result.Errors) < 8 {
		result.Errors = append(result.Errors, msg)
	}
}

func callProgress(progress ProgressFunc, done, total int) {
	if progress != nil {
		progress(done, total)
	}
}
