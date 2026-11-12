package app

import (
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/leethobbit/open-rescue/internal/care"
	"github.com/leethobbit/open-rescue/internal/store"
	"github.com/leethobbit/open-rescue/internal/units"
)

type checklistItem struct {
	Label, Href string
	Done        bool
}

type feedRow struct {
	Animal  store.Animal
	Food    string // preselected for one-tap "Fed"
	Detail  string
	Overdue bool
}

type feedArea struct {
	Name string
	Rows []feedRow
}

type attentionRow struct {
	Animal  store.Animal
	Reasons []string
}

type todayData struct {
	Greeting      string
	DateText      string
	Attention     []attentionRow
	FeedAreas     []feedArea
	FeedCount     int
	DueTomorrow   int
	Holds         []store.Animal
	Brumating     int
	InCare        int
	Checklist     []checklistItem
	ChecklistDone bool
	CanIntake     bool
	Doses         []doseView
	RecurringDue  []store.DueRecurring
	IsStaff       bool
	MyShifts      []itemView // the viewer's own items in the next two weeks
	Schedule      []itemView // everything on the calendar today
	ShortSoon     []itemView // staff: shifts in the next week that need people
	Awaiting      []itemView // staff: finished items with attendance not marked
}

func greeting(now time.Time, loc *time.Location) string {
	switch h := now.In(loc).Hour(); {
	case h < 12:
		return "Good morning"
	case h < 17:
		return "Good afternoon"
	default:
		return "Good evening"
	}
}

func (a *App) today(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := currentUser(r)
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	now := a.now()
	loc := orgLocation(org)
	d := todayData{Greeting: greeting(now, loc), DateText: now.In(loc).Format("Monday, January 2"),
		CanIntake: u.Role.AtLeast(store.RoleStaff)}

	animals, _, err := a.store.ListAnimals(ctx, store.AnimalFilter{Group: "in_care", Limit: 500})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	species, err := a.store.ListSpecies(ctx, store.SpeciesFilter{})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	spByID := make(map[int64]store.Species, len(species))
	for _, s := range species {
		spByID[s.ID] = s
	}
	streaks, err := a.store.RefusalStreaks(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	weights, err := a.store.WeightsSince(ctx, now.AddDate(0, 0, -(care.WeightWindowDays+30)))
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	issues, err := a.store.RecentIssues(ctx, now.AddDate(0, 0, -care.RecentIssueDays))
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	lastFoods, err := a.store.LastFoods(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	issuesByAnimal := map[int64][]store.Issue{}
	for _, is := range issues {
		issuesByAnimal[is.AnimalID] = append(issuesByAnimal[is.AnimalID], is)
	}

	d.InCare = len(animals)
	areas := map[string][]feedRow{}
	for _, an := range animals {
		sp := spByID[an.SpeciesID]
		if an.Brumating {
			d.Brumating++
		}
		if an.Status == "quarantine" || an.Status == "medical_hold" {
			d.Holds = append(d.Holds, an)
		}

		// Needs attention.
		var reasons []string
		if pct, from, to, alert := care.WeightDrop(weights[an.ID]); alert {
			reasons = append(reasons, fmt.Sprintf("Lost %.0f%% of its weight (%s → %s)", pct,
				units.FormatWeight(from, org.WeightUnits), units.FormatWeight(to, org.WeightUnits)))
		}
		if n := streaks[an.ID]; n >= care.RefusalStreakAlert && !an.Brumating {
			reasons = append(reasons, fmt.Sprintf("Refused food %d times in a row", n))
		}
		seen := map[string]bool{}
		for _, is := range issuesByAnimal[an.ID] {
			label := "Stuck or partial shed"
			if is.Kind == "regurgitated" {
				label = "Regurgitated"
			}
			if !seen[label] {
				seen[label] = true
				reasons = append(reasons, label+" "+ago(is.At, now, org.TimeZone))
			}
		}
		if len(reasons) > 0 {
			d.Attention = append(d.Attention, attentionRow{Animal: an, Reasons: reasons})
		}

		// Feeding.
		interval := feedInterval(an, sp)
		lastFed, _ := store.ParseTime(an.LastFedAt)
		neverFed := lastFed.IsZero()
		ref := lastFed
		if neverFed { // count from intake so a new arrival isn't "due" on day one
			if t, err := time.ParseInLocation("2006-01-02", an.IntakeDate, loc); err == nil {
				ref = t
			}
		}
		f := care.Due(ref, interval, an.Brumating, now, loc)
		if f.State == care.FeedUpcoming && f.DueDate.Equal(midnightIn(now, loc).AddDate(0, 0, 1)) {
			d.DueTomorrow++
		}
		if f.State != care.FeedOverdue && f.State != care.FeedDueToday {
			continue
		}
		row := feedRow{Animal: an, Overdue: f.State == care.FeedOverdue, Food: lastFoods[an.ID]}
		if row.Food == "" && len(sp.FoodItems) > 0 {
			row.Food = sp.FoodItems[0]
		}
		switch {
		case f.State == care.FeedOverdue:
			row.Detail = fmt.Sprintf("Overdue by %d day%s", f.DaysOverdue, plural(f.DaysOverdue))
		default:
			row.Detail = "Due today"
		}
		if neverFed {
			row.Detail += " · no feeding logged since intake"
		} else {
			row.Detail += " · last fed " + ago(an.LastFedAt, now, org.TimeZone)
		}
		area := an.Area()
		areas[area] = append(areas[area], row)
		d.FeedCount++
	}

	names := make([]string, 0, len(areas))
	for n := range areas {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { // named rooms alphabetically, "no place" last
		if (names[i] == "") != (names[j] == "") {
			return names[j] == ""
		}
		return names[i] < names[j]
	})
	for _, n := range names {
		rows := areas[n]
		sort.SliceStable(rows, func(i, j int) bool {
			if rows[i].Overdue != rows[j].Overdue {
				return rows[i].Overdue
			}
			return rows[i].Animal.DisplayName() < rows[j].Animal.DisplayName()
		})
		label := n
		if label == "" {
			label = "No place set"
		}
		d.FeedAreas = append(d.FeedAreas, feedArea{Name: label, Rows: rows})
	}

	// Medications due by the end of today (overdue ones included), for everyone.
	doses, err := a.store.DosesDue(ctx, midnightIn(now, loc).AddDate(0, 0, 1))
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	d.Doses = a.doseViews(doses, now, org)
	// Recurring care due today or overdue, for staff.
	d.IsStaff = u.Role.AtLeast(store.RoleStaff)
	if d.IsStaff {
		if d.RecurringDue, err = a.store.RecurringDue(ctx, todayIn(now, org)); err != nil {
			a.serverError(w, r, err)
			return
		}
	}

	if err := a.fillSchedule(r, &d, org, now); err != nil {
		a.serverError(w, r, err)
		return
	}

	if u.Role.AtLeast(store.RoleAdmin) {
		if err := a.fillChecklist(r, &d); err != nil {
			a.serverError(w, r, err)
			return
		}
	}
	a.render(w, r, http.StatusOK, "today", Page{Title: "Today", Active: "today", Org: org, Data: d})
}

// fillSchedule adds the calendar parts of Today.
func (a *App) fillSchedule(r *http.Request, d *todayData, org store.Org, now time.Time) error {
	ctx := r.Context()
	loc := orgLocation(org)
	start := midnightIn(now, loc)
	me, err := a.store.PersonIDForUser(ctx, currentUser(r).ID)
	if err != nil {
		return err
	}
	if me != 0 {
		mine, err := a.store.PersonShifts(ctx, me, start, start.AddDate(0, 0, 14), false, 6)
		if err != nil {
			return err
		}
		for _, it := range mine {
			if it.EndsAt.After(now) {
				d.MyShifts = append(d.MyShifts, viewItem(it, loc, now))
			}
		}
	}
	today, err := a.store.ListCalendar(ctx, start, start.AddDate(0, 0, 1), "")
	if err != nil {
		return err
	}
	for _, it := range today {
		d.Schedule = append(d.Schedule, viewItem(it, loc, now))
	}
	if !d.IsStaff {
		return nil
	}
	soon, err := a.store.ListCalendar(ctx, start.AddDate(0, 0, 1), start.AddDate(0, 0, 8), "shift")
	if err != nil {
		return err
	}
	for _, it := range soon {
		if it.Short() > 0 {
			d.ShortSoon = append(d.ShortSoon, viewItem(it, loc, now))
		}
	}
	awaiting, err := a.store.AwaitingAttendance(ctx, now.AddDate(0, 0, -14), now)
	if err != nil {
		return err
	}
	for _, it := range awaiting {
		d.Awaiting = append(d.Awaiting, viewItem(it, loc, now))
	}
	return nil
}

func midnightIn(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// fillChecklist builds the admin getting-started card; it disappears when done.
func (a *App) fillChecklist(r *http.Request, d *todayData) error {
	ctx := r.Context()
	counts := map[string]int{}
	var err error
	if counts["users"], err = a.store.CountUsers(ctx); err != nil {
		return err
	}
	invites, err := a.store.PendingInvites(ctx, a.now())
	if err != nil {
		return err
	}
	if counts["species"], err = a.store.CountActiveSpecies(ctx); err != nil {
		return err
	}
	if counts["locations"], err = a.store.CountLocations(ctx); err != nil {
		return err
	}
	if counts["animals"], err = a.store.CountAnimals(ctx); err != nil {
		return err
	}
	if counts["fed"], err = a.store.CountCareLogs(ctx, "fed"); err != nil {
		return err
	}
	if counts["calendar"], err = a.store.CountCalendarItems(ctx); err != nil {
		return err
	}
	if counts["donations"], err = a.store.CountLedger(ctx, "donation"); err != nil {
		return err
	}
	d.Checklist = []checklistItem{
		{Label: "Set up your rescue", Href: "/settings", Done: true},
		{Label: "Choose the species you care for", Href: "/settings/species/library", Done: counts["species"] > 0},
		{Label: "Add your rooms and enclosures", Href: "/settings/locations", Done: counts["locations"] > 0},
		{Label: "Add your first animal", Href: "/animals/new", Done: counts["animals"] > 0},
		{Label: "Log a feeding", Href: "/animals", Done: counts["fed"] > 0},
		{Label: "Invite your team", Href: "/settings/team", Done: counts["users"] > 1 || len(invites) > 0},
		{Label: "Add a volunteer shift", Href: "/calendar/new", Done: counts["calendar"] > 0},
		{Label: "Record a donation", Href: "/money/new?kind=donation", Done: counts["donations"] > 0},
	}
	d.ChecklistDone = true
	for _, c := range d.Checklist {
		d.ChecklistDone = d.ChecklistDone && c.Done
	}
	return nil
}
