package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// CalendarKinds lists the kinds of calendar item.
var CalendarKinds = []string{"shift", "event", "vet", "meeting"}

// CalendarItem is one shift, event, vet appointment or meeting.
type CalendarItem struct {
	ID          int64
	Kind        string
	Title       string
	StartsAt    time.Time
	EndsAt      time.Time
	Place       string
	Notes       string
	Needed      int // people needed (shifts); 0 = no target
	AnimalID    int64
	AnimalName  string
	SeriesID    int64
	SeriesDays  int    // weekday bitmask of the weekly repeat
	SeriesUntil string // last date of the weekly repeat
	Assigned    int    // people assigned
	Unmarked    int    // assigned people whose attendance isn't marked yet
	// Filled only by PersonShifts.
	Attended *bool
	Minutes  *int
}

// Short is how many more people the item needs.
func (c CalendarItem) Short() int {
	if c.Needed > c.Assigned {
		return c.Needed - c.Assigned
	}
	return 0
}

// Duration is the item's length.
func (c CalendarItem) Duration() time.Duration { return c.EndsAt.Sub(c.StartsAt) }

const itemCols = `c.id, c.kind, c.title, c.starts_at, c.ends_at, c.place, c.notes, c.needed, COALESCE(c.animal_id, 0),
	CASE WHEN a.id IS NULL THEN '' WHEN a.name <> '' THEN a.name ELSE printf('A-%05d', a.id) END,
	COALESCE(c.series_id, 0), COALESCE(cs.weekdays, 0), COALESCE(cs.until_date, ''),
	(SELECT COUNT(*) FROM assignments x WHERE x.item_id = c.id),
	(SELECT COUNT(*) FROM assignments x WHERE x.item_id = c.id AND x.attended IS NULL)`

const itemFrom = ` FROM calendar_items c LEFT JOIN animals a ON a.id = c.animal_id
	LEFT JOIN calendar_series cs ON cs.id = c.series_id`

func scanItem(row interface{ Scan(...any) error }, extra ...any) (CalendarItem, error) {
	var c CalendarItem
	var start, end string
	dest := append([]any{&c.ID, &c.Kind, &c.Title, &start, &end, &c.Place, &c.Notes, &c.Needed, &c.AnimalID,
		&c.AnimalName, &c.SeriesID, &c.SeriesDays, &c.SeriesUntil, &c.Assigned, &c.Unmarked}, extra...)
	if err := row.Scan(dest...); err != nil {
		return c, err
	}
	var err error
	if c.StartsAt, err = ParseTime(start); err != nil {
		return c, err
	}
	c.EndsAt, err = ParseTime(end)
	return c, err
}

func (s *Store) queryItems(ctx context.Context, q Querier, query string, args ...any) ([]CalendarItem, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing calendar: %w", err)
	}
	defer rows.Close()
	var out []CalendarItem
	for rows.Next() {
		c, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListCalendar lists items starting in [from, to), optionally of one kind.
func (s *Store) ListCalendar(ctx context.Context, from, to time.Time, kind string) ([]CalendarItem, error) {
	q := `SELECT ` + itemCols + itemFrom + ` WHERE c.starts_at >= ? AND c.starts_at < ?`
	args := []any{FormatTime(from), FormatTime(to)}
	if kind != "" {
		q, args = q+` AND c.kind = ?`, append(args, kind)
	}
	return s.queryItems(ctx, s.DB, q+` ORDER BY c.starts_at, c.id`, args...)
}

// AnimalCalendar lists an animal's items from a time on.
func (s *Store) AnimalCalendar(ctx context.Context, animalID int64, from time.Time) ([]CalendarItem, error) {
	return s.queryItems(ctx, s.DB, `SELECT `+itemCols+itemFrom+` WHERE c.animal_id = ? AND c.starts_at >= ?
		ORDER BY c.starts_at LIMIT 10`, animalID, FormatTime(from))
}

// AwaitingAttendance lists items that ended in [since, now] with people
// whose attendance hasn't been marked.
func (s *Store) AwaitingAttendance(ctx context.Context, since, now time.Time) ([]CalendarItem, error) {
	return s.queryItems(ctx, s.DB, `SELECT `+itemCols+itemFrom+` WHERE c.ends_at >= ? AND c.ends_at <= ?
		AND EXISTS (SELECT 1 FROM assignments x WHERE x.item_id = c.id AND x.attended IS NULL)
		ORDER BY c.starts_at`, FormatTime(since), FormatTime(now))
}

func (s *Store) CalendarItemByID(ctx context.Context, id int64) (CalendarItem, error) {
	c, err := scanItem(s.DB.QueryRowContext(ctx, `SELECT `+itemCols+itemFrom+` WHERE c.id = ?`, id))
	if err != nil {
		return c, fmt.Errorf("calendar item %d: %w", id, notFound(err))
	}
	return c, nil
}

// SeriesFrom lists a series' items starting at or after from, in order.
func (s *Store) SeriesFrom(ctx context.Context, q Querier, seriesID int64, from time.Time) ([]CalendarItem, error) {
	return s.queryItems(ctx, q, `SELECT `+itemCols+itemFrom+` WHERE c.series_id = ? AND c.starts_at >= ?
		ORDER BY c.starts_at`, seriesID, FormatTime(from))
}

func (s *Store) CountCalendarItems(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM calendar_items`).Scan(&n)
	return n, err
}

// CreateSeries records a weekly repeat; its items are created separately.
func (s *Store) CreateSeries(ctx context.Context, q Querier, weekdays int, until string, userID int64, now time.Time) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO calendar_series (weekdays, until_date, created_by, created_at) VALUES (?, ?, ?, ?)`,
		weekdays, until, nullInt64(userID), FormatTime(now))
	if err != nil {
		return 0, fmt.Errorf("creating series: %w", err)
	}
	return res.LastInsertId()
}

func (s *Store) CreateCalendarItem(ctx context.Context, q Querier, c CalendarItem, userID int64, now time.Time) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO calendar_items (kind, title, starts_at, ends_at, place, notes, needed,
		animal_id, series_id, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.Kind, strings.TrimSpace(c.Title), FormatTime(c.StartsAt), FormatTime(c.EndsAt), strings.TrimSpace(c.Place),
		strings.TrimSpace(c.Notes), c.Needed, nullInt64(c.AnimalID), nullInt64(c.SeriesID), nullInt64(userID),
		FormatTime(now), FormatTime(now))
	if err != nil {
		return 0, fmt.Errorf("creating calendar item: %w", err)
	}
	return res.LastInsertId()
}

// UpdateCalendarItem saves an item's details (not its series).
func (s *Store) UpdateCalendarItem(ctx context.Context, q Querier, c CalendarItem, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE calendar_items SET kind = ?, title = ?, starts_at = ?, ends_at = ?, place = ?,
		notes = ?, needed = ?, animal_id = ?, updated_at = ? WHERE id = ?`,
		c.Kind, strings.TrimSpace(c.Title), FormatTime(c.StartsAt), FormatTime(c.EndsAt), strings.TrimSpace(c.Place),
		strings.TrimSpace(c.Notes), c.Needed, nullInt64(c.AnimalID), FormatTime(now), c.ID)
	if err != nil {
		return fmt.Errorf("updating calendar item: %w", err)
	}
	return nil
}

// DeleteCalendarItem removes an item and its assignments, including any
// attendance already recorded for it.
func (s *Store) DeleteCalendarItem(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM calendar_items WHERE id = ?`, id)
	return err
}

// --- assignments ---

// Assignment is a person on a calendar item.
type Assignment struct {
	ItemID   int64
	Person   Person // ID and name fields only
	Attended *bool
	Minutes  *int
}

func (s *Store) Assignments(ctx context.Context, itemID int64) ([]Assignment, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT x.item_id, p.id, p.first_name, p.last_name, p.organization, p.phone,
		x.attended, x.minutes FROM assignments x JOIN people p ON p.id = x.person_id WHERE x.item_id = ?
		ORDER BY p.first_name COLLATE NOCASE, p.last_name COLLATE NOCASE`, itemID)
	if err != nil {
		return nil, fmt.Errorf("listing assignments: %w", err)
	}
	defer rows.Close()
	var out []Assignment
	for rows.Next() {
		var a Assignment
		var att, min sql.NullInt64
		if err := rows.Scan(&a.ItemID, &a.Person.ID, &a.Person.FirstName, &a.Person.LastName, &a.Person.Organization,
			&a.Person.Phone, &att, &min); err != nil {
			return nil, err
		}
		a.Attended, a.Minutes = boolPtr(att), intPtr(min)
		out = append(out, a)
	}
	return out, rows.Err()
}

func boolPtr(v sql.NullInt64) *bool {
	if !v.Valid {
		return nil
	}
	b := v.Int64 == 1
	return &b
}

// Assign puts a person on an item; it reports false if they already were.
func (s *Store) Assign(ctx context.Context, q Querier, itemID, personID int64) (bool, error) {
	res, err := q.ExecContext(ctx, `INSERT OR IGNORE INTO assignments (item_id, person_id) VALUES (?, ?)`, itemID, personID)
	if err != nil {
		return false, fmt.Errorf("assigning: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Unassign takes a person off an item; it reports false if they weren't on it,
// or if they are marked as having come (recorded hours are never removed this way).
func (s *Store) Unassign(ctx context.Context, q Querier, itemID, personID int64) (bool, error) {
	res, err := q.ExecContext(ctx, `DELETE FROM assignments WHERE item_id = ? AND person_id = ?
		AND COALESCE(attended, 0) = 0`, itemID, personID)
	if err != nil {
		return false, fmt.Errorf("unassigning: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetAttendance records whether a person came (nil clears it) and the minutes credited.
func (s *Store) SetAttendance(ctx context.Context, q Querier, itemID, personID int64, attended *bool, minutes *int,
	userID int64, now time.Time) error {
	var att, min any
	if attended != nil {
		att = boolInt(*attended)
	}
	if minutes != nil {
		min = *minutes
	}
	marked := any(FormatTime(now))
	if attended == nil {
		marked = nil
	}
	res, err := q.ExecContext(ctx, `UPDATE assignments SET attended = ?, minutes = ?, marked_by = ?, marked_at = ?
		WHERE item_id = ? AND person_id = ?`, att, min, nullInt64(userID), marked, itemID, personID)
	if err != nil {
		return fmt.Errorf("marking attendance: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PersonShifts lists a person's items starting in [from, to), soonest first,
// or latest first when newestFirst.
func (s *Store) PersonShifts(ctx context.Context, personID int64, from, to time.Time, newestFirst bool, limit int) ([]CalendarItem, error) {
	order := "ASC"
	if newestFirst {
		order = "DESC"
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+itemCols+`, me.attended, me.minutes`+itemFrom+`
		JOIN assignments me ON me.item_id = c.id AND me.person_id = ?
		WHERE c.starts_at >= ? AND c.starts_at < ? ORDER BY c.starts_at `+order+` LIMIT ?`,
		personID, FormatTime(from), FormatTime(to), limit)
	if err != nil {
		return nil, fmt.Errorf("person's shifts: %w", err)
	}
	defer rows.Close()
	var out []CalendarItem
	for rows.Next() {
		var att, min sql.NullInt64
		c, err := scanItem(rows, &att, &min)
		if err != nil {
			return nil, err
		}
		c.Attended, c.Minutes = boolPtr(att), intPtr(min)
		out = append(out, c)
	}
	return out, rows.Err()
}

// Hours is time credited to one person.
type Hours struct {
	PersonID int64
	Name     string
	Minutes  int
	Shifts   int
}

// HoursByPerson totals attended time for items starting in [from, to), most hours first.
func (s *Store) HoursByPerson(ctx context.Context, from, to time.Time) ([]Hours, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT p.id, p.first_name, p.last_name, p.organization,
		COALESCE(SUM(x.minutes), 0), COUNT(*)
		FROM assignments x JOIN calendar_items c ON c.id = x.item_id JOIN people p ON p.id = x.person_id
		WHERE x.attended = 1 AND c.starts_at >= ? AND c.starts_at < ?
		GROUP BY p.id ORDER BY 5 DESC, p.first_name COLLATE NOCASE`, FormatTime(from), FormatTime(to))
	if err != nil {
		return nil, fmt.Errorf("volunteer hours: %w", err)
	}
	defer rows.Close()
	var out []Hours
	for rows.Next() {
		var h Hours
		var p Person
		if err := rows.Scan(&p.ID, &p.FirstName, &p.LastName, &p.Organization, &h.Minutes, &h.Shifts); err != nil {
			return nil, err
		}
		h.PersonID, h.Name = p.ID, p.Name()
		out = append(out, h)
	}
	return out, rows.Err()
}

// PersonHours totals one person's attended time for items starting in [from, to).
func (s *Store) PersonHours(ctx context.Context, personID int64, from, to time.Time) (Hours, error) {
	h := Hours{PersonID: personID}
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(x.minutes), 0), COUNT(*) FROM assignments x
		JOIN calendar_items c ON c.id = x.item_id WHERE x.person_id = ? AND x.attended = 1
		AND c.starts_at >= ? AND c.starts_at < ?`, personID, FormatTime(from), FormatTime(to)).Scan(&h.Minutes, &h.Shifts)
	return h, err
}

// PersonIDForUser returns the person linked to a login, or 0.
func (s *Store) PersonIDForUser(ctx context.Context, userID int64) (int64, error) {
	var id sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT person_id FROM users WHERE id = ?`, userID).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("user %d: %w", userID, notFound(err))
	}
	return id.Int64, nil
}
