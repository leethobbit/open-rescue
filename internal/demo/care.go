package demo

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
)

// kept is an animal still in care at the end of the demo history.
type kept struct {
	id     int64
	sp     store.Species
	stage  string // juvenile or adult
	status string
	in     time.Time
}

// gene is one variant on an animal. key is the variant's key in the species library.
type gene struct {
	key      string
	zygosity string // visual, het or possible_het
	pct      int    // possible_het only
}

// looks lists the variants demo animals of a species can have, picked evenly;
// nil is a plain animal. Every animal of a species shares one photo, so a
// species with a photo only gets variants that suit it (hidden "het" genes,
// mixed breeds): a snake that looks normal is never labelled Albino.
var looks = map[string][][]gene{
	"ball-python": {nil, {{"piebald", "het", 0}}, {{"clown", "possible_het", 66}}, {{"albino", "het", 0}},
		{{"piebald", "het", 0}, {"clown", "possible_het", 66}}},
	"corn-snake": {nil, {{"amel", "het", 0}}, {{"anery", "het", 0}},
		{{"amel", "het", 0}, {"anery", "possible_het", 50}}},
	"leopard-gecko":      {nil, {{"tremper-albino", "het", 0}}, {{"eclipse", "het", 0}}},
	"bearded-dragon":     {nil, {{"hypo", "het", 0}}, {{"translucent", "het", 0}}},
	"axolotl":            {nil, {{"leucistic", "visual", 0}}, {{"melanoid", "visual", 0}}, {{"albino", "visual", 0}}},
	"blue-tongued-skink": {{{"northern", "visual", 0}}, {{"merauke", "visual", 0}}},
	"domestic-rabbit":    {{{"mixed", "visual", 0}}},
	"guinea-pig":         {{{"american", "visual", 0}}, {{"mixed", "visual", 0}}},
}

// staples are what adults eat where the library lists a hatchling's food first.
var staples = map[string]string{"ball-python": "Small rat (F/T)", "corn-snake": "Adult mouse (F/T)"}

// shedders are the species whose sheds get logged.
var shedders = map[string]bool{"ball-python": true, "corn-snake": true, "leopard-gecko": true, "bearded-dragon": true,
	"crested-gecko": true, "blue-tongued-skink": true}

// setLooks gives an animal one of its species' looks.
func (s *seeder) setLooks(id int64, sp store.Species) error {
	options := looks[sp.LibraryKey]
	if len(options) == 0 {
		return nil
	}
	if _, ok := s.traits[sp.ID]; !ok {
		all, err := s.st.TraitsForSpecies(s.ctx, sp.ID, true)
		if err != nil {
			return err
		}
		s.traits[sp.ID] = map[string]int64{}
		for _, t := range all {
			s.traits[sp.ID][t.LibraryKey] = t.ID
		}
	}
	var traits []store.AnimalTrait
	for _, g := range options[s.pick(len(options))] {
		tid, ok := s.traits[sp.ID][g.key]
		if !ok {
			return fmt.Errorf("the library has no %q variant for %s", g.key, sp.LibraryKey)
		}
		traits = append(traits, store.AnimalTrait{TraitID: tid, Zygosity: g.zygosity, Pct: g.pct})
	}
	return s.st.SetAnimalTraits(s.ctx, s.tx, id, sp.ID, traits)
}

// daysAgo is hour:00 plus up to an hour, n calendar days ago in the rescue's time zone.
func (s *seeder) daysAgo(n, hour int) time.Time {
	t := s.now.In(s.loc)
	return time.Date(t.Year(), t.Month(), t.Day()-n, hour, s.pick(60), 0, 0, s.loc)
}

// daysIn counts calendar days since the animal arrived.
func (s *seeder) daysIn(k kept) int {
	y, m, d := s.now.In(s.loc).Date()
	iy, im, id := k.in.In(s.loc).Date()
	return int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Sub(time.Date(iy, im, id, 0, 0, 0, 0, time.UTC)).Hours() / 24)
}

// log adds a care entry by one of the people who log care. Entries outside the
// animal's stay are dropped.
func (s *seeder) log(k kept, c store.CareLog) error {
	if c.OccurredAt.Before(k.in) || c.OccurredAt.After(s.now) {
		return nil
	}
	c.AnimalID = k.id
	if len(s.carers) > 0 {
		c.UserID = s.carers[s.pick(len(s.carers))]
	}
	_, err := s.st.AddCareLog(s.ctx, s.tx, c, c.OccurredAt)
	return err
}

// careHistory gives the animals still in care the records of a rescue that
// keeps up: most are fed on time, a few are due today, two or so are a day late,
// and one each has gone off its food, had a bad shed and lost weight.
func (s *seeder) careHistory(inCare []kept) error {
	patients, err := s.choosePatients(inCare)
	if err != nil {
		return err
	}
	fussy, badShed := s.firstOf(inCare, patients, "ball-python", 25), s.firstOf(inCare, patients, "leopard-gecko", 5)
	turn := 0 // place in line among the animals that aren't fed daily
	for _, k := range inCare {
		if err := s.meals(k, &turn, k.id == fussy); err != nil {
			return err
		}
		if err := s.weights(k, k.id == patients[1].id); err != nil {
			return err
		}
		if err := s.sheds(k, k.id == badShed); err != nil {
			return err
		}
		if err := s.recurring(k); err != nil {
			return err
		}
	}
	return s.treat(patients)
}

// firstOf finds an adult of a species that has been here at least minDays and isn't a patient.
func (s *seeder) firstOf(inCare []kept, not [2]kept, key string, minDays int) int64 {
	for _, k := range inCare {
		if k.sp.LibraryKey == key && k.stage == "adult" && s.daysIn(k) >= minDays && k.id != not[0].id && k.id != not[1].id {
			return k.id
		}
	}
	return 0
}

// food is what the animal ate: its staple most recently, with some variety before that.
func (s *seeder) food(k kept, latest bool) string {
	if len(k.sp.FoodItems) == 0 {
		return "Food"
	}
	if f, ok := staples[k.sp.LibraryKey]; ok {
		if k.stage == "adult" {
			return f
		}
		return k.sp.FoodItems[0]
	}
	if latest {
		return k.sp.FoodItems[0]
	}
	return k.sp.FoodItems[s.pick(min(3, len(k.sp.FoodItems)))]
}

func (s *seeder) meals(k kept, turn *int, fussy bool) error {
	interval := k.sp.FeedAdultDays
	if (k.stage == "juvenile" && k.sp.FeedJuvDays > 0) || interval == 0 {
		interval = k.sp.FeedJuvDays
	}
	if interval <= 0 {
		return nil
	}
	last, history := 0, 60
	switch {
	case fussy: // refused every offer since its last meal
		last = interval + 6
		for _, d := range []int{1, 3, 6} {
			if err := s.log(k, store.CareLog{Kind: "refused", OccurredAt: s.daysAgo(d, 17), FoodItem: s.food(k, true)}); err != nil {
				return err
			}
		}
	case interval == 1:
		history = 21
		if s.pick(2) == 0 { // the other half have had today's meal already
			last = 1
		}
	default:
		switch {
		case *turn%12 == 1:
			last = interval + 1
		case *turn%4 == 0:
			last = interval
		default:
			last = 1 + s.pick(interval-1)
		}
		*turn++
	}
	last = min(last, s.daysIn(k)) // nobody fed it here before it arrived
	for d := last; d <= history; d += interval {
		at := s.daysAgo(d, 17)
		if d == 0 { // earlier today, however early in the day the demo starts
			y, m, day := s.now.In(s.loc).Date()
			at = s.now.Add(-time.Duration(10+s.pick(60)) * time.Minute)
			if midnight := time.Date(y, m, day, 0, 0, 0, 0, s.loc); at.Before(midnight) {
				at = midnight
			}
		}
		kind := "fed"
		if d != last && s.pick(14) == 0 {
			kind = "refused"
		}
		if err := s.log(k, store.CareLog{Kind: kind, OccurredAt: at, FoodItem: s.food(k, d == last)}); err != nil {
			return err
		}
	}
	return nil
}

// weights logs about one weighing a month. Animals gain a little each time,
// except the one that is losing weight.
func (s *seeder) weights(k kept, losing bool) error {
	r, ok := bodyWeight[k.sp.LibraryKey]
	if !ok {
		r = [2]int{100, 1000}
	}
	g := r[0] + s.pick(r[1]-r[0])
	if k.stage == "juvenile" {
		g = max(g/3, 5)
	}
	in := s.daysIn(k)
	d := 1 + s.pick(12)
	if d >= in { // too new for a routine weighing: weighed on arrival
		return s.log(k, store.CareLog{Kind: "weight", OccurredAt: k.in, WeightG: g})
	}
	for n := 0; d < in && n < 7; n++ {
		if err := s.log(k, store.CareLog{Kind: "weight", OccurredAt: s.daysAgo(d, 10), WeightG: g}); err != nil {
			return err
		}
		if losing && n == 0 {
			d, g = d+14+s.pick(7), g*116/100
			continue
		}
		d, g = d+27+s.pick(7), g*(95+s.pick(4))/100
	}
	return nil
}

func (s *seeder) sheds(k kept, bad bool) error {
	if !shedders[k.sp.LibraryKey] {
		return nil
	}
	d := 8 + s.pick(30)
	if bad {
		if err := s.log(k, store.CareLog{Kind: "shed", OccurredAt: s.daysAgo(2, 18), ShedQuality: "partial",
			Note: "Old skin left on two toes. Gave a warm soak; check again tomorrow."}); err != nil {
			return err
		}
		d = 36
	}
	for ; d < 120; d += 32 + s.pick(14) {
		if err := s.log(k, store.CareLog{Kind: "shed", OccurredAt: s.daysAgo(d, 18), ShedQuality: "complete"}); err != nil {
			return err
		}
	}
	return nil
}

// recurring sets up the species' routine care (nail trims, yearly tests). New
// arrivals have theirs coming up; the rest were done on time.
func (s *seeder) recurring(k kept) error {
	items, ok := s.routine[k.sp.ID]
	if !ok {
		var err error
		if items, err = s.st.SpeciesRecurring(s.ctx, k.sp.ID); err != nil {
			return err
		}
		s.routine[k.sp.ID] = items
	}
	in := s.daysIn(k)
	for _, it := range items {
		first := 3 + s.pick(5) // days after arrival it was first done
		left := first - in     // days until it's due
		if left < 0 {
			left = it.IntervalDays - (in-first)%it.IntervalDays
		}
		due := s.now.AddDate(0, 0, left)
		r := store.Recurring{AnimalID: k.id, Name: it.Name, IntervalDays: it.IntervalDays, NextDue: s.date(due)}
		id, err := s.st.CreateRecurring(s.ctx, s.tx, r, k.in)
		if err != nil {
			return err
		}
		if in > first {
			r.ID = id
			done := due.AddDate(0, 0, -it.IntervalDays)
			if err := s.st.MarkRecurringDone(s.ctx, s.tx, r, s.date(done), r.NextDue, "", 0, done); err != nil {
				return err
			}
		}
	}
	return nil
}

// choosePatients picks the two animals under treatment: on medical hold, or
// put there if too few are. Only reptiles and mammals, because the treatments
// used here aren't safe for amphibians or birds.
func (s *seeder) choosePatients(inCare []kept) ([2]kept, error) {
	var out [2]kept
	n := 0
	for _, hold := range []bool{true, false} {
		for _, k := range inCare {
			if n == len(out) {
				return out, nil
			}
			if (k.status == "medical_hold") != hold || k.status == "quarantine" || k.status == "adoption_pending" ||
				(k.sp.Group != "reptile" && k.sp.Group != "mammal") || k.stage != "adult" || s.daysIn(k) < 40 {
				continue
			}
			if !hold {
				if err := s.st.SetAnimalStatus(s.ctx, s.tx, k.id, "medical_hold", s.daysAgo(7, 11)); err != nil {
					return out, err
				}
			}
			out[n] = k
			n++
		}
	}
	return out, nil
}

// treat records a vet exam and a running course of treatment for each patient.
func (s *seeder) treat(patients [2]kept) error {
	const vet = "Exotics Vet Clinic"
	courses := []struct {
		exam      store.Exam
		treatment store.Treatment
		check     int // days until the next check
	}{
		{store.Exam{Findings: "Shallow scrape on the left side, no swelling.", Assessment: "Minor wound",
			Plan: "Cream once a day for two weeks. Keep the enclosure clean and dry."},
			store.Treatment{Drug: "Silver sulfadiazine cream", Dose: "Thin layer", Route: "topical", EveryHours: 24, DosesTotal: 14,
				Notes: "Left side. Wear gloves."}, 3},
		{store.Exam{Findings: "Thin along the spine. Fecal test found pinworms.", Assessment: "Parasites, underweight",
			Plan: "Dewormed at the clinic. Extra feeding for two weeks; weigh every week."},
			store.Treatment{Drug: "Recovery formula", Dose: "By syringe", Route: "oral", EveryHours: 72, DosesTotal: 5,
				Notes: "The amount is on the vet's sheet. Stop and call if it regurgitates."}, 6},
	}
	for i, k := range patients {
		if k.id == 0 {
			continue
		}
		c := courses[i]
		start := s.daysAgo(6, 9).Truncate(time.Hour)
		c.exam.AnimalID, c.exam.Examiner, c.exam.ExamDate = k.id, vet, s.date(start)
		c.exam.NextCheckDate = s.date(s.now.AddDate(0, 0, c.check))
		if _, err := s.st.CreateExam(s.ctx, s.tx, c.exam, 0, start); err != nil {
			return err
		}
		if k.sp.Group == "mammal" && c.treatment.EveryHours == 72 { // small mammals can't go days without food
			c.treatment.EveryHours, c.treatment.DosesTotal = 24, 14
		}
		var times []time.Time
		for n := 0; n < c.treatment.DosesTotal; n++ {
			times = append(times, start.AddDate(0, 0, n*c.treatment.EveryHours/24))
		}
		c.treatment.AnimalID, c.treatment.StartAt, c.treatment.PrescribedBy = k.id, start, vet
		id, err := s.st.CreateTreatment(s.ctx, s.tx, c.treatment, times, 0, start)
		if err != nil {
			return err
		}
		s.courses = append(s.courses, id)
	}
	return nil
}

// giveDoses marks every dose due before today as given. It runs after the main
// transaction, because a read inside it can't see doses it just created.
func (s *seeder) giveDoses() error {
	today := s.date(s.now)
	for _, course := range s.courses {
		doses, err := s.st.DosesFor(s.ctx, course)
		if err != nil {
			return err
		}
		if err := s.st.InTx(s.ctx, func(tx *sql.Tx) error {
			for _, d := range doses {
				due, err := store.ParseTime(d.DueAt)
				if err != nil {
					return err
				}
				if s.date(due) >= today {
					continue
				}
				var by int64
				if len(s.carers) > 0 {
					by = s.carers[s.pick(len(s.carers))]
				}
				if err := s.st.RecordDose(s.ctx, tx, d.ID, false, "", by, due.Add(time.Duration(5+s.pick(50))*time.Minute)); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}
