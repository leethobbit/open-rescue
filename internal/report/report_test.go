package report

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
)

func TestRangeMonthsAndYearEarlier(t *testing.T) {
	r := Range{"2025-11-15", "2026-02-03"}
	if got := strings.Join(r.Months(), ","); got != "2025-11,2025-12,2026-01,2026-02" {
		t.Errorf("months = %s", got)
	}
	if y := r.YearEarlier(); y.From != "2024-11-15" || y.To != "2025-02-03" {
		t.Errorf("year earlier = %+v", y)
	}
	if got := MonthShort([]string{"2025-12", "2026-01", "2026-02"}); strings.Join(got, "|") != "Dec ’25|Jan ’26|Feb" {
		t.Errorf("short labels = %v", got)
	}
}

var animals = []store.ReportAnimal{
	{ID: 1, SpeciesName: "Ball python", Group: "reptile", IntakeDate: "2026-01-10", Status: "adopted", OutcomeDate: "2026-03-01"},
	{ID: 2, SpeciesName: "Ball python", Group: "reptile", IntakeDate: "2026-01-20", Status: "available"},
	{ID: 3, SpeciesName: "Axolotl", Group: "amphibian", IntakeDate: "2026-02-05", Status: "died", OutcomeDate: "2026-02-15"},
	{ID: 4, SpeciesName: "Ball python", Group: "reptile", IntakeDate: "2025-01-02", Status: "adopted", OutcomeDate: "2025-03-09"},
	// Left without a date (pre-M6 data): never counted as in care.
	{ID: 5, SpeciesName: "Corn snake", Group: "reptile", IntakeDate: "2025-12-01", Status: "transferred_out"},
}

func TestAnimalCounts(t *testing.T) {
	months := Range{"2026-01-01", "2026-03-31"}.Months()
	in := Intakes(animals, months)
	if in["reptile"][0] != 2 || in["amphibian"][1] != 1 || in.Total("reptile") != 2 {
		t.Errorf("intakes = %v", in)
	}
	out := OutcomesByMonth(animals, months)
	if out["died"][1] != 1 || out["adopted"][2] != 1 {
		t.Errorf("outcomes = %v", out)
	}
	care := InCare(animals, months, "2026-03-20")
	// Jan 31: 1, 2. Feb 28: 1, 2 (axolotl left Feb 15). Mar 20: 2 (1 adopted Mar 1).
	if care[0] != 2 || care[1] != 2 || care[2] != 1 {
		t.Errorf("in care = %v", care)
	}
	this, last := Adoptions(animals, months)
	if this[2] != 1 || last[2] != 1 || this[0] != 0 {
		t.Errorf("adoptions this %v last %v", this, last)
	}
	stays := LengthOfStay(animals, Range{"2026-01-01", "2026-12-31"})
	if len(stays) != 2 || stays[0].Species != "Axolotl" && stays[0].Count != 1 {
		t.Fatalf("stays = %+v", stays)
	}
	for _, s := range stays {
		if s.Species == "Ball python" && (s.Count != 1 || s.AvgDays != 50) {
			t.Errorf("ball python stay = %+v", s)
		}
	}
}

func TestMoneyAggregates(t *testing.T) {
	e := []store.LedgerEntry{
		{Date: "2024-06-01", Kind: "donation", AmountCents: 50000, Method: "check", PersonID: 1, PersonName: "Old Friend"},
		{Date: "2026-01-05", Kind: "donation", AmountCents: 10000, Method: "cash", PersonID: 2, PersonName: "Riley"},
		{Date: "2026-01-20", Kind: "donation", AmountCents: 4000, Method: "in_kind", PersonID: 2, PersonName: "Riley"},
		{Date: "2026-02-02", Kind: "donation", AmountCents: 2500, Method: "online"},
		{Date: "2026-02-03", Kind: "grant", AmountCents: 99999, Method: "online", PersonID: 3, PersonName: "Fund"},
		{Date: "2026-02-04", Kind: "expense", AmountCents: 12000, CategoryName: "Vet care", AnimalID: 9, AnimalName: "Biscuit"},
		{Date: "2026-02-05", Kind: "expense", AmountCents: 3000, CategoryName: "Supplies"},
		{Date: "2026-02-06", Kind: "expense", AmountCents: 8000, CategoryName: "Vet care", AnimalID: 9, AnimalName: "Biscuit"},
	}
	months := Range{"2026-01-01", "2026-02-28"}.Months()
	money, items := Donations(e, months)
	if money[0] != 10000 || items[0] != 4000 || money[1] != 2500 {
		t.Errorf("donations money %v items %v", money, items)
	}
	if got := DonationTotal(e, Range{"2026-01-01", "2026-12-31"}); got != 16500 {
		t.Errorf("total = %d", got)
	}
	top := TopDonors(e, Range{"2026-01-01", "2026-12-31"}, 10)
	if len(top) != 1 || top[0].Name != "Riley" || top[0].Cents != 14000 || top[0].Gifts != 2 {
		t.Errorf("top donors = %+v (anonymous and grants excluded)", top)
	}
	lapsed := LapsedDonors(e, "2026-03-01")
	if len(lapsed) != 1 || lapsed[0].Name != "Old Friend" || lapsed[0].Last != "2024-06-01" {
		t.Errorf("lapsed = %+v", lapsed)
	}
	cats := ExpensesByCategory(e)
	if len(cats) != 2 || cats[0].Name != "Vet care" || cats[0].Cents != 20000 || cats[0].Count != 2 {
		t.Errorf("categories = %+v", cats)
	}
	if per := SpendingPerAnimal(e); len(per) != 1 || per[0].Cents != 20000 {
		t.Errorf("per animal = %+v", per)
	}
}

func TestHours(t *testing.T) {
	loc := time.UTC
	s := []store.AttendedShift{
		{PersonID: 1, Name: "Sam", StartsAt: time.Date(2026, 1, 3, 10, 0, 0, 0, loc), Minutes: 240},
		{PersonID: 2, Name: "Riley", StartsAt: time.Date(2026, 1, 3, 10, 0, 0, 0, loc), Minutes: 150},
		{PersonID: 1, Name: "Sam", StartsAt: time.Date(2026, 2, 7, 10, 0, 0, 0, loc), Minutes: 240},
	}
	byMonth := HoursByMonth(s, []string{"2026-01", "2026-02"}, loc)
	if byMonth[0] != 6.5 || byMonth[1] != 4 {
		t.Errorf("by month = %v", byMonth)
	}
	byPerson := HoursByPerson(s)
	if byPerson[0].Name != "Sam" || byPerson[0].Minutes != 480 || byPerson[0].Shifts != 2 {
		t.Errorf("by person = %+v", byPerson)
	}
}

func TestCSVNeutralizesFormulas(t *testing.T) {
	var b bytes.Buffer
	tb := Table{Headers: []string{"Name", "Net"}, Rows: [][]string{{"=HYPERLINK(\"x\")", "-12.50"}, {"@SUM(A1)", "-x"}}}
	if err := tb.WriteCSV(&b); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	for _, want := range []string{`"'=HYPERLINK(""x"")"`, ",-12.50", "'@SUM(A1)", "'-x"} {
		if !strings.Contains(got, want) {
			t.Errorf("CSV missing %q in:\n%s", want, got)
		}
	}
}
