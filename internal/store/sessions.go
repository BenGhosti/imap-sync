package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/BenGhosti/imap-sync/internal/secure"
)

// Session stages. A "totp" session is only allowed to finish the second factor.
const (
	StageTOTP = "totp"
	StageAuth = "auth"
)

// Session is a server-side login session. TokenHash is the SHA-256 of the
// cookie value; the raw token is never stored.
type Session struct {
	TokenHash string
	UserID    int64
	Stage     string
	CSRF      string
	IP        string
	UserAgent string
	CreatedAt int64
	ExpiresAt int64
	LastSeen  int64
}

// CreateSession stores a new session and returns the raw cookie token.
func (s *Store) CreateSession(ctx context.Context, userID int64, stage string, ttl time.Duration, ip, userAgent string) (*Session, string, error) {
	raw := secure.RandomToken(32)
	csrf := secure.RandomToken(32)
	now := time.Now()
	sess := &Session{
		TokenHash: secure.HashToken(raw),
		UserID:    userID,
		Stage:     stage,
		CSRF:      csrf,
		IP:        ip,
		UserAgent: truncate(userAgent, 300),
		CreatedAt: now.Unix(),
		ExpiresAt: now.Add(ttl).Unix(),
		LastSeen:  now.Unix(),
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions(token_hash, user_id, stage, csrf_token, ip, user_agent, created_at, expires_at, last_seen)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.TokenHash, sess.UserID, sess.Stage, sess.CSRF, sess.IP, sess.UserAgent,
		sess.CreatedAt, sess.ExpiresAt, sess.LastSeen)
	if err != nil {
		return nil, "", err
	}
	return sess, raw, nil
}

// SessionByToken looks up a session by its raw cookie token. It returns
// (nil, nil) when the token is unknown or expired.
func (s *Store) SessionByToken(ctx context.Context, raw string) (*Session, error) {
	if raw == "" {
		return nil, nil
	}
	hash := secure.HashToken(raw)
	var sess Session
	err := s.db.QueryRowContext(ctx,
		`SELECT token_hash, user_id, stage, csrf_token, ip, user_agent, created_at, expires_at, last_seen
		 FROM sessions WHERE token_hash = ? AND expires_at > ?`, hash, time.Now().Unix()).
		Scan(&sess.TokenHash, &sess.UserID, &sess.Stage, &sess.CSRF, &sess.IP, &sess.UserAgent,
			&sess.CreatedAt, &sess.ExpiresAt, &sess.LastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sess, nil
}

// TouchSession refreshes the last-seen timestamp and expiry.
func (s *Store) TouchSession(ctx context.Context, tokenHash string, ttl time.Duration) error {
	now := time.Now()
	_, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET last_seen = ?, expires_at = ? WHERE token_hash = ?`,
		now.Unix(), now.Add(ttl).Unix(), tokenHash)
	return err
}

// DeleteSession removes a single session.
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

// DeleteUserSessions removes all sessions of a user, optionally keeping one.
func (s *Store) DeleteUserSessions(ctx context.Context, userID int64, keepTokenHash string) error {
	if keepTokenHash == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?`, userID, keepTokenHash)
	return err
}

// CleanupSessions removes expired sessions and returns how many were deleted.
func (s *Store) CleanupSessions(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// CountSessions returns the number of active sessions of a user.
func (s *Store) CountSessions(ctx context.Context, userID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sessions WHERE user_id = ? AND expires_at > ?`,
		userID, time.Now().Unix()).Scan(&n)
	return n, err
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
