package app

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/leethobbit/open-rescue/internal/chart"
	"github.com/leethobbit/open-rescue/internal/report"
	"github.com/leethobbit/open-rescue/internal/store"
	"github.com/leethobbit/open-rescue/internal/units"
)

// reportPages lists the report pages in menu order.
var reportPages = []Option{{"animals", "Animals"}, {"adoptions", "Adoptions"}, {"donations", "Donations"},
	{"expenses", "Expenses"}, {"volunteers", "Volunteer hours"}}

var rangePresets = []Option{{"12m", "Last 12 months"}, {"year", "This year"}, {"lastyear", "Last year"}, {"3y", "Last 3 years"}}

// Color slots for series that recur across reports (fixed by entity, never by rank).
var (
	groupSlot   = map[string]int{"reptile": 1, "amphibian": 2, "mammal": 3, "bird": 4, "fish": 5, "invertebrate": 6}
	outcomeSlot = map[string]int{"adopted": 1, "transferred_out": 2, "returned_to_owner": 3, "released": 4, "died": 5, "euthanized": 6}
)

const compareSlot = 7 // "same time last year" lines

type legendItem struct {
	Name string
	Slot int
	Line bool
}

type stat struct {
	Label, Value, Note string
}

type reportSection struct {
	ID     string
	Title  string
	Note   string
	Stats  []stat
	Chart  template.HTML
	Legend []legendItem
	Table  report.Table
}

type reportsData struct {
	Page     string
	Pages    []Option
	Range    report.Range
	Preset   string
	Presets  []Option
	Sections []reportSection
	Query    string // from/to for links
}

// reportRange reads ?range= or ?from=&to=, defaulting to the last 12 months.
func reportRange(q url.Values, today string) (report.Range, string) {
	t, _ := time.Parse("2006-01-02", today)
	first := func(y int, m time.Month) string { return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02") }
	switch q.Get("range") {
	case "year":
		return report.Range{From: first(t.Year(), 1), To: today}, "year"
	case "lastyear":
		return report.Range{From: first(t.Year()-1, 1), To: fmt.Sprintf("%d-12-31", t.Year()-1)}, "lastyear"
	case "3y":
		m := t.AddDate(0, -35, 0)
		return report.Range{From: first(m.Year(), m.Month()), To: today}, "3y"
	}
	from, ok1 := parseDate(q.Get("from"))
	to, ok2 := parseDate(q.Get("to"))
	if ok1 && ok2 && from != "" && to != "" && from <= to {
		if f, _ := time.Parse("2006-01-02", from); t.Sub(f) < 11*366*24*time.Hour {
			return report.Range{From: from, To: to}, ""
		}
	}
	m := t.AddDate(0, -11, 0)
	return report.Range{From: first(m.Year(), m.Month()), To: today}, "12m"
}

func (a *App) reportsHome(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/reports/animals", http.StatusSeeOther)
}

func (a *App) buildReport(ctx context.Context, page string, rg report.Range, org store.Org, now time.Time) ([]reportSection, error) {
	cur := org.Currency
	money := func(c float64) string { return moneyNum(int64(c)) }
	moneyTick := func(c float64) string { return compactMoney(int64(c), cur) }
	months := rg.Months()
	short, long := report.MonthShort(months), report.MonthLong(months)
	today := todayIn(now, org)

	switch page {
	case "animals":
		animals, err := a.store.ReportAnimals(ctx)
		if err != nil {
			return nil, err
		}
		intakes := report.Intakes(animals, months)
		outcomes := report.OutcomesByMonth(animals, months)
		inCare := report.InCare(animals, months, today)

		in := countSection("intakes", "Intakes by month", "Stacked by kind of animal.", intakes, report.Groups,
			func(k string) string { return labelOr(groupLabels, k) }, groupSlot, months, short, long)
		out := countSection("outcomes", "Outcomes by month", "How animals left the rescue.", outcomes, report.Outcomes,
			func(k string) string { return labelOr(statusLabels, k) }, outcomeSlot, months, short, long)

		care := reportSection{ID: "in-care", Title: "Animals in care", Note: "At the end of each month (today, for this month).",
			Table: report.Table{Headers: []string{"Month", "In care"}, Numeric: []bool{false, true}}}
		care.Chart = chart.Line{Title: "Animals in care by month", Labels: short, Hover: long,
			Series: chart.Series{Name: "In care", Slot: 1, Values: inCare}}.SVG()
		for i := range months {
			care.Table.Rows = append(care.Table.Rows, []string{long[i], fmt.Sprintf("%.0f", inCare[i])})
		}
		if n := len(inCare); n > 0 {
			care.Stats = []stat{{Label: "In care now", Value: fmt.Sprintf("%.0f", inCare[n-1])}}
		}

		stays := report.LengthOfStay(animals, rg)
		stay := reportSection{ID: "length-of-stay", Title: "Length of stay by species",
			Note:  "For animals that left during these dates: days from intake to leaving.",
			Table: report.Table{Headers: []string{"Species", "Animals that left", "Average days", "Median days", "Longest"}, Numeric: []bool{false, true, true, true, true}}}
		var bars []chart.HBar
		for i, s := range stays {
			stay.Table.Rows = append(stay.Table.Rows, []string{s.Species, strconv.Itoa(s.Count), fmt.Sprintf("%.0f", s.AvgDays),
				fmt.Sprintf("%.0f", s.MedianDays), strconv.Itoa(s.Longest)})
			if i < 12 {
				bars = append(bars, chart.HBar{Label: s.Species, Value: s.AvgDays})
			}
		}
		sort.Slice(bars, func(i, j int) bool { return bars[i].Value > bars[j].Value }) // ranked bars read longest first
		stay.Chart = chart.HBars("Average days in care by species", bars, func(v float64) string { return fmt.Sprintf("%.0f days", v) })
		return []reportSection{in, out, care, stay}, nil

	case "adoptions":
		animals, err := a.store.ReportAnimals(ctx)
		if err != nil {
			return nil, err
		}
		this, last := report.Adoptions(animals, months)
		sec := reportSection{ID: "adoptions", Title: "Adoptions by month", Note: "The line is the same month a year earlier.",
			Table:  report.Table{Headers: []string{"Month", "Adoptions", "Same month last year"}, Numeric: []bool{false, true, true}},
			Legend: []legendItem{{Name: "Adoptions", Slot: 1}, {Name: "A year earlier", Slot: compareSlot, Line: true}}}
		sec.Chart = chart.Bars{Title: "Adoptions by month compared with a year earlier", Labels: short, Hover: long,
			Series:  []chart.Series{{Name: "Adoptions", Slot: 1, Values: this}},
			Compare: &chart.Series{Name: "A year earlier", Slot: compareSlot, Values: last}}.SVG()
		var t1, t0 float64
		for i := range months {
			t1, t0 = t1+this[i], t0+last[i]
			sec.Table.Rows = append(sec.Table.Rows, []string{long[i], fmt.Sprintf("%.0f", this[i]), fmt.Sprintf("%.0f", last[i])})
		}
		sec.Stats = []stat{{Label: "Adoptions", Value: fmt.Sprintf("%.0f", t1), Note: change(t1, t0) + " vs a year earlier"}}
		return []reportSection{sec}, nil

	case "donations":
		all, err := a.store.LedgerBetween(ctx, "", "")
		if err != nil {
			return nil, err
		}
		cash, items := report.Donations(all, months)
		prevMonths := rg.YearEarlier().Months()
		prevCash, prevItems := report.Donations(all, prevMonths)
		prev := make([]float64, len(months))
		for i := range prev {
			prev[i] = at(prevCash, i) + at(prevItems, i)
		}
		don := reportSection{ID: "donations", Title: "Donations by month",
			Note:   "Items are donated goods at their estimated value. The line is the same month a year earlier.",
			Table:  report.Table{Headers: []string{"Month", "Money (" + cur + ")", "Items (" + cur + ")", "Total (" + cur + ")", "A year earlier (" + cur + ")"}, Numeric: []bool{false, true, true, true, true}},
			Legend: []legendItem{{Name: "Money", Slot: 1}, {Name: "Items", Slot: 3}, {Name: "A year earlier", Slot: compareSlot, Line: true}}}
		don.Chart = chart.Bars{Title: "Donations by month", Labels: short, Hover: long, Format: moneyTick,
			Series:  []chart.Series{{Name: "Money", Slot: 1, Values: cash}, {Name: "Items", Slot: 3, Values: items}},
			Compare: &chart.Series{Name: "A year earlier", Slot: compareSlot, Values: prev}}.SVG()
		for i := range months {
			don.Table.Rows = append(don.Table.Rows, []string{long[i], money(cash[i]), money(items[i]), money(cash[i] + items[i]), money(prev[i])})
		}
		t, _ := time.Parse("2006-01-02", today)
		ytd := report.Range{From: fmt.Sprintf("%d-01-01", t.Year()), To: today}
		inRange, lastRange := report.DonationTotal(all, rg), report.DonationTotal(all, rg.YearEarlier())
		ytdNow, ytdThen := report.DonationTotal(all, ytd), report.DonationTotal(all, ytd.YearEarlier())
		don.Stats = []stat{
			{Label: "These dates", Value: compactMoney(inRange, cur), Note: change(float64(inRange), float64(lastRange)) + " vs a year earlier"},
			{Label: fmt.Sprintf("%d so far", t.Year()), Value: compactMoney(ytdNow, cur), Note: change(float64(ytdNow), float64(ytdThen)) + " vs this time last year"},
		}

		top := report.TopDonors(all, rg, 20)
		ts := reportSection{ID: "top-donors", Title: "Top donors", Note: "Named donors only; anonymous gifts and grants aren't included.",
			Table: report.Table{Headers: []string{"Donor", "Gifts", "Total (" + cur + ")", "Last gift"}, Numeric: []bool{false, true, true, false}}}
		var bars []chart.HBar
		for i, d := range top {
			ts.Table.Rows = append(ts.Table.Rows, []string{d.Name, strconv.Itoa(d.Gifts), moneyNum(d.Cents), d.Last})
			if i < 10 {
				bars = append(bars, chart.HBar{Label: d.Name, Value: float64(d.Cents)})
			}
		}
		ts.Chart = chart.HBars("Top donors", bars, func(v float64) string { return compactMoney(int64(v), cur) })

		lapsed := report.LapsedDonors(all, today)
		ls := reportSection{ID: "lapsed-donors", Title: "Lapsed donors",
			Note:  "Gave before, but nothing in the last 12 months (whatever dates are picked above). Good people to reach out to.",
			Table: report.Table{Headers: []string{"Donor", "Gifts", "Given in all (" + cur + ")", "Last gift", "Last amount (" + cur + ")"}, Numeric: []bool{false, true, true, false, true}}}
		for _, d := range lapsed {
			ls.Table.Rows = append(ls.Table.Rows, []string{d.Name, strconv.Itoa(d.Gifts), moneyNum(d.Cents), d.Last, moneyNum(d.LastCents)})
		}
		ls.Stats = []stat{{Label: "Lapsed donors", Value: strconv.Itoa(len(lapsed))}}
		return []reportSection{don, ts, ls}, nil

	case "expenses":
		entries, err := a.store.LedgerBetween(ctx, rg.From, rg.To)
		if err != nil {
			return nil, err
		}
		var in, out int64
		for _, e := range entries {
			if e.Income() {
				in += e.AmountCents
			} else {
				out += e.AmountCents
			}
		}
		cats := report.ExpensesByCategory(entries)
		cs := reportSection{ID: "by-category", Title: "Expenses by category",
			Table: report.Table{Headers: []string{"Category", "Expenses", "Total (" + cur + ")", "Share"}, Numeric: []bool{false, true, true, true}},
			Stats: []stat{{Label: "Money out", Value: compactMoney(out, cur)}, {Label: "Money in", Value: compactMoney(in, cur)},
				{Label: "Net", Value: compactMoney(in-out, cur)}}}
		var bars []chart.HBar
		for _, c := range cats {
			share := 0.0
			if out > 0 {
				share = float64(c.Cents) / float64(out) * 100
			}
			cs.Table.Rows = append(cs.Table.Rows, []string{c.Name, strconv.Itoa(c.Count), moneyNum(c.Cents), fmt.Sprintf("%.0f%%", share)})
			bars = append(bars, chart.HBar{Label: c.Name, Value: float64(c.Cents)})
		}
		cs.Chart = chart.HBars("Expenses by category", bars, func(v float64) string { return compactMoney(int64(v), cur) })

		per := report.SpendingPerAnimal(entries)
		ps := reportSection{ID: "per-animal", Title: "Spending per animal",
			Note:  "Expenses linked to an animal, mostly vet bills. Link a bill to its animal when you record it.",
			Table: report.Table{Headers: []string{"Animal", "Expenses", "Total (" + cur + ")"}, Numeric: []bool{false, true, true}}}
		bars = nil
		for i, s := range per {
			if i < 100 {
				ps.Table.Rows = append(ps.Table.Rows, []string{s.Name, strconv.Itoa(s.Count), moneyNum(s.Cents)})
			}
			if i < 10 {
				bars = append(bars, chart.HBar{Label: s.Name, Value: float64(s.Cents)})
			}
		}
		ps.Chart = chart.HBars("Spending per animal", bars, func(v float64) string { return compactMoney(int64(v), cur) })
		return []reportSection{cs, ps}, nil

	case "volunteers":
		loc := orgLocation(org)
		from, _ := time.ParseInLocation("2006-01-02", rg.From, loc)
		to, _ := time.ParseInLocation("2006-01-02", rg.To, loc)
		shifts, err := a.store.AttendedBetween(ctx, from, to.AddDate(0, 0, 1))
		if err != nil {
			return nil, err
		}
		byMonth := report.HoursByMonth(shifts, months, loc)
		people := report.HoursByPerson(shifts)
		hm := reportSection{ID: "hours-by-month", Title: "Volunteer hours by month",
			Note:  "From shifts and events marked \"came\".",
			Table: report.Table{Headers: []string{"Month", "Hours"}, Numeric: []bool{false, true}}}
		hm.Chart = chart.Bars{Title: "Volunteer hours by month", Labels: short, Hover: long,
			Series: []chart.Series{{Name: "Hours", Slot: 1, Values: byMonth}},
			Format: func(v float64) string { return hoursText(int(v * 60)) }}.SVG()
		total := 0.0
		for i := range months {
			total += byMonth[i]
			hm.Table.Rows = append(hm.Table.Rows, []string{long[i], hoursText(int(byMonth[i]*60 + 0.5))})
		}
		hm.Stats = []stat{{Label: "Hours", Value: hoursText(int(total*60 + 0.5))}, {Label: "People", Value: strconv.Itoa(len(people))},
			{Label: "Shifts attended", Value: strconv.Itoa(len(shifts))}}
		hp := reportSection{ID: "hours-by-person", Title: "Hours by person",
			Table: report.Table{Headers: []string{"Person", "Shifts", "Hours"}, Numeric: []bool{false, true, true}}}
		var bars []chart.HBar
		for i, p := range people {
			hp.Table.Rows = append(hp.Table.Rows, []string{p.Name, strconv.Itoa(p.Shifts), hoursText(p.Minutes)})
			if i < 10 {
				bars = append(bars, chart.HBar{Label: p.Name, Value: float64(p.Minutes) / 60})
			}
		}
		hp.Chart = chart.HBars("Hours by person", bars, func(v float64) string { return hoursText(int(v*60+0.5)) + " h" })
		return []reportSection{hm, hp}, nil
	}
	return nil, nil
}

// countSection builds a stacked monthly count chart and its table, keeping only keys with data.
func countSection(id, title, note string, c report.Counts, keys []string, label func(string) string, slots map[string]int,
	months, short, long []string) reportSection {
	sec := reportSection{ID: id, Title: title, Note: note}
	var series []chart.Series
	sec.Table.Headers = []string{"Month"}
	sec.Table.Numeric = []bool{false}
	for _, k := range keys {
		if c.Total(k) == 0 {
			continue
		}
		series = append(series, chart.Series{Name: label(k), Slot: slots[k], Values: c[k]})
		sec.Legend = append(sec.Legend, legendItem{Name: label(k), Slot: slots[k]})
		sec.Table.Headers = append(sec.Table.Headers, label(k))
		sec.Table.Numeric = append(sec.Table.Numeric, true)
	}
	sec.Table.Headers = append(sec.Table.Headers, "Total")
	sec.Table.Numeric = append(sec.Table.Numeric, true)
	grand := 0.0
	for i := range months {
		row := []string{long[i]}
		sum := 0.0
		for _, s := range series {
			row = append(row, fmt.Sprintf("%.0f", s.Values[i]))
			sum += s.Values[i]
		}
		grand += sum
		sec.Table.Rows = append(sec.Table.Rows, append(row, fmt.Sprintf("%.0f", sum)))
	}
	if len(series) < 2 {
		sec.Legend = nil // one series: the title names it
	}
	sec.Chart = chart.Bars{Title: title, Labels: short, Hover: long, Series: series}.SVG()
	sec.Stats = []stat{{Label: "Total", Value: fmt.Sprintf("%.0f", grand)}}
	return sec
}

func at(v []float64, i int) float64 {
	if i < len(v) {
		return v[i]
	}
	return 0
}

// moneyNum is cents as a plain number for tables and CSV: "1234.50".
func moneyNum(c int64) string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	return fmt.Sprintf("%s%d.%02d", sign, c/100, c%100)
}

// compactMoney is "$1,234" (whole units, thousands separated) for stats and axes.
func compactMoney(c int64, currency string) string { return units.FormatMoneyWhole(c, currency) }

// change describes now against before: "up 12%", "down 3%", "same", or "new".
func change(now, before float64) string {
	switch {
	case before == 0 && now == 0:
		return "same"
	case before == 0:
		return "up from none"
	}
	pct := (now - before) / before * 100
	switch {
	case pct >= 0.5:
		return fmt.Sprintf("up %.0f%%", pct)
	case pct <= -0.5:
		return fmt.Sprintf("down %.0f%%", -pct)
	}
	return "same"
}

func (a *App) reportsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	page := r.PathValue("page")
	if !validOption(reportPages, page) {
		a.notFound(w, r)
		return
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	now := a.now()
	rg, preset := reportRange(r.URL.Query(), todayIn(now, org))
	sections, err := a.buildReport(ctx, page, rg, org, now)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	q := url.Values{"from": {rg.From}, "to": {rg.To}}
	a.render(w, r, http.StatusOK, "reports", Page{Title: "Reports", Active: "reports", Org: org,
		Data: reportsData{Page: page, Pages: reportPages, Range: rg, Preset: preset, Presets: rangePresets, Sections: sections, Query: q.Encode()}})
}

func (a *App) reportCSV(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	page, id := r.PathValue("page"), r.PathValue("section")
	if !validOption(reportPages, page) {
		a.notFound(w, r)
		return
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	now := a.now()
	rg, _ := reportRange(r.URL.Query(), todayIn(now, org))
	sections, err := a.buildReport(ctx, page, rg, org, now)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	for _, s := range sections {
		if s.ID != id {
			continue
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s_%s_%s.csv"`, s.ID, rg.From, rg.To))
		if err := s.Table.WriteCSV(w); err != nil {
			a.log.Error("writing csv", "err", err)
		}
		return
	}
	a.notFound(w, r)
}
