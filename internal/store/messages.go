package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// Message is one indexed message. The raw file lives in the Maildir archive.
type Message struct {
	ID        int64
	AccountID int64
	FolderID  int64
	UID       uint32
	RemoteID  string
	MessageID string
	Subject   string
	FromAddr  string
	ToAddr    string
	SentAt    int64
	Size      int64
	Flags     string
	Path      string
	SHA256    string
	CreatedAt int64
}

// InsertMessage indexes one message. It reports whether a new row was created;
// duplicate folder/UID pairs are ignored.
func (s *Store) InsertMessage(ctx context.Context, m *Message) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO messages(account_id, folder_id, uid, remote_id, message_id, subject,
		        from_addr, to_addr, sent_at, size, flags, path, sha256, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.AccountID, m.FolderID, m.UID, m.RemoteID, m.MessageID, m.Subject,
		m.FromAddr, m.ToAddr, m.SentAt, m.Size, m.Flags, m.Path, m.SHA256, m.CreatedAt)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// ExistingRemoteIDs returns which of the given provider message ids are
// already indexed for a folder.
func (s *Store) ExistingRemoteIDs(ctx context.Context, folderID int64, ids []string) (map[string]bool, error) {
	out := make(map[string]bool, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, 0, len(ids)+1)
	args = append(args, folderID)
	for i, id := range ids {
		placeholders[i] = "?"
		args = append(args, id)
	}
	// #nosec G201 G202 -- the query only contains generated "?" placeholders; every value is a bound parameter.
	query := `SELECT remote_id FROM messages WHERE folder_id = ? AND remote_id IN (` +
		strings.Join(placeholders, ",") + `)`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// NextFolderUID allocates the next synthetic UID for a folder. Zoho API
// messages have no IMAP UID, so the archive assigns a local, monotonic one.
func (s *Store) NextFolderUID(ctx context.Context, folderID int64) (uint32, error) {
	var last uint32
	if err := s.db.QueryRowContext(ctx,
		`SELECT last_uid FROM folders WHERE id = ?`, folderID).Scan(&last); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	next := last + 1
	if _, err := s.db.ExecContext(ctx,
		`UPDATE folders SET last_uid = ? WHERE id = ?`, next, folderID); err != nil {
		return 0, err
	}
	return next, nil
}

// CountMessagesForFolder returns the indexed message count of a folder.
func (s *Store) CountMessagesForFolder(ctx context.Context, folderID int64) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM messages WHERE folder_id = ?`, folderID).Scan(&n)
	return n, err
}

// ListMessagesForFolder returns the indexed messages of a folder ordered by UID.
// since/until are unix seconds; 0 means no bound.
func (s *Store) ListMessagesForFolder(ctx context.Context, folderID, since, until int64) ([]*Message, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, account_id, folder_id, uid, message_id, subject, from_addr, to_addr,
		        COALESCE(sent_at, 0), size, flags, path, sha256, created_at
		 FROM messages
		 WHERE folder_id = ?
		   AND (? = 0 OR COALESCE(sent_at, 0) >= ?)
		   AND (? = 0 OR COALESCE(sent_at, 0) <= ?)
		 ORDER BY uid`,
		folderID, since, since, until, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.AccountID, &m.FolderID, &m.UID, &m.MessageID,
			&m.Subject, &m.FromAddr, &m.ToAddr, &m.SentAt, &m.Size, &m.Flags,
			&m.Path, &m.SHA256, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &m)
	}
	return out, rows.Err()
}
