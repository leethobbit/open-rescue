package store

import (
	"context"
	"fmt"
	"strings"
)

// TableSink receives every table for the "download all data" export.
type TableSink interface {
	Table(name string, columns []string) error
	Row(values []any) error
}

// Tables and columns left out of the export: login secrets and bookkeeping
// that means nothing outside Open Rescue. The database copy in the same zip
// still has everything.
var (
	exportSkipTables  = map[string]bool{"sessions": true, "schema_migrations": true}
	exportSkipColumns = map[string]bool{"password_hash": true, "token_hash": true}
)

// ExportTables streams every table, in name order, to sink. Run it on a
// read-only transaction so all tables come from the same moment.
func ExportTables(ctx context.Context, q Querier, sink TableSink) error {
	rows, err := q.QueryContext(ctx, `SELECT name FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return fmt.Errorf("listing tables: %w", err)
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		if !exportSkipTables[n] {
			names = append(names, n)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, n := range names {
		if err := exportTable(ctx, q, n, sink); err != nil {
			return fmt.Errorf("exporting %s: %w", n, err)
		}
	}
	return nil
}

func exportTable(ctx context.Context, q Querier, name string, sink TableSink) error {
	// The name comes from sqlite_master, not from a request.
	rows, err := q.QueryContext(ctx, `SELECT * FROM "`+strings.ReplaceAll(name, `"`, `""`)+`" ORDER BY rowid`)
	if err != nil {
		// WITHOUT ROWID tables have no rowid; their primary key orders them.
		rows, err = q.QueryContext(ctx, `SELECT * FROM "`+strings.ReplaceAll(name, `"`, `""`)+`"`)
		if err != nil {
			return err
		}
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	var keep []int
	var header []string
	for i, c := range cols {
		if !exportSkipColumns[c] {
			keep = append(keep, i)
			header = append(header, c)
		}
	}
	if err := sink.Table(name, header); err != nil {
		return err
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	out := make([]any, len(keep))
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		for j, i := range keep {
			out[j] = vals[i]
		}
		if err := sink.Row(out); err != nil {
			return err
		}
	}
	return rows.Err()
}
