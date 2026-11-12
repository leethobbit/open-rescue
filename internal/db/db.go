// Package db opens the SQLite database and applies embedded migrations.
package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Open opens (creating if needed) the SQLite database at path with the pragmas
// the app relies on: foreign keys on, WAL journaling, a busy timeout so
// concurrent writers wait instead of failing, and IMMEDIATE transactions so a
// read-then-write transaction cannot deadlock on lock upgrade.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	dsn := path + "?_pragma=foreign_keys(1)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=busy_timeout(5000)" +
		"&_pragma=synchronous(NORMAL)" +
		"&_txlock=immediate"
	d, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("opening sqlite %q: %w", path, err)
	}
	d.SetMaxOpenConns(8)
	d.SetConnMaxIdleTime(5 * time.Minute)
	if err := d.PingContext(ctx); err != nil {
		d.Close()
		return nil, fmt.Errorf("pinging sqlite %q: %w", path, err)
	}
	return d, nil
}

type migration struct {
	version int
	name    string
}

// Migrate applies every embedded migration that has not been applied yet, each
// in its own transaction, in version order.
func Migrate(ctx context.Context, d *sql.DB) error { return migrateTo(ctx, d, 1<<31-1) }

// migrateTo applies migrations up to and including version max (tests use it
// to check upgrades from an older schema).
func migrateTo(ctx context.Context, d *sql.DB, max int) error {
	if _, err := d.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL
	)`); err != nil {
		return fmt.Errorf("creating schema_migrations: %w", err)
	}

	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return fmt.Errorf("reading migrations: %w", err)
	}
	var ms []migration
	for _, e := range entries {
		prefix, _, ok := strings.Cut(e.Name(), "_")
		if !ok || !strings.HasSuffix(e.Name(), ".sql") {
			return fmt.Errorf("migration %q: name must be NNNN_description.sql", e.Name())
		}
		v, err := strconv.Atoi(prefix)
		if err != nil {
			return fmt.Errorf("migration %q: bad version prefix: %w", e.Name(), err)
		}
		ms = append(ms, migration{version: v, name: e.Name()})
	}
	sort.Slice(ms, func(i, j int) bool { return ms[i].version < ms[j].version })

	applied := map[int]bool{}
	rows, err := d.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("listing applied migrations: %w", err)
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return fmt.Errorf("scanning migration version: %w", err)
		}
		applied[v] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("listing applied migrations: %w", err)
	}

	for _, m := range ms {
		if applied[m.version] || m.version > max {
			continue
		}
		body, err := migrationFS.ReadFile("migrations/" + m.name)
		if err != nil {
			return fmt.Errorf("reading %s: %w", m.name, err)
		}
		if err := applyOne(ctx, d, m, string(body)); err != nil {
			return err
		}
	}
	return nil
}

// fkOffDirective, as a migration's first line, runs it with foreign keys
// disabled: the SQLite-documented way to rebuild a table that other tables
// reference (otherwise DROP TABLE fires ON DELETE actions on the children).
// The migration must leave the schema consistent; foreign_key_check runs
// before commit and any violation aborts it.
const fkOffDirective = "-- migrate: foreign_keys=off"

func applyOne(ctx context.Context, d *sql.DB, m migration, body string) error {
	fkOff := strings.HasPrefix(strings.TrimSpace(body), fkOffDirective)
	conn, err := d.Conn(ctx) // PRAGMAs are per connection: keep one for the whole migration
	if err != nil {
		return fmt.Errorf("connection for %s: %w", m.name, err)
	}
	defer conn.Close()
	if fkOff {
		if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
			return fmt.Errorf("%s: disabling foreign keys: %w", m.name, err)
		}
		defer conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin %s: %w", m.name, err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, body); err != nil {
		return fmt.Errorf("applying %s: %w", m.name, err)
	}
	if fkOff {
		rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
		if err != nil {
			return fmt.Errorf("%s: foreign key check: %w", m.name, err)
		}
		bad := rows.Next()
		rows.Close()
		if bad {
			return fmt.Errorf("%s: foreign key check failed after migration", m.name)
		}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
		m.version, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return fmt.Errorf("recording %s: %w", m.name, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit %s: %w", m.name, err)
	}
	return nil
}
