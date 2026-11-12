package store

import (
	"context"
	"fmt"
	"time"
)

// Report rows are deliberately flat: the reports package aggregates them in
// Go, which keeps the SQL simple and the rules testable. A rescue's whole
// history is a few thousand rows.

// ReportAnimal is one animal's stay at the rescue.
type ReportAnimal struct {
	ID          int64
	Name        string
	SpeciesName string
	Group       string
	IntakeDate  string
	Status      string
	OutcomeDate string // "" while in care
}

func (s *Store) ReportAnimals(ctx context.Context) ([]ReportAnimal, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT a.id, CASE WHEN a.name <> '' THEN a.name ELSE printf('A-%05d', a.id) END,
		s.common_name, s.grp, a.intake_date, a.status, COALESCE(a.outcome_date, '')
		FROM animals a JOIN species s ON s.id = a.species_id ORDER BY a.intake_date, a.id`)
	if err != nil {
		return nil, fmt.Errorf("report animals: %w", err)
	}
	defer rows.Close()
	var out []ReportAnimal
	for rows.Next() {
		var r ReportAnimal
		if err := rows.Scan(&r.ID, &r.Name, &r.SpeciesName, &r.Group, &r.IntakeDate, &r.Status, &r.OutcomeDate); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LedgerBetween lists every entry dated in [from, to] (inclusive), oldest
// first, with no row cap. Empty bounds are open.
func (s *Store) LedgerBetween(ctx context.Context, from, to string) ([]LedgerEntry, error) {
	if from == "" {
		from = "0000-01-01"
	}
	if to == "" {
		to = "9999-12-31"
	}
	return s.queryLedger(ctx, `SELECT `+ledgerCols+ledgerFrom+` WHERE l.entry_date >= ? AND l.entry_date <= ?
		ORDER BY l.entry_date, l.id`, from, to)
}

// AttendedShift is one person's credited time on one item.
type AttendedShift struct {
	PersonID int64
	Name     string
	StartsAt time.Time
	Minutes  int
}

// AttendedBetween lists attended assignments on items starting in [from, to).
func (s *Store) AttendedBetween(ctx context.Context, from, to time.Time) ([]AttendedShift, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT p.id, p.first_name, p.last_name, p.organization, c.starts_at,
		COALESCE(x.minutes, 0) FROM assignments x JOIN calendar_items c ON c.id = x.item_id JOIN people p ON p.id = x.person_id
		WHERE x.attended = 1 AND c.starts_at >= ? AND c.starts_at < ? ORDER BY c.starts_at`, FormatTime(from), FormatTime(to))
	if err != nil {
		return nil, fmt.Errorf("report hours: %w", err)
	}
	defer rows.Close()
	var out []AttendedShift
	for rows.Next() {
		var a AttendedShift
		var p Person
		var start string
		if err := rows.Scan(&p.ID, &p.FirstName, &p.LastName, &p.Organization, &start, &a.Minutes); err != nil {
			return nil, err
		}
		if a.StartsAt, err = ParseTime(start); err != nil {
			return nil, err
		}
		a.PersonID, a.Name = p.ID, p.Name()
		out = append(out, a)
	}
	return out, rows.Err()
}
