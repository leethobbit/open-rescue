package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Trait is a morph gene, locality or breed belonging to one species.
type Trait struct {
	ID            int64
	SpeciesID     int64
	LibraryKey    string
	Customized    bool
	Kind          string // gene, locality, breed
	Name          string
	Inheritance   string // genes only
	Aliases       string
	FeeAddonCents *int64
	Active        bool
}

const traitCols = `id, species_id, COALESCE(library_key, ''), customized, kind, name, COALESCE(inheritance, ''),
	aliases, fee_addon_cents, active`

func scanTrait(row interface{ Scan(...any) error }) (Trait, error) {
	var t Trait
	var custom, active int
	var fee sql.NullInt64
	err := row.Scan(&t.ID, &t.SpeciesID, &t.LibraryKey, &custom, &t.Kind, &t.Name, &t.Inheritance,
		&t.Aliases, &fee, &active)
	t.Customized, t.Active = custom == 1, active == 1
	if fee.Valid {
		v := fee.Int64
		t.FeeAddonCents = &v
	}
	return t, err
}

// TraitsForSpecies lists a species' traits by name; hidden ones only when asked.
func (s *Store) TraitsForSpecies(ctx context.Context, speciesID int64, includeHidden bool) ([]Trait, error) {
	q := `SELECT ` + traitCols + ` FROM traits WHERE species_id = ?`
	if !includeHidden {
		q += ` AND active = 1`
	}
	q += ` ORDER BY active DESC, name COLLATE NOCASE`
	rows, err := s.DB.QueryContext(ctx, q, speciesID)
	if err != nil {
		return nil, fmt.Errorf("listing traits: %w", err)
	}
	defer rows.Close()
	var out []Trait
	for rows.Next() {
		t, err := scanTrait(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning trait: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) TraitByID(ctx context.Context, id int64) (Trait, error) {
	t, err := scanTrait(s.DB.QueryRowContext(ctx, `SELECT `+traitCols+` FROM traits WHERE id = ?`, id))
	if err != nil {
		return Trait{}, fmt.Errorf("trait %d: %w", id, notFound(err))
	}
	return t, nil
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// CreateTrait adds a rescue-defined trait (no library key).
func (s *Store) CreateTrait(ctx context.Context, q Querier, t Trait, now time.Time) (int64, error) {
	ts := FormatTime(now)
	res, err := q.ExecContext(ctx,
		`INSERT INTO traits (species_id, kind, name, inheritance, aliases, fee_addon_cents, active, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?)`,
		t.SpeciesID, t.Kind, strings.TrimSpace(t.Name), nullString(t.Inheritance), strings.TrimSpace(t.Aliases),
		nullInt64Ptr(t.FeeAddonCents), ts, ts)
	if err != nil {
		return 0, fmt.Errorf("creating trait: %w", err)
	}
	return res.LastInsertId()
}

// UpdateTrait saves edits; library traits become customized so syncs leave them alone.
func (s *Store) UpdateTrait(ctx context.Context, q Querier, t Trait, now time.Time) error {
	_, err := q.ExecContext(ctx,
		`UPDATE traits SET name = ?, inheritance = ?, aliases = ?, fee_addon_cents = ?, active = ?, updated_at = ?,
		        customized = CASE WHEN library_key IS NULL THEN 0 ELSE 1 END
		  WHERE id = ?`,
		strings.TrimSpace(t.Name), nullString(t.Inheritance), strings.TrimSpace(t.Aliases),
		nullInt64Ptr(t.FeeAddonCents), boolInt(t.Active), FormatTime(now), t.ID)
	if err != nil {
		return fmt.Errorf("updating trait %d: %w", t.ID, err)
	}
	return nil
}
