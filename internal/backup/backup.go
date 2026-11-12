// Package backup makes consistent copies of the live SQLite database with
// VACUUM INTO, keeps the newest few, and streams a zip of the database plus
// uploaded files so a rescue can always take its data with it.
//
// Backups may live in a folder synced by OneDrive/Google Drive (-backup-dir).
// The live database must never live in a synced folder: sync tools copy it
// mid-write and corrupt it. Backup files are written once and never changed.
package backup

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/leethobbit/open-rescue/internal/report"
	"github.com/leethobbit/open-rescue/internal/store"
)

// Info describes one backup file.
type Info struct {
	Name  string
	Bytes int64
	At    time.Time
}

var nameRe = regexp.MustCompile(`^openrescue-(\d{8}-\d{6})\.db$`)

// Manager owns the backup folder.
type Manager struct {
	DB       *sql.DB
	Dir      string // where backups are written
	FilesDir string // uploaded files, included in exports
	Keep     int
	Log      *slog.Logger
	Now      func() time.Time

	mu sync.Mutex // one backup at a time
}

// snapshot writes a consistent copy of the database to path (which must not exist).
func (m *Manager) snapshot(ctx context.Context, path string) error {
	if _, err := m.DB.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return fmt.Errorf("copying database: %w", err)
	}
	return nil
}

// Run makes a backup now and prunes old ones.
func (m *Manager) Run(ctx context.Context) (Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := os.MkdirAll(m.Dir, 0o750); err != nil {
		return Info{}, fmt.Errorf("creating backup folder: %w", err)
	}
	now := m.Now().UTC()
	name := "openrescue-" + now.Format("20060102-150405") + ".db"
	path := filepath.Join(m.Dir, name)
	if _, err := os.Stat(path); err == nil { // two backups in the same second
		return m.info(name)
	}
	if err := m.snapshot(ctx, path); err != nil {
		os.Remove(path)
		return Info{}, err
	}
	if err := m.prune(); err != nil {
		m.Log.Error("pruning backups", "err", err)
	}
	return m.info(name)
}

func (m *Manager) info(name string) (Info, error) {
	st, err := os.Stat(filepath.Join(m.Dir, name))
	if err != nil {
		return Info{}, err
	}
	at := st.ModTime()
	if sm := nameRe.FindStringSubmatch(name); sm != nil {
		if t, err := time.Parse("20060102-150405", sm[1]); err == nil {
			at = t
		}
	}
	return Info{Name: name, Bytes: st.Size(), At: at}, nil
}

// List returns backups, newest first.
func (m *Manager) List() ([]Info, error) {
	entries, err := os.ReadDir(m.Dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading backup folder: %w", err)
	}
	var out []Info
	for _, e := range entries {
		if e.IsDir() || !nameRe.MatchString(e.Name()) {
			continue
		}
		if i, err := m.info(e.Name()); err == nil {
			out = append(out, i)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out, nil
}

func (m *Manager) prune() error {
	list, err := m.List()
	if err != nil {
		return err
	}
	keep := m.Keep
	if keep < 1 {
		keep = 14
	}
	for _, i := range list[min(keep, len(list)):] {
		if err := os.Remove(filepath.Join(m.Dir, i.Name)); err != nil {
			return err
		}
	}
	return nil
}

// Open opens a backup by name for download. Names are validated so a request
// can't reach other files.
func (m *Manager) Open(name string) (*os.File, Info, error) {
	if !nameRe.MatchString(name) {
		return nil, Info{}, fs.ErrNotExist
	}
	i, err := m.info(name)
	if err != nil {
		return nil, Info{}, err
	}
	f, err := os.Open(filepath.Join(m.Dir, name))
	return f, i, err
}

// Loop backs up whenever the newest backup is older than a day, checking hourly.
func (m *Manager) Loop(ctx context.Context) {
	check := func() {
		list, err := m.List()
		if err != nil {
			m.Log.Error("listing backups", "err", err)
			return
		}
		if len(list) > 0 && m.Now().Sub(list[0].At) < 24*time.Hour {
			return
		}
		i, err := m.Run(ctx)
		if err != nil {
			m.Log.Error("nightly backup failed", "err", err)
			return
		}
		m.Log.Info("backup written", "file", i.Name, "bytes", i.Bytes)
	}
	check()
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			check()
		}
	}
}

// WriteZip streams a zip of a fresh database copy plus every uploaded file.
func (m *Manager) WriteZip(ctx context.Context, w io.Writer) error {
	tmp, err := os.MkdirTemp("", "openrescue-export-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	dbPath := filepath.Join(tmp, "openrescue.db")
	m.mu.Lock()
	err = m.snapshot(ctx, dbPath)
	m.mu.Unlock()
	if err != nil {
		return err
	}

	zw := zip.NewWriter(w)
	add := func(src, name string) error {
		f, err := os.Open(src)
		if err != nil {
			return err
		}
		defer f.Close()
		dst, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = io.Copy(dst, f)
		return err
	}
	if err := add(dbPath, "openrescue.db"); err != nil {
		return fmt.Errorf("zipping database: %w", err)
	}
	if err := m.writeSpreadsheets(ctx, zw); err != nil {
		return fmt.Errorf("writing spreadsheets: %w", err)
	}
	readme := "Open Rescue export\n\n" +
		"spreadsheets/  - every table as a CSV file that Excel, Google Sheets or LibreOffice opens.\n" +
		"                 Rows link by id: animal_id in care_logs.csv is the id in animals.csv.\n" +
		"                 Money is in cents (2500 = $25.00); weights in grams; temperatures in °C;\n" +
		"                 times in UTC. Passwords and sign-in tokens are left out.\n" +
		"openrescue.db  - the full database (SQLite). Any SQLite tool can open it.\n" +
		"files/         - photos and documents, in the paths the database refers to.\n\n" +
		"To restore:\n" +
		"  1. Stop Open Rescue.\n" +
		"  2. In its data folder, delete openrescue.db-wal and openrescue.db-shm if they exist\n" +
		"     (leaving them next to a restored database can corrupt it).\n" +
		"  3. Put openrescue.db and the files folder from this zip into the data folder.\n" +
		"  4. Start Open Rescue again.\n"
	if rw, err := zw.Create("README.txt"); err == nil {
		io.WriteString(rw, readme)
	}
	err = filepath.WalkDir(m.FilesDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return ctx.Err()
		}
		rel, err := filepath.Rel(m.FilesDir, p)
		if err != nil {
			return err
		}
		return add(p, "files/"+filepath.ToSlash(rel))
	})
	if err != nil {
		return fmt.Errorf("zipping files: %w", err)
	}
	return zw.Close()
}

// writeSpreadsheets adds spreadsheets/<table>.csv for every table, read in
// one read-only transaction so they all match.
func (m *Manager) writeSpreadsheets(ctx context.Context, zw *zip.Writer) error {
	tx, err := m.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	s := &csvSink{zw: zw}
	if err := store.ExportTables(ctx, tx, s); err != nil {
		return err
	}
	return s.flush()
}

// csvSink writes each exported table as its own CSV in the zip. Files start
// with a UTF-8 byte order mark so Excel reads accents and symbols correctly,
// and text cells are guarded against spreadsheet formulas.
type csvSink struct {
	zw *zip.Writer
	w  *csv.Writer
}

func (s *csvSink) flush() error {
	if s.w == nil {
		return nil
	}
	s.w.Flush()
	return s.w.Error()
}

func (s *csvSink) Table(name string, columns []string) error {
	if err := s.flush(); err != nil {
		return err
	}
	f, err := s.zw.Create("spreadsheets/" + name + ".csv")
	if err != nil {
		return err
	}
	if _, err := io.WriteString(f, "\xef\xbb\xbf"); err != nil {
		return err
	}
	s.w = csv.NewWriter(f)
	return s.w.Write(columns)
}

func (s *csvSink) Row(values []any) error {
	rec := make([]string, len(values))
	for i, v := range values {
		switch x := v.(type) {
		case nil:
		case string:
			rec[i] = report.SafeCell(x)
		case []byte:
			rec[i] = report.SafeCell(string(x))
		case int64:
			rec[i] = strconv.FormatInt(x, 10)
		case float64:
			rec[i] = strconv.FormatFloat(x, 'f', -1, 64)
		case time.Time:
			rec[i] = x.UTC().Format(time.RFC3339)
		default:
			rec[i] = report.SafeCell(fmt.Sprint(x))
		}
	}
	return s.w.Write(rec)
}
