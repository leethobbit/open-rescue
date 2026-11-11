package store

import (
	"context"
	"fmt"
	"time"
)

const (
	InviteKindInvite = "invite"
	InviteKindReset  = "reset"
)

// Invite is a one-time link: either "join as <role>" or "set a new password".
type Invite struct {
	ID        int64
	Kind      string
	Email     string
	Role      Role  // invite only
	UserID    int64 // reset only
	CreatedBy int64
	CreatedAt string
	ExpiresAt string
}

func (s *Store) CreateInvite(ctx context.Context, q Querier, tokenHash string, inv Invite, now, expires time.Time) (int64, error) {
	var role any
	if inv.Role != "" {
		role = inv.Role
	}
	res, err := q.ExecContext(ctx,
		`INSERT INTO invites (token_hash, kind, email, role, user_id, created_by, created_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		tokenHash, inv.Kind, NormalizeEmail(inv.Email), role, nullInt64(inv.UserID), nullInt64(inv.CreatedBy),
		FormatTime(now), FormatTime(expires))
	if err != nil {
		return 0, fmt.Errorf("creating invite: %w", err)
	}
	return res.LastInsertId()
}

// InviteByToken returns an unused, unexpired invite.
func (s *Store) InviteByToken(ctx context.Context, tokenHash string, now time.Time) (Invite, error) {
	var inv Invite
	err := s.DB.QueryRowContext(ctx,
		`SELECT id, kind, email, COALESCE(role, ''), COALESCE(user_id, 0), COALESCE(created_by, 0), created_at, expires_at
		   FROM invites WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?`,
		tokenHash, FormatTime(now)).
		Scan(&inv.ID, &inv.Kind, &inv.Email, &inv.Role, &inv.UserID, &inv.CreatedBy, &inv.CreatedAt, &inv.ExpiresAt)
	if err != nil {
		return Invite{}, fmt.Errorf("invite lookup: %w", notFound(err))
	}
	return inv, nil
}

// MarkInviteUsed consumes an invite; it fails if the invite was already used,
// which closes the double-submit race.
func (s *Store) MarkInviteUsed(ctx context.Context, q Querier, id int64, now time.Time) error {
	res, err := q.ExecContext(ctx, `UPDATE invites SET used_at = ? WHERE id = ? AND used_at IS NULL`, FormatTime(now), id)
	if err != nil {
		return fmt.Errorf("using invite: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("invite %d already used: %w", id, ErrNotFound)
	}
	return nil
}

// PendingInvites lists unused, unexpired join invites (not password resets).
func (s *Store) PendingInvites(ctx context.Context, now time.Time) ([]Invite, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, kind, email, COALESCE(role, ''), COALESCE(user_id, 0), COALESCE(created_by, 0), created_at, expires_at
		   FROM invites WHERE kind = 'invite' AND used_at IS NULL AND expires_at > ? ORDER BY created_at DESC`,
		FormatTime(now))
	if err != nil {
		return nil, fmt.Errorf("listing invites: %w", err)
	}
	defer rows.Close()
	var out []Invite
	for rows.Next() {
		var inv Invite
		if err := rows.Scan(&inv.ID, &inv.Kind, &inv.Email, &inv.Role, &inv.UserID, &inv.CreatedBy, &inv.CreatedAt, &inv.ExpiresAt); err != nil {
			return nil, fmt.Errorf("scanning invite: %w", err)
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

// RevokeInvite expires an invite immediately.
func (s *Store) RevokeInvite(ctx context.Context, q Querier, id int64, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE invites SET used_at = ? WHERE id = ? AND used_at IS NULL`, FormatTime(now), id)
	return err
}
