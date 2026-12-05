package store

import (
	"context"
)

// SyncRun is one account sync attempt.
type SyncRun struct {
	ID            int64
	AccountID     int64
	Status        string // running | ok | error | cancelled
	StartedAt     int64
	FinishedAt    int64
	NewMessages   int64
	TotalMessages int64
	Error         string
}

// CreateSyncRun starts a run and returns its id.
func (s *Store) CreateSyncRun(ctx context.Context, accountID int64) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO sync_runs(account_id, status, started_at) VALUES (?, 'running', ?)`,
		accountID, nowUnix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateSyncRunProgress stores live counters.
func (s *Store) UpdateSyncRunProgress(ctx context.Context, id, newMessages, totalMessages int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE sync_runs SET new_messages = ?, total_messages = ? WHERE id = ?`,
		newMessages, totalMessages, id)
	return err
}

// FinishSyncRun closes a run.
func (s *Store) FinishSyncRun(ctx context.Context, id int64, status, errMsg string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE sync_runs SET status = ?, finished_at = ?, error = ? WHERE id = ?`,
		status, nowUnix(), errMsg, id)
	return err
}

// ListSyncRuns returns the newest runs for an account.
func (s *Store) ListSyncRuns(ctx context.Context, accountID int64, limit int) ([]*SyncRun, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, account_id, status, started_at, COALESCE(finished_at, 0),
		        new_messages, total_messages, error
		 FROM sync_runs WHERE account_id = ? ORDER BY started_at DESC, id DESC LIMIT ?`,
		accountID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*SyncRun
	for rows.Next() {
		var r SyncRun
		if err := rows.Scan(&r.ID, &r.AccountID, &r.Status, &r.StartedAt, &r.FinishedAt,
			&r.NewMessages, &r.TotalMessages, &r.Error); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

// MarkInterrupted repairs state left behind by a crash or restart.
func (s *Store) MarkInterrupted(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx,
		`UPDATE accounts SET last_sync_status = 'error', last_sync_error = 'interrupted by restart'
		 WHERE last_sync_status = 'running'`); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE sync_runs SET status = 'error', error = 'interrupted by restart', finished_at = ?
		 WHERE status = 'running'`, nowUnix())
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE jobs SET status = 'error', error = 'interrupted by restart', finished_at = ?
		 WHERE status IN ('queued', 'running')`, nowUnix())
	return err
}
