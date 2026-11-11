package store

import (
	"context"
	"fmt"
	"time"
)

// Audit entry actions.
const (
	ActionCreate = "create"
	ActionUpdate = "update"
	ActionDelete = "delete"
	ActionLogin  = "login"
)

// Audit records who did what. Call it inside the same transaction as the change.
// userID 0 means "system" (e.g. first-run setup before anyone is logged in).
func (s *Store) Audit(ctx context.Context, q Querier, now time.Time, userID int64, action, entity string, entityID int64, summary string) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO audit_log (at, user_id, action, entity, entity_id, summary) VALUES (?, ?, ?, ?, ?, ?)`,
		FormatTime(now), nullInt64(userID), action, entity, nullInt64(entityID), summary)
	if err != nil {
		return fmt.Errorf("writing audit log: %w", err)
	}
	return nil
}

type AuditEntry struct {
	At       string
	UserName string
	Action   string
	Entity   string
	EntityID int64
	Summary  string
}

// RecentAudit returns the newest entries first.
func (s *Store) RecentAudit(ctx context.Context, limit int) ([]AuditEntry, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT a.at, COALESCE(u.display_name, 'System'), a.action, a.entity, COALESCE(a.entity_id, 0), a.summary
		   FROM audit_log a LEFT JOIN users u ON u.id = a.user_id
		  ORDER BY a.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("listing audit log: %w", err)
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.At, &e.UserName, &e.Action, &e.Entity, &e.EntityID, &e.Summary); err != nil {
			return nil, fmt.Errorf("scanning audit entry: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
