package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/BenGhosti/imap-sync/internal/naming"
)

// Account is one configured IMAP account. UsernameEnc and PasswordEnc are
// AES-GCM blobs; the plaintext never leaves the process.
type Account struct {
	ID                  int64
	Name                string
	Email               string
	Slug                string
	Host                string
	Port                int
	Security            string // tls | starttls | none
	UsernameEnc         []byte
	PasswordEnc         []byte
	Enabled             bool
	SyncIntervalMinutes int
	IncludeFolders      string
	ExcludeFolders      string
	LastSyncAt          int64
	LastSyncStatus      string
	LastSyncError       string
	CreatedAt           int64
	UpdatedAt           int64
}

// Stats is the dashboard summary.
type Stats struct {
	Accounts     int64
	Enabled      int64
	Messages     int64
	StorageBytes int64
	LastSyncAt   int64
}

func (s *Store) ListAccounts(ctx context.Context) ([]*Account, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, email, slug, host, port, security, username_enc, password_enc,
		        enabled, sync_interval_minutes, include_folders, exclude_folders,
		        COALESCE(last_sync_at, 0), last_sync_status, last_sync_error,
		        created_at, updated_at
		 FROM accounts ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AccountByID loads an account or returns (nil, nil).
func (s *Store) AccountByID(ctx context.Context, id int64) (*Account, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, name, email, slug, host, port, security, username_enc, password_enc,
		        enabled, sync_interval_minutes, include_folders, exclude_folders,
		        COALESCE(last_sync_at, 0), last_sync_status, last_sync_error,
		        created_at, updated_at
		 FROM accounts WHERE id = ?`, id)
	a, err := scanAccount(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return a, err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAccount(row rowScanner) (*Account, error) {
	var a Account
	var enabled int
	err := row.Scan(
		&a.ID, &a.Name, &a.Email, &a.Slug, &a.Host, &a.Port, &a.Security,
		&a.UsernameEnc, &a.PasswordEnc, &enabled, &a.SyncIntervalMinutes,
		&a.IncludeFolders, &a.ExcludeFolders,
		&a.LastSyncAt, &a.LastSyncStatus, &a.LastSyncError,
		&a.CreatedAt, &a.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	a.Enabled = enabled == 1
	return &a, nil
}

// CreateAccount inserts an account and returns its id.
func (s *Store) CreateAccount(ctx context.Context, a *Account) (int64, error) {
	now := nowUnix()
	if a.SyncIntervalMinutes <= 0 {
		a.SyncIntervalMinutes = 60
	}
	if a.Security == "" {
		a.Security = "tls"
	}
	if a.Slug == "" {
		a.Slug = naming.Slugify(a.Email)
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO accounts(name, email, slug, host, port, security, username_enc, password_enc,
		        enabled, sync_interval_minutes, include_folders, exclude_folders, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.Name, a.Email, a.Slug, a.Host, a.Port, a.Security, a.UsernameEnc, a.PasswordEnc,
		boolInt(a.Enabled), a.SyncIntervalMinutes, a.IncludeFolders, a.ExcludeFolders, now, now)
	if err != nil {
		return 0, fmt.Errorf("insert account: %w", err)
	}
	return res.LastInsertId()
}

// UpdateAccount writes the editable fields of an account.
func (s *Store) UpdateAccount(ctx context.Context, a *Account) error {
	if a.Security == "" {
		a.Security = "tls"
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE accounts SET name = ?, email = ?, host = ?, port = ?, security = ?,
		        username_enc = ?, password_enc = ?, enabled = ?, sync_interval_minutes = ?,
		        include_folders = ?, exclude_folders = ?, updated_at = ?
		 WHERE id = ?`,
		a.Name, a.Email, a.Host, a.Port, a.Security, a.UsernameEnc, a.PasswordEnc,
		boolInt(a.Enabled), a.SyncIntervalMinutes, a.IncludeFolders, a.ExcludeFolders,
		nowUnix(), a.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteAccount removes an account and (via cascade) its folders and messages.
func (s *Store) DeleteAccount(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM accounts WHERE id = ?`, id)
	return err
}

// SetAccountSyncState records the result of the last sync.
func (s *Store) SetAccountSyncState(ctx context.Context, id int64, status, errMsg string, at int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE accounts SET last_sync_at = ?, last_sync_status = ?, last_sync_error = ? WHERE id = ?`,
		at, status, errMsg, id)
	return err
}

// SetAccountSyncStatus updates the status without changing the last successful
// sync time. Used when a sync starts.
func (s *Store) SetAccountSyncStatus(ctx context.Context, id int64, status, errMsg string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE accounts SET last_sync_status = ?, last_sync_error = ? WHERE id = ?`,
		status, errMsg, id)
	return err
}

// DueAccounts returns enabled accounts whose interval has elapsed. Accounts
// that never synced (last_sync_at = 0) are skipped: the first sync is manual.
func (s *Store) DueAccounts(ctx context.Context, now int64) ([]*Account, error) {
	accounts, err := s.ListAccounts(ctx)
	if err != nil {
		return nil, err
	}
	var due []*Account
	for _, a := range accounts {
		if !a.Enabled || a.LastSyncAt <= 0 {
			continue
		}
		interval := int64(a.SyncIntervalMinutes) * 60
		if interval <= 0 {
			interval = 3600
		}
		if a.LastSyncAt+interval <= now {
			due = append(due, a)
		}
	}
	return due, nil
}

// Stats returns aggregate numbers for the dashboard.
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	var st Stats
	err := s.db.QueryRowContext(ctx,
		`SELECT (SELECT COUNT(1) FROM accounts),
		        (SELECT COUNT(1) FROM accounts WHERE enabled = 1),
		        (SELECT COUNT(1) FROM messages),
		        (SELECT COALESCE(SUM(size), 0) FROM messages),
		        (SELECT COALESCE(MAX(last_sync_at), 0) FROM accounts)`).
		Scan(&st.Accounts, &st.Enabled, &st.Messages, &st.StorageBytes, &st.LastSyncAt)
	return st, err
}
