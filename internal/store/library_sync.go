package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/leethobbit/open-rescue/internal/library"
)

// KeyLibraryHash records which library version was last synced.
const KeyLibraryHash = "library_hash"

// SyncLibrary applies the embedded species library when its hash changed.
// It inserts new species (hidden until the rescue turns them on) and traits,
// and refreshes library rows the rescue has not customized. It never deletes.
// It reports whether a sync ran.
func (s *Store) SyncLibrary(ctx context.Context, lib []library.Species, hash string, now time.Time) (bool, error) {
	var current string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, KeyLibraryHash).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("reading library hash: %w", err)
	}
	if current == hash {
		return false, nil
	}
	err = s.InTx(ctx, func(tx *sql.Tx) error {
		for _, sp := range lib {
			if err := s.ApplyLibrarySpecies(ctx, tx, sp, now, false); err != nil {
				return fmt.Errorf("library species %s: %w", sp.Key, err)
			}
		}
		if err := s.SetSetting(ctx, tx, KeyLibraryHash, hash); err != nil {
			return err
		}
		return s.Audit(ctx, tx, now, 0, ActionUpdate, "library", 0,
			fmt.Sprintf("Species library updated (%d species)", len(lib)))
	})
	return err == nil, err
}

// ApplyLibrarySpecies upserts one library species and its traits. With force,
// a customized species is overwritten and un-marked (used by "revert to library").
func (s *Store) ApplyLibrarySpecies(ctx context.Context, q Querier, sp library.Species, now time.Time, force bool) error {
	ts := FormatTime(now)
	var id int64
	var customized int
	err := q.QueryRowContext(ctx, `SELECT id, customized FROM species WHERE library_key = ?`, sp.Key).Scan(&id, &customized)
	inserted := false
	switch {
	case errors.Is(err, sql.ErrNoRows):
		res, err := q.ExecContext(ctx, `INSERT INTO species (library_key, grp, common_name, active, created_at, updated_at)
			VALUES (?, ?, ?, 0, ?, ?)`, sp.Key, sp.Group, sp.CommonName, ts, ts)
		if err != nil {
			return fmt.Errorf("inserting: %w", err)
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		inserted = true
	case err != nil:
		return fmt.Errorf("looking up: %w", err)
	}

	if inserted || customized == 0 || force {
		row := fromLibrary(sp)
		row.ID = id
		sets := speciesEditColsList()
		args := append(speciesValues(row), boolInt(sp.CommonInRescue), boolInt(sp.Reviewed), ts, id)
		if _, err := q.ExecContext(ctx, `UPDATE species SET `+sets+`, common_in_rescue = ?, reviewed = ?,
			customized = 0, updated_at = ? WHERE id = ?`, args...); err != nil {
			return fmt.Errorf("updating: %w", err)
		}
		rec := make([]RecurringCare, 0, len(sp.Recurring))
		for _, r := range sp.Recurring {
			rec = append(rec, RecurringCare{Name: r.Name, IntervalDays: r.IntervalDays})
		}
		if err := s.ReplaceSpeciesRecurring(ctx, q, id, rec); err != nil {
			return err
		}
	}

	for _, t := range sp.Traits {
		var tid int64
		var tcustom int
		err := q.QueryRowContext(ctx, `SELECT id, customized FROM traits WHERE species_id = ? AND library_key = ?`,
			id, t.Key).Scan(&tid, &tcustom)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if _, err := q.ExecContext(ctx, `INSERT INTO traits (species_id, library_key, kind, name, inheritance, aliases,
				active, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?)`,
				id, t.Key, t.Kind, t.Name, nullString(t.Inheritance), t.Aliases, ts, ts); err != nil {
				return fmt.Errorf("inserting trait %s: %w", t.Key, err)
			}
		case err != nil:
			return fmt.Errorf("looking up trait %s: %w", t.Key, err)
		case tcustom == 0 || force:
			if _, err := q.ExecContext(ctx, `UPDATE traits SET kind = ?, name = ?, inheritance = ?, aliases = ?,
				customized = 0, updated_at = ? WHERE id = ?`,
				t.Kind, t.Name, nullString(t.Inheritance), t.Aliases, ts, tid); err != nil {
				return fmt.Errorf("updating trait %s: %w", t.Key, err)
			}
		}
	}
	return nil
}

// speciesEditColsList renders speciesEditCols as "a = ?, b = ?, ..." for UPDATE.
func speciesEditColsList() string {
	cols := strings.Split(speciesEditCols, ",")
	for i := range cols {
		cols[i] = strings.TrimSpace(cols[i]) + " = ?"
	}
	return strings.Join(cols, ", ")
}

// fromLibrary converts a library entry to the stored representation (°F → °C,
// zero means "not applicable").
func fromLibrary(sp library.Species) Species {
	row := Species{
		CommonName: sp.CommonName, ScientificName: sp.ScientificName, Group: sp.Group,
		VariantKind: sp.VariantKind, Diet: sp.Diet, FoodItems: sp.FoodItems,
		FeedJuvDays: sp.FeedJuvDays, FeedAdultDays: sp.FeedAdultDays,
		UVB: sp.UVB, MinEnclosure: sp.MinEnclosure, AdultSize: sp.AdultSize, Lifespan: sp.Lifespan,
		Skill: sp.Skill, Venomous: sp.Venomous, PermitNote: sp.PermitNote, Brumates: sp.Brumates,
		CareNotes: sp.CareNotes,
	}
	if sp.TempHotF != 0 {
		c := math.Round((sp.TempHotF-32)*5/9*10) / 10
		row.TempHotC = &c
	}
	if sp.TempCoolF != 0 {
		c := math.Round((sp.TempCoolF-32)*5/9*10) / 10
		row.TempCoolC = &c
	}
	if sp.HumidityMax != 0 {
		lo, hi := sp.HumidityMin, sp.HumidityMax
		row.HumidityMin, row.HumidityMax = &lo, &hi
	}
	return row
}
