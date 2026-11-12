package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestMigrateFreshAndIdempotent(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	for i := 0; i < 2; i++ {
		if err := Migrate(ctx, d); err != nil {
			t.Fatalf("migrate pass %d: %v", i+1, err)
		}
	}

	for _, table := range []string{"settings", "users", "sessions", "invites", "audit_log"} {
		var n int
		err := d.QueryRowContext(ctx,
			`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("table %s missing", table)
		}
	}

	var fk int
	if err := d.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if fk != 1 {
		t.Errorf("foreign_keys = %d, want 1", fk)
	}
	var mode string
	if err := d.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, want wal", mode)
	}
}

// TestPeopleMigrationKeepsPhotosAndLinksUsers guards the foreign_keys=off rebuild
// of `files`: with foreign keys on, DROP TABLE would null every primary photo.
func TestPeopleMigrationKeepsPhotosAndLinksUsers(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, filepath.Join(t.TempDir(), "up.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := migrateTo(ctx, d, 4); err != nil {
		t.Fatal(err)
	}
	ts := "2026-01-01T00:00:00.000000Z"
	stmts := []string{
		`INSERT INTO users (id, email, display_name, role, password_hash, created_at, updated_at) VALUES (1, 'dana@example.org', 'Dana Q Admin', 'admin', 'x', '` + ts + `', '` + ts + `')`,
		`INSERT INTO species (id, common_name, grp, created_at, updated_at) VALUES (1, 'Corn snake', 'reptile', '` + ts + `', '` + ts + `')`,
		`INSERT INTO animals (id, species_id, intake_date, created_at, updated_at) VALUES (1, 1, '2026-01-01', '` + ts + `', '` + ts + `')`,
		`INSERT INTO files (id, owner_type, owner_id, kind, mime, bytes, path, created_at) VALUES (7, 'animal', 1, 'photo', 'image/jpeg', 10, 'a.jpg', '` + ts + `')`,
		`UPDATE animals SET primary_photo_id = 7 WHERE id = 1`,
	}
	for _, s := range stmts {
		if _, err := d.ExecContext(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if err := Migrate(ctx, d); err != nil {
		t.Fatal(err)
	}
	var photo sql.NullInt64
	d.QueryRowContext(ctx, `SELECT primary_photo_id FROM animals WHERE id = 1`).Scan(&photo)
	if photo.Int64 != 7 {
		t.Errorf("primary photo lost in migration: %v", photo)
	}
	var first, last, tag string
	err = d.QueryRowContext(ctx, `SELECT p.first_name, p.last_name, t.tag FROM users u JOIN people p ON p.id = u.person_id
		JOIN person_tags t ON t.person_id = p.id WHERE u.id = 1`).Scan(&first, &last, &tag)
	if err != nil || first != "Dana" || last != "Q Admin" || tag != "staff" {
		t.Errorf("user not linked to a person: %q %q %q %v", first, last, tag, err)
	}
	var fk int
	d.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk)
	if fk != 1 {
		t.Error("foreign keys must be back on after the migration")
	}
}

// TestMoneyMigrationBackfillsAdoptionFees: fees recorded by the M6 outcome
// flow must show up in the M8 ledger, or upgraded rescues lose that income.
func TestMoneyMigrationBackfillsAdoptionFees(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, filepath.Join(t.TempDir(), "up.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := migrateTo(ctx, d, 6); err != nil {
		t.Fatal(err)
	}
	ts := "2026-01-01T00:00:00.000000Z"
	stmts := []string{
		`INSERT INTO species (id, common_name, grp, created_at, updated_at) VALUES (1, 'Corn snake', 'reptile', '` + ts + `', '` + ts + `')`,
		`INSERT INTO people (id, first_name, created_at, updated_at) VALUES (5, 'Jamie', '` + ts + `', '` + ts + `')`,
		`INSERT INTO animals (id, species_id, intake_date, status, outcome_date, outcome_person_id, outcome_fee_cents, created_at, updated_at)
			VALUES (1, 1, '2026-01-01', 'adopted', '2026-02-03', 5, 7500, '` + ts + `', '` + ts + `')`,
		`INSERT INTO animals (id, species_id, intake_date, status, outcome_date, outcome_fee_cents, created_at, updated_at)
			VALUES (2, 1, '2026-01-01', 'adopted', '2026-02-03', 0, '` + ts + `', '` + ts + `')`,
		`INSERT INTO animals (id, species_id, intake_date, created_at, updated_at) VALUES (3, 1, '2026-01-01', '` + ts + `', '` + ts + `')`,
	}
	for _, s := range stmts {
		if _, err := d.ExecContext(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if err := Migrate(ctx, d); err != nil {
		t.Fatal(err)
	}
	var n int
	var date, kind string
	var cents, person, animal int64
	d.QueryRowContext(ctx, `SELECT COUNT(*) FROM ledger`).Scan(&n)
	err = d.QueryRowContext(ctx, `SELECT entry_date, kind, amount_cents, person_id, animal_id FROM ledger`).
		Scan(&date, &kind, &cents, &person, &animal)
	if err != nil || n != 1 || date != "2026-02-03" || kind != "adoption_fee" || cents != 7500 || person != 5 || animal != 1 {
		t.Errorf("backfill: %d rows, %s %s %d person %d animal %d (%v)", n, date, kind, cents, person, animal, err)
	}
}
