// Package report turns flat rows from the store into the numbers behind the
// Reports pages: counts by month, stays, donors, spending and hours. Pure
// functions over plain values, so every rule is easy to test.
package report

import (
	"encoding/csv"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
)

const dateFmt = "2006-01-02"

// Range is an inclusive pair of YYYY-MM-DD dates.
type Range struct{ From, To string }

// Contains reports whether date falls in the range.
func (r Range) Contains(date string) bool { return date != "" && date >= r.From && date <= r.To }

// Months lists every YYYY-MM from From to To.
func (r Range) Months() []string {
	from, err1 := time.Parse(dateFmt, r.From)
	to, err2 := time.Parse(dateFmt, r.To)
	if err1 != nil || err2 != nil || to.Before(from) {
		return nil
	}
	var out []string
	for m := time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, time.UTC); !m.After(to); m = m.AddDate(0, 1, 0) {
		out = append(out, m.Format("2006-01"))
	}
	return out
}

// YearEarlier is the same range one year before.
func (r Range) YearEarlier() Range {
	shift := func(d string) string {
		t, err := time.Parse(dateFmt, d)
		if err != nil {
			return d
		}
		return t.AddDate(-1, 0, 0).Format(dateFmt)
	}
	return Range{shift(r.From), shift(r.To)}
}

// MonthShort is "Mar", or "Jan ’26" when the year changes, for chart axes.
func MonthShort(months []string) []string {
	out := make([]string, len(months))
	for i, m := range months {
		t, err := time.Parse("2006-01", m)
		if err != nil {
			out[i] = m
			continue
		}
		out[i] = t.Format("Jan")
		if i == 0 || t.Month() == time.January {
			out[i] += t.Format(" ’06")
		}
	}
	return out
}

// MonthLong is "March 2026".
func MonthLong(months []string) []string {
	out := make([]string, len(months))
	for i, m := range months {
		if t, err := time.Parse("2006-01", m); err == nil {
			out[i] = t.Format("January 2006")
		} else {
			out[i] = m
		}
	}
	return out
}

func monthIndex(months []string) map[string]int {
	idx := make(map[string]int, len(months))
	for i, m := range months {
		idx[m] = i
	}
	return idx
}

// --- tables and CSV ---

// Table is a report's numbers, rendered as an HTML table and as CSV.
type Table struct {
	Headers []string
	Rows    [][]string
	Numeric []bool // right-align these columns
}

// WriteCSV writes the table. Cells that a spreadsheet would run as a formula
// get a leading apostrophe, so a name like "=HYPERLINK(...)" stays text.
func (t Table) WriteCSV(w io.Writer) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(t.Headers); err != nil {
		return err
	}
	for _, row := range t.Rows {
		safe := make([]string, len(row))
		for i, c := range row {
			safe[i] = SafeCell(c)
		}
		if err := cw.Write(safe); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// SafeCell neutralizes spreadsheet formula injection. Plain negative numbers stay as they are.
func SafeCell(c string) string {
	if c == "" {
		return c
	}
	switch c[0] {
	case '=', '+', '@', '\t', '\r':
		return "'" + c
	case '-':
		if _, err := fmt.Sscanf(c, "%f", new(float64)); err != nil {
			return "'" + c
		}
	}
	return c
}

// --- animals ---

// Groups in the order (and color slot) they always appear.
var Groups = []string{"reptile", "amphibian", "mammal", "bird", "fish", "invertebrate"}

// Outcomes in the order (and color slot) they always appear.
var Outcomes = []string{"adopted", "transferred_out", "returned_to_owner", "released", "died", "euthanized"}

// Counts is one row of counts per month, keyed by group or outcome.
type Counts map[string][]float64

func newCounts(keys []string, n int) Counts {
	c := Counts{}
	for _, k := range keys {
		c[k] = make([]float64, n)
	}
	return c
}

// Total is the sum for one key.
func (c Counts) Total(key string) float64 {
	t := 0.0
	for _, v := range c[key] {
		t += v
	}
	return t
}

// Intakes counts intakes per month by species group.
func Intakes(animals []store.ReportAnimal, months []string) Counts {
	idx, c := monthIndex(months), newCounts(Groups, len(months))
	for _, a := range animals {
		if i, ok := idx[month(a.IntakeDate)]; ok && c[a.Group] != nil {
			c[a.Group][i]++
		}
	}
	return c
}

// OutcomesByMonth counts outcomes per month by kind.
func OutcomesByMonth(animals []store.ReportAnimal, months []string) Counts {
	idx, c := monthIndex(months), newCounts(Outcomes, len(months))
	for _, a := range animals {
		if i, ok := idx[month(a.OutcomeDate)]; ok && c[a.Status] != nil {
			c[a.Status][i]++
		}
	}
	return c
}

func month(date string) string {
	if len(date) < 7 {
		return ""
	}
	return date[:7]
}

var leftStatus = map[string]bool{"adopted": true, "transferred_out": true, "returned_to_owner": true,
	"released": true, "died": true, "euthanized": true}

// inCareOn reports whether the animal was in the rescue's care at the end of day.
// An animal that left without a recorded date can't be placed, so it never counts.
func inCareOn(a store.ReportAnimal, day string) bool {
	if a.IntakeDate == "" || a.IntakeDate > day {
		return false
	}
	if a.OutcomeDate != "" {
		return a.OutcomeDate > day
	}
	return !leftStatus[a.Status]
}

// InCare counts animals in care at the end of each month (or on today, for the current month).
func InCare(animals []store.ReportAnimal, months []string, today string) []float64 {
	out := make([]float64, len(months))
	for i, m := range months {
		t, err := time.Parse("2006-01", m)
		if err != nil {
			continue
		}
		day := t.AddDate(0, 1, -1).Format(dateFmt)
		if day > today {
			day = today
		}
		for _, a := range animals {
			if inCareOn(a, day) {
				out[i]++
			}
		}
	}
	return out
}

// Stay is how long animals of one species stayed before leaving.
type Stay struct {
	Species    string
	Count      int
	AvgDays    float64
	MedianDays float64
	Longest    int
}

func days(from, to string) int {
	a, err1 := time.Parse(dateFmt, from)
	b, err2 := time.Parse(dateFmt, to)
	if err1 != nil || err2 != nil {
		return -1
	}
	return int(b.Sub(a).Hours() / 24)
}

// LengthOfStay is per species, for animals that left in the range, most animals first.
func LengthOfStay(animals []store.ReportAnimal, r Range) []Stay {
	by := map[string][]int{}
	for _, a := range animals {
		if !r.Contains(a.OutcomeDate) {
			continue
		}
		if d := days(a.IntakeDate, a.OutcomeDate); d >= 0 {
			by[a.SpeciesName] = append(by[a.SpeciesName], d)
		}
	}
	var out []Stay
	for sp, ds := range by {
		sort.Ints(ds)
		sum := 0
		for _, d := range ds {
			sum += d
		}
		med := float64(ds[len(ds)/2])
		if len(ds)%2 == 0 {
			med = float64(ds[len(ds)/2-1]+ds[len(ds)/2]) / 2
		}
		out = append(out, Stay{Species: sp, Count: len(ds), AvgDays: float64(sum) / float64(len(ds)), MedianDays: med,
			Longest: ds[len(ds)-1]})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Species < out[j].Species
	})
	return out
}

// Adoptions counts adoptions per month for months, and for the same months a year earlier.
func Adoptions(animals []store.ReportAnimal, months []string) (this, lastYear []float64) {
	this, lastYear = make([]float64, len(months)), make([]float64, len(months))
	idx := monthIndex(months)
	prev := map[string]int{}
	for i, m := range months {
		if t, err := time.Parse("2006-01", m); err == nil {
			prev[t.AddDate(-1, 0, 0).Format("2006-01")] = i
		}
	}
	for _, a := range animals {
		if a.Status != "adopted" {
			continue
		}
		m := month(a.OutcomeDate)
		if i, ok := idx[m]; ok {
			this[i]++
		}
		if i, ok := prev[m]; ok {
			lastYear[i]++
		}
	}
	return this, lastYear
}

// --- money ---

// Donations sums donations per month in cents: money and donated items (estimated) separately.
func Donations(entries []store.LedgerEntry, months []string) (money, items []float64) {
	money, items = make([]float64, len(months)), make([]float64, len(months))
	idx := monthIndex(months)
	for _, e := range entries {
		if e.Kind != "donation" {
			continue
		}
		if i, ok := idx[month(e.Date)]; ok {
			if e.Method == "in_kind" {
				items[i] += float64(e.AmountCents)
			} else {
				money[i] += float64(e.AmountCents)
			}
		}
	}
	return money, items
}

// DonationTotal sums donations (money and items) dated in the range, in cents.
func DonationTotal(entries []store.LedgerEntry, r Range) int64 {
	var t int64
	for _, e := range entries {
		if e.Kind == "donation" && r.Contains(e.Date) {
			t += e.AmountCents
		}
	}
	return t
}

// Donor is one person's giving.
type Donor struct {
	PersonID  int64
	Name      string
	Cents     int64
	Gifts     int
	First     string
	Last      string
	LastCents int64
}

func donors(entries []store.LedgerEntry, r *Range) map[int64]*Donor {
	by := map[int64]*Donor{}
	for _, e := range entries {
		if e.Kind != "donation" || e.PersonID == 0 || (r != nil && !r.Contains(e.Date)) {
			continue
		}
		d := by[e.PersonID]
		if d == nil {
			d = &Donor{PersonID: e.PersonID, Name: e.PersonName, First: e.Date}
			by[e.PersonID] = d
		}
		d.Cents += e.AmountCents
		d.Gifts++
		if e.Date < d.First {
			d.First = e.Date
		}
		if e.Date >= d.Last {
			d.Last, d.LastCents = e.Date, e.AmountCents
		}
	}
	return by
}

func sortedDonors(by map[int64]*Donor) []Donor {
	out := make([]Donor, 0, len(by))
	for _, d := range by {
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Cents != out[j].Cents {
			return out[i].Cents > out[j].Cents
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// TopDonors ranks named donors by what they gave in the range (anonymous gifts are left out).
func TopDonors(entries []store.LedgerEntry, r Range, n int) []Donor {
	out := sortedDonors(donors(entries, &r))
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// LapsedDonors are people who gave before but not in the 12 months up to today,
// biggest lifetime givers first. Entries must cover all time.
func LapsedDonors(entries []store.LedgerEntry, today string) []Donor {
	t, err := time.Parse(dateFmt, today)
	if err != nil {
		return nil
	}
	cutoff := t.AddDate(-1, 0, 0).Format(dateFmt)
	var out []Donor
	for _, d := range sortedDonors(donors(entries, nil)) {
		if d.Last < cutoff {
			out = append(out, d)
		}
	}
	return out
}

// Spend is money out grouped by a name (a category or an animal).
type Spend struct {
	ID    int64
	Name  string
	Cents int64
	Count int
}

func sortSpend(by map[string]*Spend) []Spend {
	out := make([]Spend, 0, len(by))
	for _, s := range by {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Cents != out[j].Cents {
			return out[i].Cents > out[j].Cents
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// ExpensesByCategory totals expenses per category, biggest first.
func ExpensesByCategory(entries []store.LedgerEntry) []Spend {
	by := map[string]*Spend{}
	for _, e := range entries {
		if e.Kind != "expense" {
			continue
		}
		name := e.CategoryName
		if name == "" {
			name = "No category"
		}
		s := by[name]
		if s == nil {
			s = &Spend{ID: e.CategoryID, Name: name}
			by[name] = s
		}
		s.Cents += e.AmountCents
		s.Count++
	}
	return sortSpend(by)
}

// SpendingPerAnimal totals expenses linked to an animal, biggest first. In
// practice these are mostly vet bills; categories are renameable, so it doesn't
// guess which category means "vet".
func SpendingPerAnimal(entries []store.LedgerEntry) []Spend {
	by := map[string]*Spend{}
	for _, e := range entries {
		if e.Kind != "expense" || e.AnimalID == 0 {
			continue
		}
		key := fmt.Sprint(e.AnimalID)
		s := by[key]
		if s == nil {
			s = &Spend{ID: e.AnimalID, Name: e.AnimalName}
			by[key] = s
		}
		s.Cents += e.AmountCents
		s.Count++
	}
	return sortSpend(by)
}

// --- volunteer hours ---

// HoursByMonth sums attended hours per month (by the shift's local start date).
func HoursByMonth(shifts []store.AttendedShift, months []string, loc *time.Location) []float64 {
	out := make([]float64, len(months))
	idx := monthIndex(months)
	for _, s := range shifts {
		if i, ok := idx[s.StartsAt.In(loc).Format("2006-01")]; ok {
			out[i] += float64(s.Minutes) / 60
		}
	}
	return out
}

// PersonHours is one person's attended time.
type PersonHours struct {
	PersonID int64
	Name     string
	Minutes  int
	Shifts   int
}

// HoursByPerson totals attended time per person, most first.
func HoursByPerson(shifts []store.AttendedShift) []PersonHours {
	by := map[int64]*PersonHours{}
	for _, s := range shifts {
		p := by[s.PersonID]
		if p == nil {
			p = &PersonHours{PersonID: s.PersonID, Name: s.Name}
			by[s.PersonID] = p
		}
		p.Minutes += s.Minutes
		p.Shifts++
	}
	out := make([]PersonHours, 0, len(by))
	for _, p := range by {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Minutes != out[j].Minutes {
			return out[i].Minutes > out[j].Minutes
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}
