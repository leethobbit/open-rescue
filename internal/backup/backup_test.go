package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leethobbit/open-rescue/internal/db"
)

func setup(t *testing.T) (*Manager, *sql.DB) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(ctx, d); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO settings (key, value) VALUES ('org_name', 'Test Rescue')`); err != nil {
		t.Fatal(err)
	}
	files := filepath.Join(dir, "files", "animals", "1")
	os.MkdirAll(files, 0o750)
	os.WriteFile(filepath.Join(files, "a.jpg"), []byte("jpegbytes"), 0o640)
	clock := time.Date(2026, 11, 1, 3, 0, 0, 0, time.UTC)
	m := &Manager{DB: d, Dir: filepath.Join(dir, "backups"), FilesDir: filepath.Join(dir, "files"), Keep: 3,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return clock }}
	return m, d
}

func TestRunListPruneAndRestoreable(t *testing.T) {
	m, _ := setup(t)
	ctx := context.Background()
	base := m.Now()
	for i := 0; i < 5; i++ {
		day := base.AddDate(0, 0, i)
		m.Now = func() time.Time { return day }
		if _, err := m.Run(ctx); err != nil {
			t.Fatal(err)
		}
	}
	list, err := m.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || !list[0].At.After(list[2].At) {
		t.Fatalf("want the 3 newest, newest first; got %+v", list)
	}

	// A backup is a working database.
	f, info, err := m.Open(list[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	copyDB, err := db.Open(ctx, filepath.Join(m.Dir, info.Name))
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	var name string
	if err := copyDB.QueryRow(`SELECT value FROM settings WHERE key = 'org_name'`).Scan(&name); err != nil || name != "Test Rescue" {
		t.Errorf("backup content: %q %v", name, err)
	}

	if _, _, err := m.Open("../live.db"); err == nil {
		t.Error("path traversal allowed")
	}
}

func TestZipContainsDatabaseAndFiles(t *testing.T) {
	m, _ := setup(t)
	var buf bytes.Buffer
	if err := m.WriteZip(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{"openrescue.db", "README.txt", "files/animals/1/a.jpg",
		"spreadsheets/settings.csv", "spreadsheets/animals.csv", "spreadsheets/ledger.csv", "spreadsheets/users.csv"} {
		if !names[want] {
			t.Errorf("zip missing %s (has %v)", want, names)
		}
	}
	if names["spreadsheets/sessions.csv"] || names["spreadsheets/schema_migrations.csv"] {
		t.Error("sessions and migrations are internal and stay out of the spreadsheets")
	}
}

func TestSpreadsheetsAreSafeAndSecretFree(t *testing.T) {
	m, d := setup(t)
	if _, err := d.Exec(`INSERT INTO settings (key, value) VALUES ('motto', '=HYPERLINK("x")')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO users (email, display_name, role, password_hash, created_at, updated_at)
		VALUES ('a@example.org', 'Ana', 'admin', 'pbkdf2$secret', '2026-11-01T00:00:00.000000000Z', '2026-11-01T00:00:00.000000000Z')`); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := m.WriteZip(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	zr, _ := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	read := func(name string) string {
		f, err := zr.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		b, _ := io.ReadAll(f)
		return string(b)
	}
	settings := read("spreadsheets/settings.csv")
	if !strings.HasPrefix(settings, "\xef\xbb\xbfkey,value\n") || !strings.Contains(settings, "org_name,Test Rescue\n") {
		t.Errorf("settings.csv = %q", settings)
	}
	if !strings.Contains(settings, `motto,"'=HYPERLINK(""x"")"`) {
		t.Errorf("a formula should be written as text: %q", settings)
	}
	users := read("spreadsheets/users.csv")
	if strings.Contains(users, "password") || strings.Contains(users, "secret") || !strings.Contains(users, "a@example.org") {
		t.Errorf("users.csv should list users without password hashes: %q", users)
	}
}

func TestLoopSkipsWhenRecent(t *testing.T) {
	m, _ := setup(t)
	if _, err := m.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	later := m.Now().Add(2 * time.Hour)
	m.Now = func() time.Time { return later }
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Loop runs one check, then exits
	m.Loop(ctx)
	if list, _ := m.List(); len(list) != 1 {
		t.Errorf("backups = %d, want 1 (the last one is under a day old)", len(list))
	}
}
