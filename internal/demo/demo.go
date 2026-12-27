// Package demo fills an empty rescue with two years of made-up but plausible
// history (intakes, outcomes, feedings, donations, expenses and volunteer
// shifts) so the reports and pages can be tried and checked. It refuses to
// touch a rescue that already has animals or money recorded.
package demo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
)

// ErrNotEmpty means the rescue already has records, so demo data would mix with real data.
var ErrNotEmpty = errors.New("this rescue already has animals or money recorded; demo data only goes into an empty one")

// Species the demo rescue keeps, by library key, with relative intake weights.
var mix = []struct {
	key    string
	weight int
}{
	{"ball-python", 14}, {"corn-snake", 9}, {"leopard-gecko", 12}, {"bearded-dragon", 10}, {"red-eared-slider", 10},
	{"crested-gecko", 5}, {"blue-tongued-skink", 3}, {"russian-tortoise", 4}, {"axolotl", 4}, {"pacman-frog", 2},
	{"domestic-rabbit", 5}, {"guinea-pig", 4}, {"fancy-rat", 4}, {"cockatiel", 2},
}

// Plausible adult body weights in grams, so a demo leopard gecko never weighs 1.3 kg.
var bodyWeight = map[string][2]int{
	"ball-python": {700, 2000}, "corn-snake": {300, 900}, "leopard-gecko": {45, 90}, "bearded-dragon": {300, 550},
	"red-eared-slider": {500, 1800}, "crested-gecko": {35, 55}, "blue-tongued-skink": {300, 600},
	"russian-tortoise": {400, 1000}, "axolotl": {60, 150}, "pacman-frog": {150, 450}, "domestic-rabbit": {1500, 3500},
	"guinea-pig": {700, 1200}, "fancy-rat": {250, 550}, "cockatiel": {80, 110},
}

var (
	firstNames = []string{"Avery", "Blake", "Casey", "Dakota", "Emerson", "Finley", "Gray", "Harper", "Indy", "Jordan",
		"Kai", "Logan", "Morgan", "Noel", "Oakley", "Parker", "Quinn", "Riley", "Sage", "Taylor", "Umi", "Val", "Wren",
		"Xan", "Yael", "Zion", "Alex", "Bailey", "Cameron", "Devon", "Ellis", "Frankie", "Hayden", "Jesse", "Kendall"}
	lastNames = []string{"Abbott", "Brooks", "Castillo", "Dunn", "Ellison", "Fischer", "Garcia", "Hughes", "Ibarra",
		"Jensen", "Kowalski", "Lopez", "Mendez", "Nakamura", "Okafor", "Patel", "Reyes", "Schmidt", "Tran", "Underwood",
		"Vasquez", "Whitaker", "Young", "Zimmerman"}
	petNames = []string{"Noodle", "Pickles", "Biscuit", "Mango", "Ziggy", "Pretzel", "Basil", "Olive", "Taco", "Nugget",
		"Pebble", "Sprout", "Waffles", "Juniper", "Clover", "Fig", "Rex", "Luna", "Sunny", "Bean", "Kiwi", "Maple",
		"Dumpling", "Ember", "Gizmo", "Hazel", "Indigo", "Jasper", "Koda", "Lentil", "Mochi", "Nacho", "Opal", "Pip",
		"Quill", "Rosie", "Sushi", "Tofu", "Umber", "Velvet", "Wasabi", "Yuzu", "Zuko", "Cinder", "Dot", "Echo",
		"Acorn", "Apollo", "Bramble", "Buttons", "Dill", "Domino", "Fern", "Freckles", "Ginger", "Goose",
		"Iris", "Ivy", "Jelly", "Kelp", "Licorice", "Marble", "Miso", "Moss", "Nori", "Nutmeg", "Onyx", "Papaya", "Peanut",
		"Pepper", "Pistachio", "Poppy", "Radish", "Ripley", "Rocket", "Saffron", "Sesame", "Smudge", "Spud", "Thistle",
		"Toast", "Truffle", "Turnip", "Twig", "Vesper", "Walnut", "Wren", "Zinnia"}
	payees = map[string][]string{
		"Vet care":         {"Exotics Vet Clinic", "Lakeside Animal Hospital"},
		"Food & feeders":   {"Rodent Pro", "Local feeder supplier", "Pet supply store"},
		"Supplies":         {"Pet supply store", "Hardware store", "Online order"},
		"Rent & utilities": {"Electric company", "Landlord"},
		"Equipment":        {"Online order"},
	}
)

type seeder struct {
	ctx      context.Context
	st       *store.Store
	tx       *sql.Tx
	rng      *rand.Rand
	now      time.Time
	loc      *time.Location
	animals  []int64 // every animal created; reads outside the transaction can't see them yet
	existing []int64 // volunteers already on file before seeding

	names   map[string]bool                 // names of animals still in care
	carers  []int64                         // users who log care
	traits  map[int64]map[string]int64      // trait IDs by species and library key
	routine map[int64][]store.RecurringCare // recurring care by species
	courses []int64                         // treatments created
}

func (s *seeder) pick(n int) int { return s.rng.IntN(n) }

func (s *seeder) date(t time.Time) string { return t.In(s.loc).Format("2006-01-02") }

// petName avoids the names of animals still in care, so no list shows the same name twice.
func (s *seeder) petName() string {
	start := s.pick(len(petNames))
	for i := range petNames {
		if n := petNames[(start+i)%len(petNames)]; !s.names[n] {
			return n
		}
	}
	return petNames[start]
}

func (s *seeder) person(tag string) (int64, string, error) {
	p := store.Person{FirstName: firstNames[s.pick(len(firstNames))], LastName: lastNames[s.pick(len(lastNames))]}
	p.Phone = fmt.Sprintf("555-01%02d", s.pick(100))
	id, err := s.st.CreatePerson(s.ctx, s.tx, p, s.now)
	if err != nil {
		return 0, "", err
	}
	if tag != "" {
		if err := s.st.EnsureTag(s.ctx, s.tx, id, tag, s.date(s.now)); err != nil {
			return 0, "", err
		}
	}
	return id, p.Name(), nil
}

// Seed adds the demo history ending at now. The same seed gives the same data.
func Seed(ctx context.Context, st *store.Store, now time.Time, seed uint64) error {
	n, err := st.CountAnimals(ctx)
	if err != nil {
		return err
	}
	m, err := st.LedgerTotals(ctx, "0000-01-01", "9999-12-31")
	if err != nil {
		return err
	}
	if n > 0 || m.In > 0 || m.Out > 0 {
		return ErrNotEmpty
	}
	org, err := st.Org(ctx)
	if err != nil {
		return err
	}
	loc, err := time.LoadLocation(org.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	vols, err := st.ListPeople(ctx, store.PersonFilter{Tag: "volunteer"})
	if err != nil {
		return err
	}
	users, err := st.ListUsers(ctx)
	if err != nil {
		return err
	}
	s := &seeder{ctx: ctx, st: st, rng: rand.New(rand.NewPCG(seed, seed^0x5eed)), now: now, loc: loc,
		names: map[string]bool{}, traits: map[int64]map[string]int64{}, routine: map[int64][]store.RecurringCare{}}
	for _, p := range vols {
		s.existing = append(s.existing, p.ID)
	}
	for _, u := range users {
		if u.Role != store.RoleAdmin {
			s.carers = append(s.carers, u.ID)
		}
	}
	if err := st.InTx(ctx, func(tx *sql.Tx) error {
		s.tx = tx
		if org.Name == "" {
			if err := st.SetSetting(ctx, tx, store.KeyOrgName, "Demo Reptile Rescue"); err != nil {
				return err
			}
		}
		if err := s.run(); err != nil {
			return err
		}
		return st.Audit(ctx, tx, now, 0, store.ActionCreate, "demo", 0, "Loaded demo data")
	}); err != nil {
		return err
	}
	return s.giveDoses()
}

func (s *seeder) run() error {
	ctx, st, tx := s.ctx, s.st, s.tx
	all, err := st.ListSpecies(ctx, store.SpeciesFilter{})
	if err != nil {
		return err
	}
	byKey := map[string]store.Species{}
	for _, sp := range all {
		byKey[sp.LibraryKey] = sp
	}
	type weighted struct {
		sp store.Species
		w  int
	}
	var pool []weighted
	total := 0
	for _, m := range mix {
		sp, ok := byKey[m.key]
		if !ok {
			continue
		}
		if err := st.SetSpeciesActive(ctx, tx, sp.ID, true, s.now); err != nil {
			return err
		}
		pool = append(pool, weighted{sp, m.weight})
		total += m.weight
	}
	if len(pool) == 0 {
		return errors.New("the species library is empty")
	}
	species := func() store.Species {
		r := s.pick(total)
		for _, p := range pool {
			if r < p.w {
				return p.sp
			}
			r -= p.w
		}
		return pool[0].sp
	}

	// Rooms and enclosures.
	spots := map[string][]int64{} // enclosures by room
	for _, room := range []struct {
		name  string
		racks int
	}{{"Reptile room", 8}, {"Quarantine", 3}, {"Small mammal room", 4}} {
		rid, err := st.CreateLocation(ctx, tx, store.Location{Name: room.name, Kind: "room", Active: true}, s.now)
		if err != nil {
			return err
		}
		for i := 1; i <= room.racks; i++ {
			id, err := st.CreateLocation(ctx, tx, store.Location{Name: fmt.Sprintf("%c%d", room.name[0], i), Kind: "enclosure",
				ParentID: rid, Active: true}, s.now)
			if err != nil {
				return err
			}
			spots[room.name] = append(spots[room.name], id)
		}
	}

	// Volunteers and donors. Volunteers who already sign in (the demo's own
	// volunteer login) get extra shifts, so "My shifts" has something in it.
	var volunteers []int64
	for _, id := range s.existing {
		volunteers = append(volunteers, id, id, id)
	}
	for i := 0; i < 12; i++ {
		id, _, err := s.person("volunteer")
		if err != nil {
			return err
		}
		volunteers = append(volunteers, id)
	}
	var donors []int64
	for i := 0; i < 30; i++ {
		id, _, err := s.person("donor")
		if err != nil {
			return err
		}
		donors = append(donors, id)
	}
	partner, err := st.CreatePerson(ctx, tx, store.Person{Organization: "Lakeshore Herp Society"}, s.now)
	if err != nil {
		return err
	}
	if err := st.EnsureTag(ctx, tx, partner, "partner", s.date(s.now)); err != nil {
		return err
	}

	start := time.Date(s.now.In(s.loc).Year()-2, s.now.In(s.loc).Month(), 1, 12, 0, 0, 0, s.loc)
	today := s.date(s.now)
	var inCare []kept

	// Animals: 4–9 intakes a month, more in summer.
	for m := start; m.Before(s.now); m = m.AddDate(0, 1, 0) {
		intakes := 4 + s.pick(5)
		if mo := m.Month(); mo >= 5 && mo <= 8 {
			intakes += 2
		}
		for i := 0; i < intakes; i++ {
			in := m.AddDate(0, 0, s.pick(28))
			if in.After(s.now) {
				continue
			}
			sp := species()
			a := store.Animal{Name: s.petName(), SpeciesID: sp.ID, Sex: []string{"male", "female", "unknown"}[s.pick(3)],
				LifeStage: "adult", IntakeDate: s.date(in), IntakeType: []string{"owner_surrender", "owner_surrender", "stray", "transfer_in", "seized"}[s.pick(5)],
				IntakeCondition: []string{"healthy", "healthy", "underweight", "sick", "unknown"}[s.pick(5)], Status: "quarantine"}
			if s.pick(5) == 0 {
				a.LifeStage = "juvenile"
			}
			id, err := st.CreateAnimal(ctx, tx, a, 0, in)
			if err != nil {
				return err
			}
			s.animals = append(s.animals, id)
			if err := st.AddAnimalEvent(ctx, tx, id, "intake", "Intake", 0, in); err != nil {
				return err
			}
			if err := s.setLooks(id, sp); err != nil {
				return err
			}
			before := len(inCare)
			if err := s.outcome(kept{id: id, sp: sp, stage: a.LifeStage, in: in}, today, &inCare, partner, spots); err != nil {
				return err
			}
			if len(inCare) > before {
				s.names[a.Name] = true
			}
		}
	}

	if err := s.careHistory(inCare); err != nil {
		return err
	}

	if err := s.money(start, donors); err != nil {
		return err
	}
	return s.shifts(start, volunteers)
}

// outcome decides what happened to an animal after it came in: it left, or it
// is added to inCare.
func (s *seeder) outcome(k kept, today string, inCare *[]kept, partner int64, spots map[string][]int64) error {
	ctx, st, tx := s.ctx, s.st, s.tx
	id, sp, in := k.id, k.sp, k.in
	stay := 20 + s.pick(200)
	out := in.AddDate(0, 0, stay)
	roll := s.pick(100)
	if !out.Before(s.now) || roll >= 92 { // still here
		status := []string{"available", "available", "available", "medical_hold", "not_available", "adoption_pending"}[s.pick(6)]
		if s.now.Sub(in) < 21*24*time.Hour {
			status = "quarantine"
		}
		if err := st.SetAnimalStatus(ctx, tx, id, status, in); err != nil {
			return err
		}
		room := "Reptile room"
		switch {
		case status == "quarantine":
			room = "Quarantine"
		case sp.Group == "mammal" || sp.Group == "bird":
			room = "Small mammal room"
		}
		if err := st.SetAnimalLocation(ctx, tx, id, spots[room][s.pick(len(spots[room]))], in); err != nil {
			return err
		}
		k.status = status
		*inCare = append(*inCare, k)
		return nil
	}
	date := s.date(out)
	if date > today {
		date = today
	}
	var status string
	var person int64
	var fee *int64
	switch {
	case roll < 68:
		status = "adopted"
		pid, _, err := s.person("adopter")
		if err != nil {
			return err
		}
		person = pid
		f := int64(25+s.pick(16)*5) * 100
		if sp.BaseFeeCents != nil && *sp.BaseFeeCents > 0 {
			f = *sp.BaseFeeCents
		}
		fee = &f
	case roll < 80:
		status, person = "transferred_out", partner
	case roll < 84:
		status = "returned_to_owner"
		pid, _, err := s.person("surrenderer")
		if err != nil {
			return err
		}
		person = pid
	case roll < 86:
		status = "released"
	case roll < 91:
		status = "died"
	default:
		status = "euthanized"
	}
	if err := st.RecordOutcome(ctx, tx, id, status, date, person, fee, "", out); err != nil {
		return err
	}
	if fee != nil {
		method := []string{"cash", "card", "card", "online"}[s.pick(4)]
		if _, err := st.CreateLedger(ctx, tx, store.LedgerEntry{Date: date, Kind: "adoption_fee", AmountCents: *fee,
			Method: method, PersonID: person, AnimalID: id, Note: "Recorded with the adoption"}, 0, out); err != nil {
			return err
		}
	}
	return nil
}

func (s *seeder) money(start time.Time, donors []int64) error {
	ctx, st, tx := s.ctx, s.st, s.tx
	cats, err := st.Categories(ctx, false)
	if err != nil {
		return err
	}
	catID := map[string]int64{}
	for _, c := range cats {
		catID[c.Name] = c.ID
	}
	add := func(e store.LedgerEntry, at time.Time) error {
		if at.After(s.now) {
			return nil
		}
		e.Date = s.date(at)
		_, err := st.CreateLedger(ctx, tx, e, 0, at)
		return err
	}
	// The first third of donors stop giving after the first year, so "lapsed donors" has rows.
	lapsedCut := len(donors) / 3
	monthIdx := 0
	for m := start; m.Before(s.now); m = m.AddDate(0, 1, 0) {
		gifts := 5 + s.pick(8)
		if m.Month() == time.December || m.Month() == time.November {
			gifts += 6 // year-end giving
		}
		for i := 0; i < gifts; i++ {
			givers := donors
			if monthIdx >= 12 {
				givers = donors[lapsedCut:]
			}
			d := givers[s.pick(len(givers))]
			cents := int64([]int{10, 20, 25, 25, 50, 50, 75, 100, 100, 150, 250, 300, 500}[s.pick(13)]) * 100
			e := store.LedgerEntry{Kind: "donation", AmountCents: cents, Method: []string{"cash", "check", "card", "online", "online"}[s.pick(5)], PersonID: d}
			if s.pick(6) == 0 {
				e.PersonID = 0 // anonymous
			}
			if s.pick(10) == 0 {
				e.Method, e.InKind = "in_kind", []string{"Bags of substrate", "A 40-gallon tank", "Frozen mice", "Heat lamps and bulbs", "Hides and branches"}[s.pick(5)]
				e.AmountCents = int64(20+s.pick(180)) * 100
			}
			if err := add(e, m.AddDate(0, 0, s.pick(28))); err != nil {
				return err
			}
		}
		// Expenses.
		for i := 0; i < 2+s.pick(4); i++ {
			e := store.LedgerEntry{Kind: "expense", AmountCents: int64(60+s.pick(400)) * 100, Method: "card", CategoryID: catID["Vet care"],
				Payee: payees["Vet care"][s.pick(2)]}
			if len(s.animals) > 0 {
				e.AnimalID = s.animals[s.pick(len(s.animals))]
			}
			if err := add(e, m.AddDate(0, 0, s.pick(28))); err != nil {
				return err
			}
		}
		for _, c := range []struct {
			name     string
			n        int
			min, max int
		}{{"Food & feeders", 2, 80, 350}, {"Supplies", 2, 20, 180}, {"Rent & utilities", 1, 600, 900}} {
			for i := 0; i < c.n; i++ {
				ps := payees[c.name]
				e := store.LedgerEntry{Kind: "expense", AmountCents: int64(c.min+s.pick(c.max-c.min)) * 100, Method: "card",
					CategoryID: catID[c.name], Payee: ps[s.pick(len(ps))]}
				if err := add(e, m.AddDate(0, 0, s.pick(28))); err != nil {
					return err
				}
			}
		}
		if s.pick(8) == 0 {
			if err := add(store.LedgerEntry{Kind: "expense", AmountCents: int64(200+s.pick(800)) * 100, Method: "card",
				CategoryID: catID["Equipment"], Payee: "Online order", Note: "Enclosures"}, m.AddDate(0, 0, s.pick(28))); err != nil {
				return err
			}
		}
		if monthIdx%9 == 4 {
			if err := add(store.LedgerEntry{Kind: "grant", AmountCents: int64(1000+s.pick(4000)) * 100, Method: "online",
				Note: "Community foundation grant"}, m.AddDate(0, 0, 10)); err != nil {
				return err
			}
		}
		monthIdx++
	}
	return nil
}

// shifts adds a Saturday and a Wednesday shift every week, with people on
// each; past ones have attendance marked.
func (s *seeder) shifts(start time.Time, volunteers []int64) error {
	ctx, st, tx := s.ctx, s.st, s.tx
	end := s.now.AddDate(0, 2, 0)
	d := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, s.loc)
	for ; d.Before(end); d = d.AddDate(0, 0, 1) {
		var title string
		var h0, h1 int
		switch d.Weekday() {
		case time.Saturday:
			title, h0, h1 = "Saturday cleaning", 10, 14
		case time.Wednesday:
			title, h0, h1 = "Wednesday feeding", 17, 19
		default:
			continue
		}
		it := store.CalendarItem{Kind: "shift", Title: title, Needed: 3, Place: "Reptile room",
			StartsAt: time.Date(d.Year(), d.Month(), d.Day(), h0, 0, 0, 0, s.loc),
			EndsAt:   time.Date(d.Year(), d.Month(), d.Day(), h1, 0, 0, 0, s.loc)}
		id, err := st.CreateCalendarItem(ctx, tx, it, 0, s.now)
		if err != nil {
			return err
		}
		n := 2 + s.pick(2)
		seen := map[int64]bool{}
		for i := 0; i < n; i++ {
			p := volunteers[s.pick(len(volunteers))]
			if seen[p] {
				continue
			}
			seen[p] = true
			if _, err := st.Assign(ctx, tx, id, p); err != nil {
				return err
			}
			if it.EndsAt.Before(s.now.AddDate(0, 0, -7)) { // leave last week's for "who came?"
				came := s.pick(10) != 0
				var min *int
				if came {
					m := (h1 - h0) * 60
					min = &m
				}
				if err := st.SetAttendance(ctx, tx, id, p, &came, min, 0, s.now); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
