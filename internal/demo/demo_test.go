package demo

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leethobbit/open-rescue/internal/db"
	"github.com/leethobbit/open-rescue/internal/library"
	"github.com/leethobbit/open-rescue/internal/store"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "demo.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(ctx, d); err != nil {
		t.Fatal(err)
	}
	st := store.New(d)
	lib, hash, err := library.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SyncLibrary(ctx, lib, hash, time.Now()); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestSeedFillsAnEmptyRescueOnce(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	now := time.Date(2026, 11, 11, 15, 0, 0, 0, time.UTC)
	if err := Seed(ctx, st, now, 42); err != nil {
		t.Fatal(err)
	}
	animals, _ := st.ReportAnimals(ctx)
	if len(animals) < 100 {
		t.Errorf("only %d animals over two years", len(animals))
	}
	adopted, inCare := 0, 0
	for _, a := range animals {
		if a.Status == "adopted" {
			adopted++
		}
		if a.OutcomeDate == "" {
			inCare++
		}
		if a.OutcomeDate != "" && (a.OutcomeDate < a.IntakeDate || a.OutcomeDate > "2026-11-11") {
			t.Fatalf("animal %d left on %s after arriving %s", a.ID, a.OutcomeDate, a.IntakeDate)
		}
	}
	if adopted < 40 || inCare < 5 {
		t.Errorf("adopted %d, in care %d", adopted, inCare)
	}
	ledger, _ := st.LedgerBetween(ctx, "", "")
	kinds := map[string]int{}
	linked := 0
	for _, e := range ledger {
		kinds[e.Kind]++
		if e.Kind == "expense" && e.AnimalID != 0 {
			linked++
		}
		if e.Date > "2026-11-11" {
			t.Fatalf("money dated in the future: %+v", e)
		}
	}
	if linked == 0 {
		t.Error("no vet bills linked to animals")
	}
	for _, k := range []string{"donation", "adoption_fee", "grant", "expense"} {
		if kinds[k] == 0 {
			t.Errorf("no %s entries", k)
		}
	}
	shifts, _ := st.AttendedBetween(ctx, now.AddDate(-3, 0, 0), now)
	if len(shifts) < 200 {
		t.Errorf("only %d attended shifts", len(shifts))
	}
	if err := Seed(ctx, st, now, 42); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("second seed = %v, want ErrNotEmpty", err)
	}
}

func TestStartMakesAReadyDemoRescue(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	now := time.Date(2026, 11, 11, 15, 0, 0, 0, time.UTC)
	files := t.TempDir()
	ids, err := Start(ctx, st, files, now, 3, "not-a-real-hash")
	if err != nil {
		t.Fatal(err)
	}
	// Animals of species with a photo get it as their main photo, on disk.
	animals, _, _ := st.ListAnimals(ctx, store.AnimalFilter{Group: "all", Limit: 500})
	withPhoto := 0
	for _, an := range animals {
		if an.PrimaryPhotoID == 0 {
			continue
		}
		withPhoto++
		f, err := st.FileByID(ctx, an.PrimaryPhotoID)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{f.Path, f.ThumbPath} {
			if _, err := os.Stat(filepath.Join(files, filepath.FromSlash(p))); err != nil {
				t.Fatalf("animal %d photo missing on disk: %v", an.ID, err)
			}
		}
	}
	if withPhoto < len(animals)/2 {
		t.Errorf("only %d of %d demo animals have a photo", withPhoto, len(animals))
	}
	org, _ := st.Org(ctx)
	if !org.SetupDone() || org.Name != "Demo Reptile Rescue" {
		t.Errorf("setup not finished: %+v", org)
	}
	for _, l := range Logins {
		u, err := st.UserByID(ctx, ids[l.Role])
		if err != nil || u.Role != l.Role || !u.Active {
			t.Errorf("%s login: %+v %v", l.Role, u, err)
		}
	}
	// The volunteer login has shifts coming up, so "My shifts" isn't empty.
	pid, err := st.PersonIDForUser(ctx, ids[store.RoleVolunteer])
	if err != nil || pid == 0 {
		t.Fatalf("volunteer login has no person: %v", err)
	}
	upcoming, err := st.PersonShifts(ctx, pid, now, now.AddDate(0, 1, 0), false, 10)
	if err != nil || len(upcoming) == 0 {
		t.Errorf("volunteer has %d upcoming shifts (%v)", len(upcoming), err)
	}
	if _, err := Start(ctx, st, files, now, 3, "x"); !errors.Is(err, ErrNotFresh) {
		t.Errorf("second start = %v, want ErrNotFresh", err)
	}
}

// Every shipped photo is credited, and named after a species the demo keeps.
func TestDemoPhotosAreCredited(t *testing.T) {
	entries, err := fs.Glob(photoFS, "photos/*.jpg")
	if err != nil || len(entries) == 0 {
		t.Fatalf("no demo photos embedded: %v", err)
	}
	keys := map[string]bool{}
	for _, m := range mix {
		keys[m.key] = true
	}
	credits := PhotoCredits()
	for _, e := range entries {
		name := path.Base(e)
		if !strings.Contains(credits, "\n"+name+"\n") {
			t.Errorf("%s has no entry in CREDITS.txt", name)
		}
		if !keys[strings.TrimSuffix(name, ".jpg")] {
			t.Errorf("%s isn't a species the demo keeps", name)
		}
	}
}

func TestSeedIsDeterministic(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 11, 15, 0, 0, 0, time.UTC)
	count := func() (int, int64) {
		st := newStore(t)
		if err := Seed(ctx, st, now, 7); err != nil {
			t.Fatal(err)
		}
		a, _ := st.ReportAnimals(ctx)
		tot, _ := st.LedgerTotals(ctx, "0000-01-01", "9999-12-31")
		return len(a), tot.In
	}
	a1, m1 := count()
	a2, m2 := count()
	if a1 != a2 || m1 != m2 {
		t.Errorf("same seed, different data: %d/%d animals, %d/%d cents", a1, a2, m1, m2)
	}
}
