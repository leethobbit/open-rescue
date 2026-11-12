package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Ledger kinds and payment methods.
var (
	LedgerKinds    = []string{"donation", "adoption_fee", "grant", "other_income", "expense"}
	PaymentMethods = []string{"cash", "check", "card", "online", "in_kind", "other"}
)

// LedgerEntry is one money record: income (donation, adoption fee, grant,
// other income) or an expense. In-kind gifts carry an estimated value.
type LedgerEntry struct {
	ID             int64
	Date           string // YYYY-MM-DD
	Kind           string
	AmountCents    int64
	CategoryID     int64
	CategoryName   string
	Method         string
	PersonID       int64
	PersonName     string
	Payee          string
	AnimalID       int64
	AnimalName     string
	InKind         string // description of donated items
	Reference      string // check or receipt number
	Note           string
	AcknowledgedAt string
	CreatedAt      string
}

// Income reports whether the entry is money in.
func (e LedgerEntry) Income() bool { return e.Kind != "expense" }

// Who is the person or payee the entry is with.
func (e LedgerEntry) Who() string {
	if e.PersonName != "" {
		return e.PersonName
	}
	return e.Payee
}

const ledgerCols = `l.id, l.entry_date, l.kind, l.amount_cents, COALESCE(l.category_id, 0), COALESCE(c.name, ''), l.method,
	COALESCE(l.person_id, 0), COALESCE(p.first_name, ''), COALESCE(p.last_name, ''), COALESCE(p.organization, ''),
	l.payee, COALESCE(l.animal_id, 0),
	CASE WHEN a.id IS NULL THEN '' WHEN a.name <> '' THEN a.name ELSE printf('A-%05d', a.id) END,
	l.in_kind_description, l.reference, l.note, COALESCE(l.acknowledged_at, ''), l.created_at`

const ledgerFrom = ` FROM ledger l LEFT JOIN categories c ON c.id = l.category_id LEFT JOIN people p ON p.id = l.person_id
	LEFT JOIN animals a ON a.id = l.animal_id`

func scanLedger(row interface{ Scan(...any) error }) (LedgerEntry, error) {
	var e LedgerEntry
	var p Person
	err := row.Scan(&e.ID, &e.Date, &e.Kind, &e.AmountCents, &e.CategoryID, &e.CategoryName, &e.Method, &e.PersonID,
		&p.FirstName, &p.LastName, &p.Organization, &e.Payee, &e.AnimalID, &e.AnimalName, &e.InKind, &e.Reference,
		&e.Note, &e.AcknowledgedAt, &e.CreatedAt)
	if e.PersonID != 0 {
		p.ID = e.PersonID
		e.PersonName = p.Name()
	}
	return e, err
}

// LedgerFilter narrows ListLedger. Dates are inclusive YYYY-MM-DD bounds.
type LedgerFilter struct {
	From, To  string
	Direction string // "in", "out" or ""
	PersonID  int64
	AnimalID  int64
	Limit     int
}

func (s *Store) ListLedger(ctx context.Context, f LedgerFilter) ([]LedgerEntry, error) {
	var where []string
	var args []any
	if f.From != "" {
		where, args = append(where, "l.entry_date >= ?"), append(args, f.From)
	}
	if f.To != "" {
		where, args = append(where, "l.entry_date <= ?"), append(args, f.To)
	}
	switch f.Direction {
	case "in":
		where = append(where, "l.kind <> 'expense'")
	case "out":
		where = append(where, "l.kind = 'expense'")
	}
	if f.PersonID != 0 {
		where, args = append(where, "l.person_id = ?"), append(args, f.PersonID)
	}
	if f.AnimalID != 0 {
		where, args = append(where, "l.animal_id = ?"), append(args, f.AnimalID)
	}
	q := `SELECT ` + ledgerCols + ledgerFrom
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	limit := f.Limit
	if limit <= 0 || limit > 2000 {
		limit = 1000
	}
	q += ` ORDER BY l.entry_date DESC, l.id DESC LIMIT ?`
	return s.queryLedger(ctx, q, append(args, limit)...)
}

func (s *Store) queryLedger(ctx context.Context, q string, args ...any) ([]LedgerEntry, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("listing ledger: %w", err)
	}
	defer rows.Close()
	var out []LedgerEntry
	for rows.Next() {
		e, err := scanLedger(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) LedgerByID(ctx context.Context, id int64) (LedgerEntry, error) {
	e, err := scanLedger(s.DB.QueryRowContext(ctx, `SELECT `+ledgerCols+ledgerFrom+` WHERE l.id = ?`, id))
	if err != nil {
		return e, fmt.Errorf("ledger entry %d: %w", id, notFound(err))
	}
	return e, nil
}

func ledgerValues(e LedgerEntry) []any {
	return []any{e.Date, e.Kind, e.AmountCents, nullInt64(e.CategoryID), e.Method, nullInt64(e.PersonID),
		strings.TrimSpace(e.Payee), nullInt64(e.AnimalID), strings.TrimSpace(e.InKind), strings.TrimSpace(e.Reference),
		strings.TrimSpace(e.Note)}
}

func (s *Store) CreateLedger(ctx context.Context, q Querier, e LedgerEntry, userID int64, now time.Time) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO ledger (entry_date, kind, amount_cents, category_id, method, person_id,
		payee, animal_id, in_kind_description, reference, note, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		append(ledgerValues(e), nullInt64(userID), FormatTime(now), FormatTime(now))...)
	if err != nil {
		return 0, fmt.Errorf("recording money: %w", err)
	}
	return res.LastInsertId()
}

func (s *Store) UpdateLedger(ctx context.Context, q Querier, e LedgerEntry, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE ledger SET entry_date = ?, kind = ?, amount_cents = ?, category_id = ?, method = ?,
		person_id = ?, payee = ?, animal_id = ?, in_kind_description = ?, reference = ?, note = ?, updated_at = ?
		WHERE id = ?`, append(ledgerValues(e), FormatTime(now), e.ID)...)
	if err != nil {
		return fmt.Errorf("updating money: %w", err)
	}
	return nil
}

func (s *Store) DeleteLedger(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM ledger WHERE id = ?`, id)
	return err
}

// SetAcknowledged records that a thank-you letter was sent (nil clears it).
func (s *Store) SetAcknowledged(ctx context.Context, q Querier, id int64, at *time.Time) error {
	var v any
	if at != nil {
		v = FormatTime(*at)
	}
	_, err := q.ExecContext(ctx, `UPDATE ledger SET acknowledged_at = ? WHERE id = ?`, v, id)
	return err
}

// Totals is money in and out over a period.
type Totals struct {
	In, Out int64
	InKind  int64 // estimated value of in-kind gifts, included in In
}

func (t Totals) Net() int64 { return t.In - t.Out }

// LedgerTotals sums entries dated in [from, to] (inclusive YYYY-MM-DD).
func (s *Store) LedgerTotals(ctx context.Context, from, to string) (Totals, error) {
	var t Totals
	err := s.DB.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN kind <> 'expense' THEN amount_cents END), 0),
		COALESCE(SUM(CASE WHEN kind = 'expense' THEN amount_cents END), 0),
		COALESCE(SUM(CASE WHEN kind <> 'expense' AND method = 'in_kind' THEN amount_cents END), 0)
		FROM ledger WHERE entry_date >= ? AND entry_date <= ?`, from, to).Scan(&t.In, &t.Out, &t.InKind)
	return t, err
}

// LettersDue lists donations of at least minCents dated on or after since
// whose thank-you letter hasn't been marked sent, oldest first.
func (s *Store) LettersDue(ctx context.Context, since string, minCents int64) ([]LedgerEntry, error) {
	return s.queryLedger(ctx, `SELECT `+ledgerCols+ledgerFrom+` WHERE l.kind = 'donation' AND l.acknowledged_at IS NULL
		AND l.amount_cents >= ? AND l.entry_date >= ? ORDER BY l.entry_date, l.id LIMIT 100`, minCents, since)
}

// Giving totals one person's donations and grants.
type Giving struct {
	AllCents, YearCents int64
	Count               int
}

// PersonGiving totals a person's donations (all time, and since yearFrom).
func (s *Store) PersonGiving(ctx context.Context, personID int64, yearFrom string) (Giving, error) {
	var g Giving
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount_cents), 0),
		COALESCE(SUM(CASE WHEN entry_date >= ? THEN amount_cents END), 0), COUNT(*)
		FROM ledger WHERE person_id = ? AND kind IN ('donation', 'grant')`, yearFrom, personID).Scan(&g.AllCents, &g.YearCents, &g.Count)
	return g, err
}

func (s *Store) CountLedger(ctx context.Context, kind string) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ledger WHERE kind = ?`, kind).Scan(&n)
	return n, err
}

// --- categories ---

type Category struct {
	ID       int64
	Name     string
	Position int
	Active   bool
}

func (s *Store) Categories(ctx context.Context, includeInactive bool) ([]Category, error) {
	q := `SELECT id, name, position, active FROM categories`
	if !includeInactive {
		q += ` WHERE active = 1`
	}
	rows, err := s.DB.QueryContext(ctx, q+` ORDER BY position, name COLLATE NOCASE`)
	if err != nil {
		return nil, fmt.Errorf("listing categories: %w", err)
	}
	defer rows.Close()
	var out []Category
	for rows.Next() {
		var c Category
		var active int
		if err := rows.Scan(&c.ID, &c.Name, &c.Position, &active); err != nil {
			return nil, err
		}
		c.Active = active == 1
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) CategoryByID(ctx context.Context, id int64) (Category, error) {
	var c Category
	var active int
	err := s.DB.QueryRowContext(ctx, `SELECT id, name, position, active FROM categories WHERE id = ?`, id).
		Scan(&c.ID, &c.Name, &c.Position, &active)
	c.Active = active == 1
	if err != nil {
		return c, fmt.Errorf("category %d: %w", id, notFound(err))
	}
	return c, nil
}

// CreateCategory adds a category at the end of the list.
func (s *Store) CreateCategory(ctx context.Context, q Querier, name string) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO categories (name, position)
		VALUES (?, COALESCE((SELECT MAX(position) FROM categories), 0) + 1)`, strings.TrimSpace(name))
	if err != nil {
		return 0, fmt.Errorf("adding category: %w", err)
	}
	return res.LastInsertId()
}

func (s *Store) UpdateCategory(ctx context.Context, q Querier, c Category) error {
	_, err := q.ExecContext(ctx, `UPDATE categories SET name = ?, active = ? WHERE id = ?`,
		strings.TrimSpace(c.Name), boolInt(c.Active), c.ID)
	return err
}

// CategoryNameTaken reports whether another category already uses name.
func (s *Store) CategoryNameTaken(ctx context.Context, name string, exceptID int64) (bool, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM categories WHERE name = ? COLLATE NOCASE AND id <> ?`,
		strings.TrimSpace(name), exceptID).Scan(&id)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}
