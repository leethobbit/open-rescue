package store

import (
	"context"
	"fmt"
	"time"
)

// Session is a logged-in browser. Only the token hash is stored.
type Session struct {
	TokenHash  string
	User       User
	ExpiresAt  time.Time
	LastSeenAt time.Time
}

func (s *Store) CreateSession(ctx context.Context, q Querier, tokenHash string, userID int64, now, expires time.Time) error {
	ts := FormatTime(now)
	_, err := q.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, user_id, created_at, expires_at, last_seen_at) VALUES (?, ?, ?, ?, ?)`,
		tokenHash, userID, ts, FormatTime(expires), ts)
	if err != nil {
		return fmt.Errorf("creating session: %w", err)
	}
	return nil
}

// SessionByToken returns the live session for tokenHash whose user is active.
func (s *Store) SessionByToken(ctx context.Context, tokenHash string, now time.Time) (Session, error) {
	row := s.DB.QueryRowContext(ctx,
		`SELECT s.expires_at, s.last_seen_at,
		        u.id, u.email, u.display_name, u.role, u.password_hash, u.active, COALESCE(u.last_login_at, ''), u.created_at
		   FROM sessions s JOIN users u ON u.id = s.user_id
		  WHERE s.token_hash = ? AND s.expires_at > ? AND u.active = 1`,
		tokenHash, FormatTime(now))
	var sess Session
	var exp, seen string
	var active int
	u := &sess.User
	err := row.Scan(&exp, &seen, &u.ID, &u.Email, &u.DisplayName, &u.Role, &u.PasswordHash, &active, &u.LastLoginAt, &u.CreatedAt)
	if err != nil {
		return Session{}, fmt.Errorf("session lookup: %w", notFound(err))
	}
	u.Active = active == 1
	sess.TokenHash = tokenHash
	if sess.ExpiresAt, err = ParseTime(exp); err != nil {
		return Session{}, fmt.Errorf("parsing session expiry: %w", err)
	}
	if sess.LastSeenAt, err = ParseTime(seen); err != nil {
		return Session{}, fmt.Errorf("parsing session last seen: %w", err)
	}
	return sess, nil
}

// ExtendSession slides the expiry forward.
func (s *Store) ExtendSession(ctx context.Context, tokenHash string, now, expires time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ?, expires_at = ? WHERE token_hash = ?`,
		FormatTime(now), FormatTime(expires), tokenHash)
	return err
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

// DeleteUserSessions logs a user out everywhere (deactivation, password reset).
func (s *Store) DeleteUserSessions(ctx context.Context, q Querier, userID int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	if err != nil {
		return fmt.Errorf("deleting sessions for user %d: %w", userID, err)
	}
	return nil
}

// DeleteOtherSessions logs a user out of every browser except keepHash.
func (s *Store) DeleteOtherSessions(ctx context.Context, q Querier, userID int64, keepHash string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?`, userID, keepHash)
	if err != nil {
		return fmt.Errorf("deleting other sessions for user %d: %w", userID, err)
	}
	return nil
}

func (s *Store) PurgeExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, FormatTime(now))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
