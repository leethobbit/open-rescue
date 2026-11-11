package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Location is a room, an enclosure (usually inside a room) or an offsite place.
// Foster homes are people, not locations (M6).
type Location struct {
	ID         int64
	Name       string
	Kind       string // room, enclosure, offsite
	ParentID   int64  // 0 = top level
	ParentName string
	Capacity   *int
	Notes      string
	Active     bool
	ChildCount int
}

const locationCols = `l.id, l.name, l.kind, COALESCE(l.parent_id, 0), COALESCE(p.name, ''), l.capacity, l.notes, l.active,
	(SELECT count(*) FROM locations c WHERE c.parent_id = l.id AND c.active = 1)`

func scanLocation(row interface{ Scan(...any) error }) (Location, error) {
	var l Location
	var capacity sql.NullInt64
	var active int
	err := row.Scan(&l.ID, &l.Name, &l.Kind, &l.ParentID, &l.ParentName, &capacity, &l.Notes, &active, &l.ChildCount)
	l.Active = active == 1
	l.Capacity = intPtr(capacity)
	return l, err
}

// ListLocations returns locations ordered by name; archived ones only when asked.
func (s *Store) ListLocations(ctx context.Context, includeArchived bool) ([]Location, error) {
	q := `SELECT ` + locationCols + ` FROM locations l LEFT JOIN locations p ON p.id = l.parent_id`
	if !includeArchived {
		q += ` WHERE l.active = 1`
	}
	q += ` ORDER BY l.active DESC, l.name COLLATE NOCASE`
	rows, err := s.DB.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("listing locations: %w", err)
	}
	defer rows.Close()
	var out []Location
	for rows.Next() {
		l, err := scanLocation(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning location: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) LocationByID(ctx context.Context, id int64) (Location, error) {
	l, err := scanLocation(s.DB.QueryRowContext(ctx,
		`SELECT `+locationCols+` FROM locations l LEFT JOIN locations p ON p.id = l.parent_id WHERE l.id = ?`, id))
	if err != nil {
		return Location{}, fmt.Errorf("location %d: %w", id, notFound(err))
	}
	return l, nil
}

func (s *Store) CountLocations(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM locations WHERE active = 1`).Scan(&n)
	return n, err
}

func (s *Store) CreateLocation(ctx context.Context, q Querier, l Location, now time.Time) (int64, error) {
	ts := FormatTime(now)
	res, err := q.ExecContext(ctx,
		`INSERT INTO locations (name, kind, parent_id, capacity, notes, active, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, 1, ?, ?)`,
		strings.TrimSpace(l.Name), l.Kind, nullInt64(l.ParentID), nullInt(l.Capacity), strings.TrimSpace(l.Notes), ts, ts)
	if err != nil {
		return 0, fmt.Errorf("creating location: %w", err)
	}
	return res.LastInsertId()
}

func (s *Store) UpdateLocation(ctx context.Context, q Querier, l Location, now time.Time) error {
	_, err := q.ExecContext(ctx,
		`UPDATE locations SET name = ?, kind = ?, parent_id = ?, capacity = ?, notes = ?, active = ?, updated_at = ?
		  WHERE id = ?`,
		strings.TrimSpace(l.Name), l.Kind, nullInt64(l.ParentID), nullInt(l.Capacity), strings.TrimSpace(l.Notes),
		boolInt(l.Active), FormatTime(now), l.ID)
	if err != nil {
		return fmt.Errorf("updating location %d: %w", l.ID, err)
	}
	return nil
}
