package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/BenGhosti/imap-sync/internal/secure"
)

// ErrNotFound is returned when a requested record does not exist.
var ErrNotFound = errors.New("not found")

// ErrAlreadySetup is returned when an admin account already exists. The app is
// single-admin by design.
var ErrAlreadySetup = errors.New("already set up")

// User is the single admin account of the application.
type User struct {
	ID            int64
	Username      string
	PasswordHash  string
	TOTPSecretEnc []byte
	TOTPEnabled   bool
	CreatedAt     int64
	UpdatedAt     int64
}

// RecoveryCode is one unused or used recovery code row.
type RecoveryCode struct {
	ID       int64
	CodeHash string
	UsedAt   *int64
}

// CountUsers returns how many admin users exist.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM users`).Scan(&n)
	return n, err
}

// CreateUser inserts a new admin user.
func (s *Store) CreateUser(ctx context.Context, username, passwordHash string, totpSecretEnc []byte, totpEnabled bool) (*User, error) {
	username = strings.TrimSpace(username)
	now := nowUnix()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO users(username, password_hash, totp_secret_enc, totp_enabled, created_at, updated_at)
		 SELECT ?, ?, ?, ?, ?, ?
		 WHERE NOT EXISTS (SELECT 1 FROM users)`,
		username, passwordHash, totpSecretEnc, boolInt(totpEnabled), now, now)
	if err != nil {
		return nil, fmt.Errorf("insert user: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, ErrAlreadySetup
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.UserByID(ctx, id)
}

// UserByID loads a user by primary key.
func (s *Store) UserByID(ctx context.Context, id int64) (*User, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, totp_secret_enc, totp_enabled, created_at, updated_at
		 FROM users WHERE id = ?`, id)
	return scanUser(row)
}

// UserByUsername loads a user by case-insensitive username.
func (s *Store) UserByUsername(ctx context.Context, username string) (*User, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, totp_secret_enc, totp_enabled, created_at, updated_at
		 FROM users WHERE username = ? COLLATE NOCASE`, strings.TrimSpace(username))
	return scanUser(row)
}

func scanUser(row *sql.Row) (*User, error) {
	var u User
	var enabled int
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.TOTPSecretEnc, &enabled, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.TOTPEnabled = enabled == 1
	return &u, nil
}

// UpdatePassword replaces the password hash of a user.
func (s *Store) UpdatePassword(ctx context.Context, id int64, passwordHash string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`,
		passwordHash, nowUnix(), id)
	return err
}

// SetTOTP updates the encrypted TOTP secret and enabled flag.
func (s *Store) SetTOTP(ctx context.Context, id int64, secretEnc []byte, enabled bool) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET totp_secret_enc = ?, totp_enabled = ?, updated_at = ? WHERE id = ?`,
		secretEnc, boolInt(enabled), nowUnix(), id)
	return err
}

// ReplaceRecoveryCodes removes old codes and stores new hashes in one transaction.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, userID int64, hashes []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	now := nowUnix()
	for _, h := range hashes {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO recovery_codes(user_id, code_hash, created_at) VALUES (?, ?, ?)`,
			userID, h, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UnusedRecoveryCodes returns the unused recovery code hashes for a user.
func (s *Store) UnusedRecoveryCodes(ctx context.Context, userID int64) ([]RecoveryCode, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, code_hash, used_at FROM recovery_codes
		 WHERE user_id = ? AND used_at IS NULL ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []RecoveryCode
	for rows.Next() {
		var rc RecoveryCode
		if err := rows.Scan(&rc.ID, &rc.CodeHash, &rc.UsedAt); err != nil {
			return nil, err
		}
		out = append(out, rc)
	}
	return out, rows.Err()
}

// ConsumeRecoveryCode verifies a recovery code and marks it as used. It
// returns false when the code does not match any unused entry.
func (s *Store) ConsumeRecoveryCode(ctx context.Context, userID int64, hmacKey []byte, code string) (bool, error) {
	codes, err := s.UnusedRecoveryCodes(ctx, userID)
	if err != nil {
		return false, err
	}
	for _, rc := range codes {
		if secure.VerifyRecoveryHash(hmacKey, code, rc.CodeHash) {
			res, err := s.db.ExecContext(ctx,
				`UPDATE recovery_codes SET used_at = ? WHERE id = ? AND used_at IS NULL`,
				nowUnix(), rc.ID)
			if err != nil {
				return false, err
			}
			n, _ := res.RowsAffected()
			return n > 0, nil
		}
	}
	return false, nil
}

// CountUnusedRecoveryCodes is used on the settings page.
func (s *Store) CountUnusedRecoveryCodes(ctx context.Context, userID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM recovery_codes WHERE user_id = ? AND used_at IS NULL`, userID).Scan(&n)
	return n, err
}

// ConsumeTOTPStep atomically records a TOTP time step. It returns false when
// the step was already used or is older than the last accepted step, which
// prevents replaying a code within its validity window.
func (s *Store) ConsumeTOTPStep(ctx context.Context, userID, step int64) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET totp_last_step = ? WHERE id = ? AND totp_last_step < ?`,
		step, userID, step)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
