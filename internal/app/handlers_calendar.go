package app

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/leethobbit/open-rescue/internal/calendar"
	"github.com/leethobbit/open-rescue/internal/store"
)

var (
	kindLabels  = map[string]string{"shift": "Volunteer shift", "event": "Event", "vet": "Vet appointment", "meeting": "Meeting"}
	kindOptions = optionsFrom(store.CalendarKinds, kindLabels)
	// Days in the order the repeat checkboxes show them, with the bit each sets.
	weekdayOptions = func() []Option {
		var out []Option
		for _, d := range calendar.MondayFirst {
			out = append(out, Option{strconv.Itoa(int(d)), d.String()[:3]})
		}
		return out
	}()
)

// itemView is a calendar item with its times worded for the rescue's time zone.
type itemView struct {
	store.CalendarItem
	DateText   string // "Sat, Nov 14"
	When       string // "10:00 AM – 2:00 PM"
	Date       string // YYYY-MM-DD, local
	StartClock string // "10:00", for month cells
	Past       bool   // already ended
	Started    bool
}

func viewItem(c store.CalendarItem, loc *time.Location, now time.Time) itemView {
	s, e := c.StartsAt.In(loc), c.EndsAt.In(loc)
	when := s.Format("3:04 PM") + " – " + e.Format("3:04 PM")
	if s.Format("2006-01-02") != e.Format("2006-01-02") {
		when = s.Format("3:04 PM") + " – " + e.Format("Mon, Jan 2, 3:04 PM")
	}
	return itemView{CalendarItem: c, DateText: s.Format("Mon, Jan 2"), When: when, Date: s.Format("2006-01-02"),
		StartClock: s.Format("3:04"), Past: !c.EndsAt.After(now), Started: !c.StartsAt.After(now)}
}

func itemURL(id int64) string { return fmt.Sprintf("/calendar/%d", id) }

func weekURL(date string) string { return "/calendar?week=" + date }

// hoursText renders minutes as hours: 90 → "1.5", 240 → "4".
func hoursText(minutes int) string {
	return strings.TrimSuffix(strconv.FormatFloat(float64(minutes)/60, 'f', 1, 64), ".0")
}

// parseHours reads "3.5" (or "3,5") hours as minutes, 0 to 24 hours.
func parseHours(s string) (int, bool) {
	s = strings.TrimSpace(strings.Replace(s, ",", ".", 1))
	h, err := strconv.ParseFloat(s, 64)
	if err != nil || h < 0 || h > 24 {
		return 0, false
	}
	return int(h*60 + 0.5), true
}

// --- week and month views ---

type calDay struct {
	Date    string
	Label   string // "Monday, Nov 9"
	Num     int
	Today   bool
	InMonth bool
	Items   []itemView
}

type calendarData struct {
	View     string // week or month
	Heading  string
	Days     []calDay   // week view
	Weeks    [][]calDay // month view
	PrevURL  string
	NextURL  string
	TodayURL string
	WeekURL  string
	MonthURL string
	Anchor   string // the date the view is built around
	CanEdit  bool
	Empty    bool
}

func (a *App) calendarPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	loc, now := orgLocation(org), a.now()
	today := todayIn(now, org)
	d := calendarData{View: "week", CanEdit: currentUser(r).Role.AtLeast(store.RoleStaff), Empty: true}
	if r.URL.Query().Get("view") == "month" {
		d.View = "month"
	}
	anchor, ok := parseDate(r.URL.Query().Get("week") + r.URL.Query().Get("month"))
	if !ok || anchor == "" {
		anchor = today
	}
	d.Anchor = anchor

	var dates []string
	if d.View == "week" {
		start, _ := calendar.WeekStart(anchor)
		for i := 0; i < 7; i++ {
			dates = append(dates, calendar.AddDays(start, i))
		}
		end := dates[6]
		first, _ := calendar.ParseDate(start)
		last, _ := calendar.ParseDate(end)
		switch {
		case first.Year() != last.Year():
			d.Heading = first.Format("Jan 2, 2006") + " – " + last.Format("Jan 2, 2006")
		case first.Month() != last.Month():
			d.Heading = first.Format("Jan 2") + " – " + last.Format("Jan 2, 2006")
		default:
			d.Heading = first.Format("Jan 2") + " – " + last.Format("2, 2006")
		}
		d.PrevURL, d.NextURL = weekURL(calendar.AddDays(start, -7)), weekURL(calendar.AddDays(start, 7))
		d.TodayURL = "/calendar"
	} else {
		weeks, first, _ := calendar.MonthGrid(anchor)
		for _, wk := range weeks {
			dates = append(dates, wk...)
		}
		f, _ := calendar.ParseDate(first)
		d.Heading = f.Format("January 2006")
		d.PrevURL = "/calendar?view=month&month=" + f.AddDate(0, -1, 0).Format("2006-01-02")
		d.NextURL = "/calendar?view=month&month=" + f.AddDate(0, 1, 0).Format("2006-01-02")
		d.TodayURL = "/calendar?view=month"
	}
	d.WeekURL, d.MonthURL = weekURL(anchor), "/calendar?view=month&month="+anchor

	from, err := calendar.Midnight(dates[0], loc)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	to, err := calendar.Midnight(calendar.AddDays(dates[len(dates)-1], 1), loc)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	items, err := a.store.ListCalendar(ctx, from, to, "")
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	byDate := map[string][]itemView{}
	for _, it := range items {
		v := viewItem(it, loc, now)
		byDate[v.Date] = append(byDate[v.Date], v)
	}
	month := ""
	if d.View == "month" {
		month = anchor[:7]
	}
	days := make([]calDay, len(dates))
	for i, ds := range dates {
		t, _ := calendar.ParseDate(ds)
		days[i] = calDay{Date: ds, Label: t.Format("Monday, Jan 2"), Num: t.Day(), Today: ds == today,
			InMonth: month == "" || ds[:7] == month, Items: byDate[ds]}
		if len(days[i].Items) > 0 {
			d.Empty = false
		}
	}
	if d.View == "week" {
		d.Days = days
	} else {
		for i := 0; i < len(days); i += 7 {
			d.Weeks = append(d.Weeks, days[i:i+7])
		}
	}
	a.render(w, r, http.StatusOK, "calendar", Page{Title: "Calendar", Active: "calendar", Org: org, Data: d})
}

// --- create / edit ---

type calendarFormData struct {
	IsNew     bool
	Item      store.CalendarItem
	Kinds     []Option
	Weekdays  []Option
	Repeat    map[string]bool // ticked repeat days
	Animals   []store.Animal
	InSeries  bool // editing an item that has later items in its series
	LaterLeft int  // later items in the series, this one excluded
}

func (a *App) calendarFormPage(w http.ResponseWriter, r *http.Request, status int, d calendarFormData, form, errs map[string]string) {
	ctx := r.Context()
	animals, _, err := a.store.ListAnimals(ctx, store.AnimalFilter{Group: "in_care", Limit: 500})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	if id := d.Item.AnimalID; id != 0 { // keep an animal that has since left
		found := false
		for _, an := range animals {
			found = found || an.ID == id
		}
		if !found {
			if an, err := a.store.AnimalByID(ctx, id); err == nil {
				animals = append(animals, an)
			}
		}
	}
	d.Animals, d.Kinds, d.Weekdays = animals, kindOptions, weekdayOptions
	if d.Repeat == nil {
		d.Repeat = map[string]bool{}
	}
	title := "Add to the calendar"
	if !d.IsNew {
		title = "Edit " + d.Item.Title
	}
	a.render(w, r, status, "calendar_form", Page{Title: title, Active: "calendar", Form: form, Errors: errs, Data: d})
}

func itemToForm(c store.CalendarItem, loc *time.Location) map[string]string {
	f := map[string]string{"kind": c.Kind, "title": c.Title, "date": calendar.Date(c.StartsAt, loc),
		"start": calendar.Clock(c.StartsAt, loc), "end": calendar.Clock(c.EndsAt, loc), "place": c.Place,
		"notes": c.Notes, "animal_id": "", "needed": ""}
	if c.Needed > 0 {
		f["needed"] = strconv.Itoa(c.Needed)
	}
	if c.AnimalID != 0 {
		f["animal_id"] = strconv.FormatInt(c.AnimalID, 10)
	}
	return f
}

// calendarForm is a parsed and checked item form.
type calendarForm struct {
	Item       store.CalendarItem
	Date       string
	Start, End string // HH:MM
	Days       calendar.Weekdays
	Dates      []string // every date to create (new items)
	Until      string
}

func clockValue(s string) string {
	s = strings.TrimSpace(s)
	if len(s) == 8 && s[5] == ':' { // "10:00:00" from browsers with a seconds step
		s = s[:5]
	}
	return s
}

func (a *App) parseCalendarForm(r *http.Request, base store.CalendarItem, isNew bool, loc *time.Location, today string) (calendarForm, map[string]string, map[string]string) {
	form := map[string]string{}
	for _, k := range []string{"kind", "title", "date", "start", "end", "place", "notes", "needed", "animal_id", "until", "scope"} {
		form[k] = strings.TrimSpace(r.PostFormValue(k))
	}
	errs := map[string]string{}
	f := calendarForm{Item: base}
	c := &f.Item
	c.Kind = form["kind"]
	if kindLabels[c.Kind] == "" {
		c.Kind = "shift"
	}
	c.Title, c.Place, c.Notes = form["title"], form["place"], r.PostFormValue("notes")
	if c.Title == "" {
		c.Title = kindLabels[c.Kind]
	}
	if len([]rune(c.Title)) > 120 {
		errs["title"] = "Keep the title under 120 characters."
	}
	if len([]rune(c.Place)) > 120 {
		errs["place"] = "Keep the place under 120 characters."
	}
	if len([]rune(c.Notes)) > 2000 {
		errs["notes"] = "Keep the notes under 2,000 characters."
	}
	c.Needed = 0
	if v := form["needed"]; v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 99 {
			errs["needed"] = "Enter a number from 0 to 99, or leave it empty."
		}
		c.Needed = n
	}
	c.AnimalID = 0
	if id := atoi64(form["animal_id"]); id > 0 {
		if _, err := a.store.AnimalByID(r.Context(), id); err != nil {
			errs["animal_id"] = "That animal no longer exists."
		}
		c.AnimalID = id
	}

	date, ok := parseDate(form["date"])
	if !ok || date == "" {
		errs["date"] = "Pick a date."
	} else if d, _ := calendar.ParseDate(date); d.Year() < 2000 || d.Year() > 2100 {
		errs["date"] = "That date looks wrong."
	}
	f.Date = date
	f.Start, f.End = clockValue(r.PostFormValue("start")), clockValue(r.PostFormValue("end"))
	form["start"], form["end"] = f.Start, f.End
	if _, ok := errs["date"]; !ok {
		start, err1 := calendar.At(date, f.Start, loc)
		end, err2 := calendar.At(date, f.End, loc)
		switch {
		case err1 != nil:
			errs["start"] = "Enter a start time."
		case err2 != nil:
			errs["end"] = "Enter an end time."
		case !end.After(start):
			errs["end"] = "The end time needs to be after the start time."
		}
		c.StartsAt, c.EndsAt = start, end
	}

	if isNew {
		for _, v := range r.PostForm["repeat_day"] {
			if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 6 {
				f.Days = f.Days.With(time.Weekday(n))
			}
		}
		f.Dates = []string{date}
		if f.Days != 0 && len(errs) == 0 {
			until, ok := parseDate(form["until"])
			switch {
			case !ok || until == "":
				errs["until"] = "Pick the last date it repeats on."
			default:
				dates, err := calendar.Occurrences(date, until, f.Days)
				if err != nil {
					errs["until"] = strings.ToUpper(err.Error()[:1]) + err.Error()[1:] + "."
				}
				f.Dates, f.Until = dates, until
			}
		}
	}
	return f, form, errs
}

func (a *App) calendarNewForm(w http.ResponseWriter, r *http.Request) {
	org, err := a.store.Org(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	q := r.URL.Query()
	date, ok := parseDate(q.Get("date"))
	if !ok || date == "" {
		date = todayIn(a.now(), org)
	}
	kind := q.Get("kind")
	if kindLabels[kind] == "" {
		kind = "shift"
	}
	form := map[string]string{"kind": kind, "date": date, "start": "10:00", "end": "14:00",
		"until": calendar.AddDays(date, 7*12), "animal_id": q.Get("animal")}
	if kind == "vet" {
		form["start"], form["end"] = "10:00", "11:00"
	}
	a.calendarFormPage(w, r, http.StatusOK, calendarFormData{IsNew: true, Item: store.CalendarItem{AnimalID: atoi64(q.Get("animal"))}}, form, nil)
}

func (a *App) calendarNewSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	loc, now := orgLocation(org), a.now()
	f, form, errs := a.parseCalendarForm(r, store.CalendarItem{}, true, loc, todayIn(now, org))
	if len(errs) > 0 {
		repeat := map[string]bool{}
		for _, v := range r.PostForm["repeat_day"] {
			repeat[v] = true
		}
		a.calendarFormPage(w, r, http.StatusUnprocessableEntity, calendarFormData{IsNew: true, Item: f.Item, Repeat: repeat}, form, errs)
		return
	}
	u := currentUser(r)
	var firstID int64
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if f.Days != 0 {
			sid, err := a.store.CreateSeries(ctx, tx, int(f.Days), f.Until, u.ID, now)
			if err != nil {
				return err
			}
			f.Item.SeriesID = sid
		}
		for _, d := range f.Dates {
			it := f.Item
			it.StartsAt, _ = calendar.At(d, f.Start, loc)
			it.EndsAt, _ = calendar.At(d, f.End, loc)
			if !it.EndsAt.After(it.StartsAt) { // a clock change made this one empty; skip it
				continue
			}
			id, err := a.store.CreateCalendarItem(ctx, tx, it, u.ID, now)
			if err != nil {
				return err
			}
			if firstID == 0 {
				firstID = id
			}
		}
		summary := fmt.Sprintf("Added %s on %s", f.Item.Title, f.Date)
		if f.Days != 0 {
			summary = fmt.Sprintf("Added %s, %s until %s (%d)", f.Item.Title, f.Days.Label(), f.Until, len(f.Dates))
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionCreate, "calendar", firstID, summary)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	msg := f.Item.Title + " added."
	if len(f.Dates) > 1 {
		msg = fmt.Sprintf("%s added: %d dates, %s until %s.", f.Item.Title, len(f.Dates), f.Days.Label(), dayText(f.Until))
	}
	if f.Item.Kind == "shift" {
		msg += " Now add the people working it."
	}
	a.flash(w, r, msg)
	http.Redirect(w, r, itemURL(firstID), http.StatusSeeOther)
}

func dayText(date string) string {
	t, err := calendar.ParseDate(date)
	if err != nil {
		return date
	}
	return t.Format("Jan 2, 2006")
}

func (a *App) loadItem(w http.ResponseWriter, r *http.Request) (store.CalendarItem, bool) {
	id, ok := pathID(r)
	if !ok {
		a.notFound(w, r)
		return store.CalendarItem{}, false
	}
	c, err := a.store.CalendarItemByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return c, false
	}
	if err != nil {
		a.serverError(w, r, err)
		return c, false
	}
	return c, true
}

// laterInSeries returns this item and every later one in its series (just
// this one when it isn't in a series).
func (a *App) laterInSeries(r *http.Request, q store.Querier, c store.CalendarItem) ([]store.CalendarItem, error) {
	if c.SeriesID == 0 {
		return []store.CalendarItem{c}, nil
	}
	return a.store.SeriesFrom(r.Context(), q, c.SeriesID, c.StartsAt)
}

func (a *App) calendarEditForm(w http.ResponseWriter, r *http.Request) {
	c, ok := a.loadItem(w, r)
	if !ok {
		return
	}
	org, err := a.store.Org(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	later, err := a.laterInSeries(r, a.store.DB, c)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	form := itemToForm(c, orgLocation(org))
	form["scope"] = "one"
	a.calendarFormPage(w, r, http.StatusOK, calendarFormData{Item: c, InSeries: len(later) > 1, LaterLeft: len(later) - 1}, form, nil)
}

func (a *App) calendarEditSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, ok := a.loadItem(w, r)
	if !ok {
		return
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	loc, now := orgLocation(org), a.now()
	f, form, errs := a.parseCalendarForm(r, c, false, loc, todayIn(now, org))
	later, err := a.laterInSeries(r, a.store.DB, c)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	if len(errs) > 0 {
		a.calendarFormPage(w, r, http.StatusUnprocessableEntity, calendarFormData{Item: f.Item, InSeries: len(later) > 1, LaterLeft: len(later) - 1}, form, errs)
		return
	}
	targets := []store.CalendarItem{c}
	if form["scope"] == "later" && len(later) > 1 {
		targets = later
	}
	u := currentUser(r)
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		for _, t := range targets {
			it := f.Item
			it.ID = t.ID
			if t.ID != c.ID { // later items keep their own dates and take the new times
				d := calendar.Date(t.StartsAt, loc)
				it.StartsAt, _ = calendar.At(d, f.Start, loc)
				it.EndsAt, _ = calendar.At(d, f.End, loc)
				if !it.EndsAt.After(it.StartsAt) {
					continue
				}
			}
			if err := a.store.UpdateCalendarItem(ctx, tx, it, now); err != nil {
				return err
			}
		}
		summary := fmt.Sprintf("Edited %s on %s", f.Item.Title, f.Date)
		if len(targets) > 1 {
			summary += fmt.Sprintf(" and %d later", len(targets)-1)
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "calendar", c.ID, summary)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	msg := "Saved."
	if len(targets) > 1 {
		msg = fmt.Sprintf("Saved this one and %d later.", len(targets)-1)
	}
	a.flash(w, r, msg)
	http.Redirect(w, r, itemURL(c.ID), http.StatusSeeOther)
}

func (a *App) calendarDelete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, ok := a.loadItem(w, r)
	if !ok {
		return
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	targets := []store.CalendarItem{c}
	if r.PostFormValue("scope") == "later" {
		if targets, err = a.laterInSeries(r, a.store.DB, c); err != nil {
			a.serverError(w, r, err)
			return
		}
	}
	u, now := currentUser(r), a.now()
	date := calendar.Date(c.StartsAt, orgLocation(org))
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		for _, t := range targets {
			if err := a.store.DeleteCalendarItem(ctx, tx, t.ID); err != nil {
				return err
			}
		}
		summary := fmt.Sprintf("Deleted %s on %s", c.Title, date)
		if len(targets) > 1 {
			summary += fmt.Sprintf(" and %d later", len(targets)-1)
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionDelete, "calendar", c.ID, summary)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	msg := c.Title + " deleted."
	if len(targets) > 1 {
		msg = fmt.Sprintf("%s deleted: %d dates.", c.Title, len(targets))
	}
	a.flash(w, r, msg)
	http.Redirect(w, r, weekURL(date), http.StatusSeeOther)
}

// --- item page, people and attendance ---

type assignView struct {
	store.Assignment
	Hours string
	Mine  bool
}

type calendarItemData struct {
	Item       itemView
	People     []assignView
	CanEdit    bool
	Picker     personPickerData
	LaterLeft  int
	RepeatText string
	OnIt       bool // the viewer is assigned
	Unmarked   int
}

func (a *App) calendarItemPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, ok := a.loadItem(w, r)
	if !ok {
		return
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	loc, now, u := orgLocation(org), a.now(), currentUser(r)
	d := calendarItemData{Item: viewItem(c, loc, now), CanEdit: u.Role.AtLeast(store.RoleStaff),
		Picker: personPickerData{Field: "person_id", Label: "Add someone", AllowNew: true,
			Hint: "Search your people, or add someone new. New people are added as volunteers."}}
	if c.SeriesID != 0 {
		d.RepeatText = fmt.Sprintf("Repeats %s until %s.", calendar.Weekdays(c.SeriesDays).Label(), dayText(c.SeriesUntil))
		later, err := a.laterInSeries(r, a.store.DB, c)
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		d.LaterLeft = len(later) - 1
	}
	me, err := a.store.PersonIDForUser(ctx, u.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	people, err := a.store.Assignments(ctx, c.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	for _, p := range people {
		v := assignView{Assignment: p, Mine: me != 0 && p.Person.ID == me}
		if p.Minutes != nil {
			v.Hours = hoursText(*p.Minutes)
		}
		if p.Attended == nil {
			d.Unmarked++
		}
		d.OnIt = d.OnIt || v.Mine
		d.People = append(d.People, v)
	}
	a.render(w, r, http.StatusOK, "calendar_item", Page{Title: c.Title, Active: "calendar", Org: org, Data: d})
}

func (a *App) calendarAssign(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, ok := a.loadItem(w, r)
	if !ok {
		return
	}
	back := itemURL(c.ID) + "#people"
	choice, problem := a.readPersonChoice(r, "person_id")
	if problem == "" && choice.Empty() {
		problem = "Pick someone from the search, or add someone new."
	}
	if problem != "" {
		a.flash(w, r, problem)
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	u, now := currentUser(r), a.now()
	tag := ""
	if choice.New != nil {
		tag = "volunteer"
	}
	var name string
	added := 0
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		pid, err := a.resolvePerson(r, tx, choice, tag, todayIn(now, org), u.ID)
		if err != nil {
			return err
		}
		if name, err = a.store.PersonName(ctx, tx, pid); err != nil {
			return err
		}
		targets := []store.CalendarItem{c}
		if r.PostFormValue("later") == "1" {
			if targets, err = a.laterInSeries(r, tx, c); err != nil {
				return err
			}
		}
		for _, t := range targets {
			ok, err := a.store.Assign(ctx, tx, t.ID, pid)
			if err != nil {
				return err
			}
			if ok {
				added++
			}
		}
		date := calendar.Date(c.StartsAt, orgLocation(org))
		summary := fmt.Sprintf("Put %s on %s, %s", name, c.Title, date)
		if len(targets) > 1 {
			summary += fmt.Sprintf(" and later dates (%d in all)", added)
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionCreate, "assignment", c.ID, summary)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	switch {
	case added == 0:
		a.flash(w, r, name+" was already on it.")
	case added > 1:
		a.flash(w, r, fmt.Sprintf("%s added to %d dates.", name, added))
	default:
		a.flash(w, r, name+" added.")
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (a *App) calendarUnassign(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, ok := a.loadItem(w, r)
	if !ok {
		return
	}
	pid := atoi64(r.PostFormValue("person_id"))
	u, now := currentUser(r), a.now()
	var name string
	removed := 0
	err := a.store.InTx(ctx, func(tx *sql.Tx) error {
		var err error
		if name, err = a.store.PersonName(ctx, tx, pid); err != nil {
			return err
		}
		targets := []store.CalendarItem{c}
		if r.PostFormValue("scope") == "later" {
			if targets, err = a.laterInSeries(r, tx, c); err != nil {
				return err
			}
		}
		for _, t := range targets {
			ok, err := a.store.Unassign(ctx, tx, t.ID, pid)
			if err != nil {
				return err
			}
			if ok {
				removed++
			}
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionDelete, "assignment", c.ID,
			fmt.Sprintf("Took %s off %s (%d)", name, c.Title, removed))
	})
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	switch {
	case removed == 0:
		a.flash(w, r, name+" has hours recorded here, so they stay on it. Clear their attendance first.")
	case removed > 1:
		a.flash(w, r, fmt.Sprintf("%s taken off %d dates.", name, removed))
	default:
		a.flash(w, r, name+" taken off.")
	}
	http.Redirect(w, r, itemURL(c.ID)+"#people", http.StatusSeeOther)
}

// itemMinutes is the time credited for attending an item, at most a day.
func itemMinutes(c store.CalendarItem) int {
	m := int(c.Duration() / time.Minute)
	if m > 1440 {
		m = 1440
	}
	return m
}

func (a *App) calendarAttendance(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, ok := a.loadItem(w, r)
	if !ok {
		return
	}
	back := itemURL(c.ID) + "#people"
	fail := func(msg string) {
		a.flash(w, r, msg)
		http.Redirect(w, r, back, http.StatusSeeOther)
	}
	now := a.now()
	if c.StartsAt.After(now) {
		fail("Attendance can be marked once it has started.")
		return
	}
	pid := atoi64(r.PostFormValue("person_id"))
	var attended *bool
	var minutes *int
	switch r.PostFormValue("attended") {
	case "1":
		yes, m := true, itemMinutes(c)
		if v := r.PostFormValue("hours"); strings.TrimSpace(v) != "" {
			var ok bool
			if m, ok = parseHours(v); !ok {
				fail("Enter hours as a number from 0 to 24, like 3.5.")
				return
			}
		}
		attended, minutes = &yes, &m
	case "0":
		no := false
		attended = &no
	}
	u := currentUser(r)
	var name string
	err := a.store.InTx(ctx, func(tx *sql.Tx) error {
		var err error
		if name, err = a.store.PersonName(ctx, tx, pid); err != nil {
			return err
		}
		if err := a.store.SetAttendance(ctx, tx, c.ID, pid, attended, minutes, u.ID, now); err != nil {
			return err
		}
		summary := name + " came to " + c.Title
		switch {
		case attended == nil:
			summary = "Cleared attendance for " + name + " at " + c.Title
		case !*attended:
			summary = name + " didn't come to " + c.Title
		default:
			summary += fmt.Sprintf(" (%s h)", hoursText(*minutes))
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "assignment", c.ID, summary)
	})
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// calendarAttendanceAll marks everyone not yet marked as having come.
func (a *App) calendarAttendanceAll(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, ok := a.loadItem(w, r)
	if !ok {
		return
	}
	now := a.now()
	back := itemURL(c.ID) + "#people"
	if r.PostFormValue("return") == "today" {
		back = "/#schedule"
	}
	if c.StartsAt.After(now) {
		a.flash(w, r, "Attendance can be marked once it has started.")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	people, err := a.store.Assignments(ctx, c.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	u, yes, m := currentUser(r), true, itemMinutes(c)
	n := 0
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		for _, p := range people {
			if p.Attended != nil {
				continue
			}
			if err := a.store.SetAttendance(ctx, tx, c.ID, p.Person.ID, &yes, &m, u.ID, now); err != nil {
				return err
			}
			n++
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "assignment", c.ID,
			fmt.Sprintf("Marked %d as came to %s (%s h each)", n, c.Title, hoursText(m)))
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, fmt.Sprintf("Marked %d %s as came: %s hours each.", n, map[bool]string{true: "person", false: "people"}[n == 1], hoursText(m)))
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// --- volunteer hours ---

type hoursData struct {
	Year     int
	Years    []int
	Rows     []hoursRow
	Total    string
	Shifts   int
	People   int
	Awaiting []itemView
}

type hoursRow struct {
	store.Hours
	HoursText string
}

func (a *App) calendarHours(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	loc, now := orgLocation(org), a.now()
	this := now.In(loc).Year()
	year, err := strconv.Atoi(r.URL.Query().Get("year"))
	if err != nil || year < this-20 || year > this+1 {
		year = this
	}
	from := time.Date(year, 1, 1, 0, 0, 0, 0, loc)
	rows, err := a.store.HoursByPerson(ctx, from, from.AddDate(1, 0, 0))
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	d := hoursData{Year: year, People: len(rows)}
	for y := this; y >= this-4; y-- {
		d.Years = append(d.Years, y)
	}
	total := 0
	for _, h := range rows {
		total += h.Minutes
		d.Shifts += h.Shifts
		d.Rows = append(d.Rows, hoursRow{Hours: h, HoursText: hoursText(h.Minutes)})
	}
	d.Total = hoursText(total)
	awaiting, err := a.store.AwaitingAttendance(ctx, from, now)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	for _, it := range awaiting {
		if it.StartsAt.Before(from.AddDate(1, 0, 0)) {
			d.Awaiting = append(d.Awaiting, viewItem(it, loc, now))
		}
	}
	a.render(w, r, http.StatusOK, "calendar_hours", Page{Title: "Volunteer hours", Active: "calendar", Org: org, Data: d})
}

// newItemURL links to the add form prefilled for a kind, date and animal.
func newItemURL(kind, date string, animalID int64) string {
	v := url.Values{}
	if kind != "" {
		v.Set("kind", kind)
	}
	if date != "" {
		v.Set("date", date)
	}
	if animalID != 0 {
		v.Set("animal", strconv.FormatInt(animalID, 10))
	}
	return "/calendar/new?" + v.Encode()
}
