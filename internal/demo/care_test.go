package demo

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/leethobbit/open-rescue/internal/care"
	"github.com/leethobbit/open-rescue/internal/store"
)

// The demo is seeded from the clock, so every visitor sees different data. It
// has to look like a rescue that keeps up, whatever the seed and time of day.
func TestDemoLooksLikeARescueThatKeepsUp(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	starts := []time.Time{
		time.Date(2026, 12, 26, 20, 30, 0, 0, ny),
		time.Date(2026, 7, 4, 0, 1, 0, 0, ny),    // just after midnight
		time.Date(2026, 1, 1, 7, 0, 0, 0, ny),    // the first of a month
		time.Date(2026, 3, 9, 9, 0, 0, 0, ny),    // the day after the clocks go forward
		time.Date(2026, 11, 2, 23, 59, 0, 0, ny), // the day after they go back
	}
	for i := range 10 {
		now, seed := starts[i%len(starts)], uint64(1000+i*7919)
		t.Run(fmt.Sprintf("%s seed %d", now.Format("Jan 2 15:04"), seed), func(t *testing.T) {
			t.Parallel()
			checkDemo(t, now, seed, ny)
		})
	}
}

func checkDemo(t *testing.T, now time.Time, seed uint64, loc *time.Location) {
	ctx := context.Background()
	st := newStore(t)
	if _, err := Start(ctx, st, t.TempDir(), now, seed, "not-a-real-hash"); err != nil {
		t.Fatal(err)
	}
	animals, _, err := st.ListAnimals(ctx, store.AnimalFilter{Group: "in_care", Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	all, err := st.ListSpecies(ctx, store.SpeciesFilter{})
	if err != nil {
		t.Fatal(err)
	}
	species := map[int64]store.Species{}
	for _, sp := range all {
		species[sp.ID] = sp
	}

	// Feeding: some due today, very few late.
	names := map[string]bool{}
	var ids []int64
	due, overdue, morphs, named := 0, 0, 0, 0
	for _, an := range animals {
		ids = append(ids, an.ID)
		if names[an.Name] {
			t.Errorf("two animals in care are called %s", an.Name)
		}
		names[an.Name] = true
		sp := species[an.SpeciesID]
		interval := sp.FeedAdultDays
		if an.LifeStage == "juvenile" {
			interval = sp.FeedJuvDays
		}
		last, _ := store.ParseTime(an.LastFedAt)
		if last.IsZero() {
			last, _ = time.ParseInLocation("2006-01-02", an.IntakeDate, loc)
		}
		switch care.Due(last, interval, an.Brumating, now, loc).State {
		case care.FeedDueToday:
			due++
		case care.FeedOverdue:
			overdue++
		}
	}
	n := len(animals)
	t.Logf("%d in care: %d due today, %d overdue", n, due, overdue)
	if due == 0 || overdue == 0 || overdue > 5 || (due+overdue)*10 > n*6 {
		t.Errorf("of %d animals, %d are due today and %d overdue", n, due, overdue)
	}

	// Not every animal is a plain "Normal".
	traits, err := st.AnimalTraits(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	for _, an := range animals {
		if species[an.SpeciesID].VariantKind != "none" {
			morphs++
			if len(traits[an.ID]) > 0 {
				named++
			}
		}
	}
	if named*3 < morphs {
		t.Errorf("only %d of %d animals that can have a morph, locality or breed have one", named, morphs)
	}

	// Nothing logged before an animal arrived, after it left, or in the future.
	var bad int
	if err := st.DB.QueryRowContext(ctx, `SELECT count(*) FROM care_logs c JOIN animals a ON a.id = c.animal_id
		WHERE date(c.occurred_at) < a.intake_date OR a.outcome_date IS NOT NULL OR c.occurred_at > ?`, store.FormatTime(now)).Scan(&bad); err != nil {
		t.Fatal(err)
	}
	if bad > 0 {
		t.Errorf("%d care entries fall outside the animal's stay", bad)
	}

	// At most one animal each is off its food or losing weight, and long stays have a weight history.
	streaks, err := st.RefusalStreaks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	weights, err := st.WeightsSince(ctx, now.AddDate(-1, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	losing := 0
	for _, an := range animals {
		if _, _, _, alert := care.WeightDrop(weights[an.ID]); alert {
			losing++
		}
		if an.IntakeDate < now.AddDate(0, 0, -100).Format("2006-01-02") && len(weights[an.ID]) < 3 {
			t.Errorf("%s has been here since %s with %d weighings", an.Name, an.IntakeDate, len(weights[an.ID]))
		}
	}
	if len(streaks) > 1 || losing != 1 {
		t.Errorf("%d animals refusing food, %d losing weight", len(streaks), losing)
	}

	// Medical: doses due today, none missed on earlier days, nothing routine overdue.
	y, m, d := now.In(loc).Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, loc)
	missed, err := st.DosesDue(ctx, midnight)
	if err != nil {
		t.Fatal(err)
	}
	doses, err := st.DosesDue(ctx, midnight.AddDate(0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	if len(missed) != 0 || len(doses) != 2 {
		t.Errorf("%d doses missed, %d due today", len(missed), len(doses))
	}
	late, err := st.RecurringDue(ctx, midnight.AddDate(0, 0, -1).Format("2006-01-02"))
	if err != nil {
		t.Fatal(err)
	}
	if len(late) != 0 {
		t.Errorf("%d routine care items overdue", len(late))
	}
}

// The food and variant names the demo uses exist in the species library.
func TestDemoUsesLibraryNames(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	all, err := st.ListSpecies(ctx, store.SpeciesFilter{})
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]store.Species{}
	for _, sp := range all {
		byKey[sp.LibraryKey] = sp
	}
	for key, food := range staples {
		if !slices.Contains(byKey[key].FoodItems, food) {
			t.Errorf("%s doesn't list %q", key, food)
		}
	}
	for key, options := range looks {
		traits, err := st.TraitsForSpecies(ctx, byKey[key].ID, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range options {
			for _, g := range o {
				if !slices.ContainsFunc(traits, func(tr store.Trait) bool { return tr.LibraryKey == g.key }) {
					t.Errorf("%s has no variant %q", key, g.key)
				}
			}
		}
	}
}
