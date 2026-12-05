package store

import (
	"context"
)

// Message is one indexed message. The raw file lives in the Maildir archive.
type Message struct {
	ID        int64
	AccountID int64
	FolderID  int64
	UID       uint32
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
		`INSERT OR IGNORE INTO messages(account_id, folder_id, uid, message_id, subject,
		        from_addr, to_addr, sent_at, size, flags, path, sha256, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.AccountID, m.FolderID, m.UID, m.MessageID, m.Subject,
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

// CountMessagesForFolder returns the indexed message count of a folder.
func (s *Store) CountMessagesForFolder(ctx context.Context, folderID int64) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM messages WHERE folder_id = ?`, folderID).Scan(&n)
	return n, err
}
