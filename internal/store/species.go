package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Species is one kind of animal the rescue may care for, usually synced from
// the library (LibraryKey != "") and optionally customized by the rescue.
type Species struct {
	ID             int64
	LibraryKey     string
	Customized     bool
	CommonName     string
	ScientificName string
	Group          string
	VariantKind    string
	Diet           string
	FoodItems      []string
	FeedJuvDays    int
	FeedAdultDays  int
	TempHotC       *float64
	TempCoolC      *float64
	HumidityMin    *int
	HumidityMax    *int
	UVB            string
	MinEnclosure   string
	AdultSize      string
	Lifespan       string
	Skill          int
	Venomous       bool
	PermitNote     string
	Brumates       bool
	CareNotes      string
	BaseFeeCents   *int64
	CommonInRescue bool
	Reviewed       bool
	Active         bool
	TraitCount     int // active traits; filled by list queries
	TraitTotal     int // all traits, including hidden
}

// IsLibrary reports whether this species came from the shipped library.
func (s Species) IsLibrary() bool { return s.LibraryKey != "" }

const speciesCols = `s.id, COALESCE(s.library_key, ''), s.customized, s.common_name, s.scientific_name, s.grp,
	s.variant_kind, s.diet, s.food_items, s.feed_interval_juv_days, s.feed_interval_adult_days,
	s.temp_hot_c, s.temp_cool_c, s.humidity_min, s.humidity_max, s.uvb, s.min_enclosure, s.adult_size,
	s.lifespan, s.skill, s.venomous, s.permit_note, s.brumates, s.care_notes, s.base_fee_cents,
	s.common_in_rescue, s.reviewed, s.active,
	(SELECT count(*) FROM traits t WHERE t.species_id = s.id AND t.active = 1),
	(SELECT count(*) FROM traits t WHERE t.species_id = s.id)`

func scanSpecies(row interface{ Scan(...any) error }) (Species, error) {
	var s Species
	var custom, venom, brum, common, reviewed, active int
	var food string
	var hot, cool sql.NullFloat64
	var hmin, hmax sql.NullInt64
	var fee sql.NullInt64
	err := row.Scan(&s.ID, &s.LibraryKey, &custom, &s.CommonName, &s.ScientificName, &s.Group,
		&s.VariantKind, &s.Diet, &food, &s.FeedJuvDays, &s.FeedAdultDays,
		&hot, &cool, &hmin, &hmax, &s.UVB, &s.MinEnclosure, &s.AdultSize,
		&s.Lifespan, &s.Skill, &venom, &s.PermitNote, &brum, &s.CareNotes, &fee,
		&common, &reviewed, &active, &s.TraitCount, &s.TraitTotal)
	if err != nil {
		return s, err
	}
	s.Customized, s.Venomous, s.Brumates = custom == 1, venom == 1, brum == 1
	s.CommonInRescue, s.Reviewed, s.Active = common == 1, reviewed == 1, active == 1
	s.FoodItems = splitLines(food)
	s.TempHotC, s.TempCoolC = floatPtr(hot), floatPtr(cool)
	s.HumidityMin, s.HumidityMax = intPtr(hmin), intPtr(hmax)
	if fee.Valid {
		v := fee.Int64
		s.BaseFeeCents = &v
	}
	return s, nil
}

// SpeciesFilter narrows ListSpecies.
type SpeciesFilter struct {
	ActiveOnly bool
	Query      string // matches common or scientific name
}

// ListSpecies returns species ordered by group then name.
func (s *Store) ListSpecies(ctx context.Context, f SpeciesFilter) ([]Species, error) {
	var where []string
	var args []any
	if f.ActiveOnly {
		where = append(where, "s.active = 1")
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		where = append(where, `(s.common_name LIKE ? ESCAPE '\' OR s.scientific_name LIKE ? ESCAPE '\')`)
		like := "%" + escapeLike(q) + "%"
		args = append(args, like, like)
	}
	query := `SELECT ` + speciesCols + ` FROM species s`
	if len(where) > 0 {
		query += ` WHERE ` + strings.Join(where, " AND ")
	}
	query += ` ORDER BY CASE s.grp WHEN 'reptile' THEN 1 WHEN 'amphibian' THEN 2 WHEN 'mammal' THEN 3
		WHEN 'bird' THEN 4 WHEN 'fish' THEN 5 ELSE 6 END, s.common_name COLLATE NOCASE`
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing species: %w", err)
	}
	defer rows.Close()
	var out []Species
	for rows.Next() {
		sp, err := scanSpecies(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning species: %w", err)
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

func (s *Store) SpeciesByID(ctx context.Context, id int64) (Species, error) {
	sp, err := scanSpecies(s.DB.QueryRowContext(ctx, `SELECT `+speciesCols+` FROM species s WHERE s.id = ?`, id))
	if err != nil {
		return Species{}, fmt.Errorf("species %d: %w", id, notFound(err))
	}
	return sp, nil
}

func (s *Store) CountActiveSpecies(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM species WHERE active = 1`).Scan(&n)
	return n, err
}

// speciesValues lists the editable columns in a fixed order for INSERT/UPDATE.
func speciesValues(sp Species) []any {
	return []any{
		strings.TrimSpace(sp.CommonName), strings.TrimSpace(sp.ScientificName), sp.Group, sp.VariantKind, sp.Diet,
		strings.Join(sp.FoodItems, "\n"), sp.FeedJuvDays, sp.FeedAdultDays,
		nullFloat(sp.TempHotC), nullFloat(sp.TempCoolC), nullInt(sp.HumidityMin), nullInt(sp.HumidityMax),
		sp.UVB, sp.MinEnclosure, sp.AdultSize, sp.Lifespan, sp.Skill, boolInt(sp.Venomous), sp.PermitNote,
		boolInt(sp.Brumates), sp.CareNotes,
	}
}

const speciesEditCols = `common_name, scientific_name, grp, variant_kind, diet, food_items,
	feed_interval_juv_days, feed_interval_adult_days, temp_hot_c, temp_cool_c, humidity_min, humidity_max,
	uvb, min_enclosure, adult_size, lifespan, skill, venomous, permit_note, brumates, care_notes`

// CreateSpecies adds a custom (non-library) species, already in use.
func (s *Store) CreateSpecies(ctx context.Context, q Querier, sp Species, now time.Time) (int64, error) {
	ts := FormatTime(now)
	args := append(speciesValues(sp), nullInt64Ptr(sp.BaseFeeCents), ts, ts)
	res, err := q.ExecContext(ctx, `INSERT INTO species (`+speciesEditCols+`, base_fee_cents, active, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`, args...)
	if err != nil {
		return 0, fmt.Errorf("creating species: %w", err)
	}
	return res.LastInsertId()
}

// UpdateSpecies saves the rescue's edits. Library species become "customized",
// so library syncs no longer overwrite them.
func (s *Store) UpdateSpecies(ctx context.Context, q Querier, sp Species, now time.Time) error {
	args := append(speciesValues(sp), nullInt64Ptr(sp.BaseFeeCents), FormatTime(now), sp.ID)
	_, err := q.ExecContext(ctx, `UPDATE species SET `+speciesEditColsList()+`,
		base_fee_cents = ?, updated_at = ?, customized = CASE WHEN library_key IS NULL THEN 0 ELSE 1 END
		WHERE id = ?`, args...)
	if err != nil {
		return fmt.Errorf("updating species %d: %w", sp.ID, err)
	}
	return nil
}

// SetSpeciesInUse marks exactly the given species as used by the rescue;
// every other species is hidden from pickers (existing animals keep theirs).
func (s *Store) SetSpeciesInUse(ctx context.Context, q Querier, ids []int64, now time.Time) error {
	if _, err := q.ExecContext(ctx, `UPDATE species SET active = 0, updated_at = ? WHERE active = 1`, FormatTime(now)); err != nil {
		return fmt.Errorf("clearing species in use: %w", err)
	}
	for _, id := range ids {
		if _, err := q.ExecContext(ctx, `UPDATE species SET active = 1, updated_at = ? WHERE id = ?`, FormatTime(now), id); err != nil {
			return fmt.Errorf("setting species %d in use: %w", id, err)
		}
	}
	return nil
}

// SetSpeciesActive turns one species on or off.
func (s *Store) SetSpeciesActive(ctx context.Context, q Querier, id int64, active bool, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE species SET active = ?, updated_at = ? WHERE id = ?`, boolInt(active), FormatTime(now), id)
	if err != nil {
		return fmt.Errorf("setting species %d active: %w", id, err)
	}
	return nil
}

// RecurringCare is a default recurring care item (vaccine, fecal test, nail trim).
type RecurringCare struct {
	Name         string
	IntervalDays int
}

func (s *Store) SpeciesRecurring(ctx context.Context, speciesID int64) ([]RecurringCare, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT name, interval_days FROM species_recurring WHERE species_id = ? ORDER BY position, id`, speciesID)
	if err != nil {
		return nil, fmt.Errorf("listing recurring care: %w", err)
	}
	defer rows.Close()
	var out []RecurringCare
	for rows.Next() {
		var r RecurringCare
		if err := rows.Scan(&r.Name, &r.IntervalDays); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ReplaceSpeciesRecurring(ctx context.Context, q Querier, speciesID int64, items []RecurringCare) error {
	if _, err := q.ExecContext(ctx, `DELETE FROM species_recurring WHERE species_id = ?`, speciesID); err != nil {
		return fmt.Errorf("clearing recurring care: %w", err)
	}
	for i, r := range items {
		if _, err := q.ExecContext(ctx,
			`INSERT INTO species_recurring (species_id, position, name, interval_days) VALUES (?, ?, ?, ?)`,
			speciesID, i, r.Name, r.IntervalDays); err != nil {
			return fmt.Errorf("adding recurring care: %w", err)
		}
	}
	return nil
}

// --- small helpers for nullable columns ---

func splitLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func floatPtr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}

func intPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	i := int(v.Int64)
	return &i
}

func nullFloat(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullInt64Ptr(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
