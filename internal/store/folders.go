package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/BenGhosti/imap-sync/internal/naming"
)

// Folder is one mailbox below an account.
type Folder struct {
	ID           int64
	AccountID    int64
	Name         string
	Slug         string
	Delimiter    string
	RemoteID     string
	UIDValidity  uint32
	UIDNext      uint32
	LastUID      uint32
	Selected     bool
	Selectable   bool
	LastSyncedAt int64
}

const folderColumns = `id, account_id, name, slug, delimiter, remote_id, uid_validity, uid_next, last_uid,
		        selected, selectable, COALESCE(last_synced_at, 0)`

func (s *Store) ListFolders(ctx context.Context, accountID int64) ([]*Folder, error) {
	return s.queryFolders(ctx,
		`SELECT `+folderColumns+`
		 FROM folders WHERE account_id = ? ORDER BY selected DESC, name COLLATE NOCASE`,
		accountID)
}

// ListSelectedFolders returns folders enabled for syncing.
func (s *Store) ListSelectedFolders(ctx context.Context, accountID int64) ([]*Folder, error) {
	return s.queryFolders(ctx,
		`SELECT `+folderColumns+`
		 FROM folders WHERE account_id = ? AND selected = 1 AND selectable = 1
		 ORDER BY name COLLATE NOCASE`,
		accountID)
}

// FolderByID loads a folder or returns (nil, nil).
func (s *Store) FolderByID(ctx context.Context, id int64) (*Folder, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+folderColumns+`
		 FROM folders WHERE id = ?`, id)
	f, err := scanFolder(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return f, err
}

func (s *Store) queryFolders(ctx context.Context, query string, accountID int64) ([]*Folder, error) {
	rows, err := s.db.QueryContext(ctx, query, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Folder
	for rows.Next() {
		f, err := scanFolder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func scanFolder(row rowScanner) (*Folder, error) {
	var f Folder
	var selected, selectable int
	err := row.Scan(&f.ID, &f.AccountID, &f.Name, &f.Slug, &f.Delimiter, &f.RemoteID,
		&f.UIDValidity, &f.UIDNext, &f.LastUID, &selected, &selectable, &f.LastSyncedAt)
	if err != nil {
		return nil, err
	}
	f.Selected = selected == 1
	f.Selectable = selectable == 1
	return &f, nil
}

// EnsureFolder creates a folder row if necessary and refreshes its metadata.
// New folders start unselected.
func (s *Store) EnsureFolder(ctx context.Context, accountID int64, name, delimiter string, selectable bool) (*Folder, error) {
	f, err := s.folderByName(ctx, accountID, name)
	if err != nil {
		return nil, err
	}
	if f != nil {
		if _, err := s.db.ExecContext(ctx,
			`UPDATE folders SET delimiter = ?, selectable = ? WHERE id = ?`,
			delimiter, boolInt(selectable), f.ID); err != nil {
			return nil, err
		}
		f.Delimiter = delimiter
		f.Selectable = selectable
		return f, nil
	}

	slug, err := s.uniqueFolderSlug(ctx, accountID, naming.Slugify(name))
	if err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO folders(account_id, name, slug, delimiter, selected, selectable)
		 VALUES (?, ?, ?, ?, 0, ?)`,
		accountID, name, slug, delimiter, boolInt(selectable))
	if err != nil {
		return nil, fmt.Errorf("insert folder %q: %w", name, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.FolderByID(ctx, id)
}

func (s *Store) folderByName(ctx context.Context, accountID int64, name string) (*Folder, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+folderColumns+`
		 FROM folders WHERE account_id = ? AND name = ?`, accountID, name)
	f, err := scanFolder(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return f, err
}

// SetFolderRemoteID stores the provider-side folder identifier.
func (s *Store) SetFolderRemoteID(ctx context.Context, id int64, remoteID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE folders SET remote_id = ? WHERE id = ?`, remoteID, id)
	return err
}

func (s *Store) uniqueFolderSlug(ctx context.Context, accountID int64, base string) (string, error) {
	candidate := base
	for i := 2; i < 1000; i++ {
		var n int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(1) FROM folders WHERE account_id = ? AND slug = ?`,
			accountID, candidate).Scan(&n); err != nil {
			return "", err
		}
		if n == 0 {
			return candidate, nil
		}
		candidate = fmt.Sprintf("%s-%d", base, i)
	}
	return "", fmt.Errorf("could not allocate folder slug for %q", base)
}

// SetFolderSelected enables or disables syncing for a folder.
func (s *Store) SetFolderSelected(ctx context.Context, id int64, selected bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE folders SET selected = ? WHERE id = ?`, boolInt(selected), id)
	return err
}

// SetFolderSyncState records UID progress after a fetch.
func (s *Store) SetFolderSyncState(ctx context.Context, id int64, uidValidity, uidNext, lastUID uint32, lastSyncedAt int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE folders SET uid_validity = ?, uid_next = ?, last_uid = ?, last_synced_at = ? WHERE id = ?`,
		uidValidity, uidNext, lastUID, lastSyncedAt, id)
	return err
}

// DeleteFolderMessages removes the index rows for a folder. Maildir files are
// left on disk; this is used when UIDVALIDITY changes and the folder is
// re-indexed.
func (s *Store) DeleteFolderMessages(ctx context.Context, folderID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM messages WHERE folder_id = ?`, folderID)
	return err
}
