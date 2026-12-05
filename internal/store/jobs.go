package store

import (
	"context"
	"database/sql"
	"errors"
)

// Job is a background operation such as a transfer.
type Job struct {
	ID         int64
	Type       string
	Status     string // queued | running | done | error
	Payload    string
	Result     string
	Error      string
	Progress   int64
	Total      int64
	CreatedAt  int64
	StartedAt  int64
	FinishedAt int64
}

// CreateJob queues a job and returns its id.
func (s *Store) CreateJob(ctx context.Context, jobType, payload string) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO jobs(type, status, payload, created_at) VALUES (?, 'queued', ?, ?)`,
		jobType, payload, nowUnix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// StartJob marks a queued job as running.
func (s *Store) StartJob(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE jobs SET status = 'running', started_at = ?, error = '' WHERE id = ?`,
		nowUnix(), id)
	return err
}

// UpdateJobProgress stores live counters.
func (s *Store) UpdateJobProgress(ctx context.Context, id, progress, total int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE jobs SET progress = ?, total = ? WHERE id = ?`, progress, total, id)
	return err
}

// FinishJob closes a job.
func (s *Store) FinishJob(ctx context.Context, id int64, status, result, errMsg string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE jobs SET status = ?, result = ?, error = ?, finished_at = ? WHERE id = ?`,
		status, result, errMsg, nowUnix(), id)
	return err
}

// JobByID loads a job or returns (nil, nil).
func (s *Store) JobByID(ctx context.Context, id int64) (*Job, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, type, status, payload, result, error, progress, total,
		        created_at, COALESCE(started_at, 0), COALESCE(finished_at, 0)
		 FROM jobs WHERE id = ?`, id)
	var j Job
	err := row.Scan(&j.ID, &j.Type, &j.Status, &j.Payload, &j.Result, &j.Error,
		&j.Progress, &j.Total, &j.CreatedAt, &j.StartedAt, &j.FinishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

// ListJobs returns the newest jobs, optionally filtered by type.
func (s *Store) ListJobs(ctx context.Context, jobType string, limit int) ([]*Job, error) {
	if limit <= 0 {
		limit = 20
	}
	query := `SELECT id, type, status, payload, result, error, progress, total,
	                 created_at, COALESCE(started_at, 0), COALESCE(finished_at, 0)
	          FROM jobs`
	args := []any{}
	if jobType != "" {
		query += ` WHERE type = ?`
		args = append(args, jobType)
	}
	query += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Job
	for rows.Next() {
		var j Job
		if err := rows.Scan(&j.ID, &j.Type, &j.Status, &j.Payload, &j.Result, &j.Error,
			&j.Progress, &j.Total, &j.CreatedAt, &j.StartedAt, &j.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, &j)
	}
	return out, rows.Err()
}
