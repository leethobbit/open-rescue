package store_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/leethobbit/open-rescue/internal/db"
	"github.com/leethobbit/open-rescue/internal/library"
	"github.com/leethobbit/open-rescue/internal/store"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(ctx, d); err != nil {
		t.Fatal(err)
	}
	return store.New(d)
}

func fixture() []library.Species {
	return []library.Species{{
		Key: "corn-snake", Group: "reptile", CommonName: "Corn snake", ScientificName: "Pantherophis guttatus",
		VariantKind: "morph", UVB: "low", Skill: 1, TempHotF: 88, HumidityMin: 40, HumidityMax: 60,
		FeedJuvDays: 7, FeedAdultDays: 14, FoodItems: []string{"Pinky (F/T)", "Adult mouse (F/T)"},
		CommonInRescue: true,
		Recurring:      []library.Recurring{{Name: "Fecal parasite test", IntervalDays: 365}},
		Traits: []library.Trait{
			{Key: "amel", Kind: "gene", Name: "Amel", Inheritance: "recessive"},
			{Key: "tessera", Kind: "gene", Name: "Tessera", Inheritance: "dominant"},
		},
	}}
}

func findByKey(t *testing.T, st *store.Store, key string) store.Species {
	t.Helper()
	list, err := st.ListSpecies(context.Background(), store.SpeciesFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if s.LibraryKey == key {
			return s
		}
	}
	t.Fatalf("species %s not found", key)
	return store.Species{}
}

func TestSyncInsertsHiddenAndSkipsSameHash(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	now := time.Now()

	ran, err := st.SyncLibrary(ctx, fixture(), "h1", now)
	if err != nil || !ran {
		t.Fatalf("first sync: ran=%v err=%v", ran, err)
	}
	sp := findByKey(t, st, "corn-snake")
	if sp.Active {
		t.Error("new library species should start hidden")
	}
	if sp.TempHotC == nil || *sp.TempHotC != 31.1 {
		t.Errorf("88°F stored as %v, want 31.1°C", sp.TempHotC)
	}
	if sp.TempCoolC != nil {
		t.Error("0°F in the library must mean not applicable (NULL)")
	}
	if sp.TraitCount != 2 || len(sp.FoodItems) != 2 {
		t.Errorf("traits=%d food=%v", sp.TraitCount, sp.FoodItems)
	}
	rec, _ := st.SpeciesRecurring(ctx, sp.ID)
	if len(rec) != 1 || rec[0].IntervalDays != 365 {
		t.Errorf("recurring = %+v", rec)
	}

	if ran, err := st.SyncLibrary(ctx, fixture(), "h1", now); err != nil || ran {
		t.Fatalf("same hash should skip: ran=%v err=%v", ran, err)
	}
}

func TestSyncRespectsCustomizationAndRevert(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	now := time.Now()
	if _, err := st.SyncLibrary(ctx, fixture(), "h1", now); err != nil {
		t.Fatal(err)
	}
	sp := findByKey(t, st, "corn-snake")

	// The rescue edits the species and one trait.
	sp.CareNotes = "Our notes"
	if err := st.UpdateSpecies(ctx, st.DB, sp, now); err != nil {
		t.Fatal(err)
	}
	traits, _ := st.TraitsForSpecies(ctx, sp.ID, true)
	amel := traits[0]
	amel.Name = "Amelanistic"
	amel.Active = true
	if err := st.UpdateTrait(ctx, st.DB, amel, now); err != nil {
		t.Fatal(err)
	}

	// A new library version changes notes, renames Amel, and adds a gene.
	lib := fixture()
	lib[0].CareNotes = "Library notes v2"
	lib[0].Traits[0].Name = "Amel (albino)"
	lib[0].Traits = append(lib[0].Traits, library.Trait{Key: "anery", Kind: "gene", Name: "Anery", Inheritance: "recessive"})
	if _, err := st.SyncLibrary(ctx, lib, "h2", now); err != nil {
		t.Fatal(err)
	}
	got := findByKey(t, st, "corn-snake")
	if got.CareNotes != "Our notes" || !got.Customized {
		t.Errorf("customized species overwritten: notes=%q customized=%v", got.CareNotes, got.Customized)
	}
	traits, _ = st.TraitsForSpecies(ctx, sp.ID, true)
	names := map[string]bool{}
	for _, tr := range traits {
		names[tr.Name] = true
	}
	if !names["Amelanistic"] || names["Amel (albino)"] || !names["Anery"] {
		t.Errorf("trait sync wrong: %v", names)
	}

	// Revert restores the library version.
	if err := st.ApplyLibrarySpecies(ctx, st.DB, lib[0], now, true); err != nil {
		t.Fatal(err)
	}
	got = findByKey(t, st, "corn-snake")
	if got.CareNotes != "Library notes v2" || got.Customized {
		t.Errorf("revert failed: notes=%q customized=%v", got.CareNotes, got.Customized)
	}
}

func TestCustomSpeciesAndInUse(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	now := time.Now()
	if _, err := st.SyncLibrary(ctx, fixture(), "h1", now); err != nil {
		t.Fatal(err)
	}
	id, err := st.CreateSpecies(ctx, st.DB, store.Species{CommonName: "Mystery gecko", Group: "reptile",
		VariantKind: "none", UVB: "low", Skill: 2}, now)
	if err != nil {
		t.Fatal(err)
	}
	corn := findByKey(t, st, "corn-snake")
	if err := st.SetSpeciesInUse(ctx, st.DB, []int64{corn.ID}, now); err != nil {
		t.Fatal(err)
	}
	active, _ := st.ListSpecies(ctx, store.SpeciesFilter{ActiveOnly: true})
	if len(active) != 1 || active[0].ID != corn.ID {
		t.Errorf("in use = %+v, want only corn snake", active)
	}
	custom, _ := st.SpeciesByID(ctx, id)
	if custom.IsLibrary() || custom.Active {
		t.Errorf("custom species: library=%v active=%v", custom.IsLibrary(), custom.Active)
	}
	found, _ := st.ListSpecies(ctx, store.SpeciesFilter{Query: "guttatus"})
	if len(found) != 1 {
		t.Errorf("search by scientific name found %d", len(found))
	}
	if n, _ := st.ListSpecies(ctx, store.SpeciesFilter{Query: "%"}); len(n) != 0 {
		t.Errorf("LIKE wildcard not escaped: %d results", len(n))
	}
}
