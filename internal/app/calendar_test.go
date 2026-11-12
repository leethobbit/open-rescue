package app

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
)

func nyNow(t *testing.T) (time.Time, *time.Location) {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York") // the harness rescue's time zone
	if err != nil {
		t.Skip("no tzdata")
	}
	return time.Now().In(loc), loc
}

func (h *harness) allItems() []store.CalendarItem {
	h.t.Helper()
	now := time.Now()
	items, err := h.app.store.ListCalendar(context.Background(), now.AddDate(-1, 0, 0), now.AddDate(1, 0, 0), "")
	if err != nil {
		h.t.Fatal(err)
	}
	return items
}

func (h *harness) assigned(itemID int64) []store.Assignment {
	h.t.Helper()
	list, err := h.app.store.Assignments(context.Background(), itemID)
	if err != nil {
		h.t.Fatal(err)
	}
	return list
}

func itemIDFrom(t *testing.T, location string) int64 {
	t.Helper()
	n, err := strconv.ParseInt(strings.TrimPrefix(location, "/calendar/"), 10, 64)
	if err != nil {
		t.Fatalf("not an item URL: %q", location)
	}
	return n
}

// The M7 exit check: a weekly shift with three volunteers, and their hours.
func TestRecurringShiftWithVolunteersAndHours(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	now, _ := nyNow(t)
	first := now.AddDate(0, 0, -14)
	wd := strconv.Itoa(int(first.Weekday()))

	r := h.post(admin, "/calendar/new", url.Values{"kind": {"shift"}, "title": {"Weekly cleaning"},
		"date": {first.Format("2006-01-02")}, "start": {"10:00"}, "end": {"14:00"}, "needed": {"3"},
		"repeat_day": {wd}, "until": {now.AddDate(0, 0, 14).Format("2006-01-02")}})
	expect(t, r, http.StatusSeeOther, "")
	firstID := itemIDFrom(t, r.location)
	items := h.allItems()
	if len(items) != 5 {
		t.Fatalf("weekly repeat made %d items, want 5", len(items))
	}
	for _, it := range items {
		if it.SeriesID == 0 || it.Duration() != 4*time.Hour || it.Needed != 3 {
			t.Fatalf("bad item %+v", it)
		}
	}

	// Three volunteers: one with a login, one existing person, one added inline.
	vol := h.inviteAs(admin, "vol@example.org", store.RoleVolunteer)
	volPerson := h.personByName("vol@example.org")
	h.post(admin, "/people/new", url.Values{"first_name": {"Riley"}, "last_name": {"Park"}, "tag_volunteer": {"1"}, "active": {"1"}})
	riley := h.personByName("Riley")
	page := "/calendar/" + id(firstID)
	expect(t, h.post(admin, page+"/assign", url.Values{"person_id": {id(volPerson.ID)}, "later": {"1"}}), http.StatusSeeOther, page+"#people")
	expect(t, h.post(admin, page+"/assign", url.Values{"person_id": {id(riley.ID)}, "later": {"1"}}), http.StatusSeeOther, "")
	expect(t, h.post(admin, page+"/assign", url.Values{"person_id_new_first": {"Sam"}, "person_id_new_last": {"Lee"}, "later": {"1"}}), http.StatusSeeOther, "")
	if sam := h.personByName("Sam"); !sam.HasTag("volunteer") {
		t.Error("someone added on a shift should become a volunteer")
	}
	for _, it := range h.allItems() {
		if it.Assigned != 3 || it.Short() != 0 {
			t.Fatalf("item on %s has %d people, want 3", it.StartsAt, it.Assigned)
		}
	}
	// Assigning again is harmless.
	h.post(admin, page+"/assign", url.Values{"person_id": {id(riley.ID)}})
	if n := len(h.assigned(firstID)); n != 3 {
		t.Errorf("re-assigning duplicated: %d", n)
	}

	// Two weeks ago: everyone came; Riley left early.
	expect(t, h.post(admin, page+"/attendance/all", url.Values{}), http.StatusSeeOther, page+"#people")
	expect(t, h.post(admin, page+"/attendance", url.Values{"person_id": {id(riley.ID)}, "attended": {"1"}, "hours": {"2.5"}}),
		http.StatusSeeOther, "")
	hours := h.get(admin, "/calendar/hours?year="+strconv.Itoa(first.Year()))
	if !strings.Contains(hours.body, "10.5 hours") || !strings.Contains(hours.body, "Riley Park") {
		t.Errorf("hours page should total 4 + 4 + 2.5 = 10.5 hours\n%.2000s", hours.body)
	}
	if p := h.get(admin, "/people/"+id(riley.ID)); !strings.Contains(p.body, "Came · 2.5 h") {
		t.Error("Riley's page should show the shift and hours")
	}

	// Recorded hours can't be removed by taking someone off the shift.
	h.post(admin, page+"/unassign", url.Values{"person_id": {id(riley.ID)}, "scope": {"one"}})
	if n := len(h.assigned(firstID)); n != 3 {
		t.Error("unassigning removed someone with recorded hours")
	}
	// Taking Riley off the third date and every later one leaves the first two alone.
	third := h.allItems()[2]
	h.post(admin, "/calendar/"+id(third.ID)+"/unassign", url.Values{"person_id": {id(riley.ID)}, "scope": {"later"}})
	for i, it := range h.allItems() {
		want := 3
		if i >= 2 {
			want = 2
		}
		if it.Assigned != want {
			t.Errorf("item %d has %d people, want %d", i, it.Assigned, want)
		}
	}

	// Last week's shift is waiting for attendance; staff are nudged on Today.
	if r := h.get(admin, "/"); !strings.Contains(r.body, "Who came?") || !strings.Contains(r.body, "Weekly cleaning") {
		t.Error("Today should ask staff who came to last week's shift")
	}
	// The volunteer sees their own shifts, can read the calendar, but can't change it.
	if r := h.get(vol, "/"); !strings.Contains(r.body, "Your shifts") {
		t.Error("volunteer's Today should list their shifts")
	}
	expect(t, h.get(vol, "/calendar"), http.StatusOK, "")
	if r := h.get(vol, page); !strings.Contains(r.body, "You're on this shift") {
		t.Error("volunteer should see they're on the shift")
	}
	expect(t, h.post(vol, "/calendar/new", url.Values{"date": {now.Format("2006-01-02")}}), http.StatusForbidden, "")
	expect(t, h.post(vol, page+"/attendance/all", url.Values{}), http.StatusForbidden, "")
	expect(t, h.get(vol, "/calendar/hours"), http.StatusForbidden, "")
}

func TestCalendarSeriesEditDeleteAndRules(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	now, loc := nyNow(t)
	start := now.AddDate(0, 0, 1)
	day := start.Format("2006-01-02")
	base := url.Values{"kind": {"event"}, "title": {"Adoption day"}, "date": {day}, "start": {"10:00"}, "end": {"15:00"}}

	with := func(extra url.Values) url.Values {
		v := url.Values{}
		for k, vs := range base {
			v[k] = vs
		}
		for k, vs := range extra {
			v[k] = vs
		}
		return v
	}
	// Rules.
	if r := h.post(admin, "/calendar/new", with(url.Values{"end": {"09:00"}})); r.status != http.StatusUnprocessableEntity ||
		!strings.Contains(r.body, "end time needs to be after") {
		t.Errorf("end before start should be refused, got %d", r.status)
	}
	if r := h.post(admin, "/calendar/new", with(url.Values{"repeat_day": {"6"}, "until": {""}})); r.status != http.StatusUnprocessableEntity ||
		!strings.Contains(r.body, "last date it repeats") {
		t.Errorf("a repeat needs an end date, got %d", r.status)
	}
	if r := h.post(admin, "/calendar/new", with(url.Values{"repeat_day": {"6"}, "until": {now.AddDate(2, 0, 0).Format("2006-01-02")}})); r.status != http.StatusUnprocessableEntity {
		t.Errorf("a repeat over a year should be refused, got %d", r.status)
	}
	if len(h.allItems()) != 0 {
		t.Fatal("refused forms created items")
	}

	// Three weekly dates starting tomorrow.
	r := h.post(admin, "/calendar/new", with(url.Values{"repeat_day": {strconv.Itoa(int(start.Weekday()))},
		"until": {start.AddDate(0, 0, 14).Format("2006-01-02")}}))
	expect(t, r, http.StatusSeeOther, "")
	items := h.allItems()
	if len(items) != 3 {
		t.Fatalf("got %d items, want 3", len(items))
	}

	// Attendance can't be marked before it starts.
	p := h.post(admin, "/people/new", url.Values{"first_name": {"Early"}, "active": {"1"}})
	_ = p
	early := h.personByName("Early")
	h.post(admin, "/calendar/"+id(items[0].ID)+"/assign", url.Values{"person_id": {id(early.ID)}})
	h.post(admin, "/calendar/"+id(items[0].ID)+"/attendance", url.Values{"person_id": {id(early.ID)}, "attended": {"1"}})
	if a := h.assigned(items[0].ID); len(a) != 1 || a[0].Attended != nil {
		t.Error("attendance was marked for a future item")
	}

	// Edit the second date and every later one: new times and title; dates stay.
	second := "/calendar/" + id(items[1].ID)
	expect(t, h.post(admin, second+"/edit", with(url.Values{"title": {"Adoption day (new hours)"}, "date": {items[1].StartsAt.In(loc).Format("2006-01-02")},
		"start": {"09:00"}, "end": {"12:30"}, "scope": {"later"}})), http.StatusSeeOther, second)
	items = h.allItems()
	if items[0].Title != "Adoption day" || items[0].StartsAt.In(loc).Format("15:04") != "10:00" {
		t.Errorf("the first date changed: %s %s", items[0].Title, items[0].StartsAt.In(loc))
	}
	for _, it := range items[1:] {
		if it.Title != "Adoption day (new hours)" || it.StartsAt.In(loc).Format("15:04") != "09:00" || it.Duration() != 3*time.Hour+30*time.Minute {
			t.Errorf("later date not updated: %s %s", it.Title, it.StartsAt.In(loc))
		}
	}
	if d := items[2].StartsAt.In(loc).Format("2006-01-02"); d != start.AddDate(0, 0, 14).Format("2006-01-02") {
		t.Errorf("a later date moved to %s", d)
	}

	// Calendar views render the items.
	if w := h.get(admin, "/calendar?week="+day); !strings.Contains(w.body, "Adoption day") || !strings.Contains(w.body, "10:00 AM – 3:00 PM") {
		t.Error("week view should list the item with local times")
	} else if strings.Contains(w.body, "A-00000") {
		t.Error("an item without an animal showed a made-up animal tag")
	}
	if m := h.get(admin, "/calendar?view=month&month="+day); !strings.Contains(m.body, "10:00 Adoption day") {
		t.Error("month view should show the item")
	}

	// Delete just the last one, then the first and everything after it.
	expect(t, h.post(admin, "/calendar/"+id(items[2].ID)+"/delete", url.Values{"scope": {"one"}}), http.StatusSeeOther, "")
	if n := len(h.allItems()); n != 2 {
		t.Fatalf("after deleting one: %d left", n)
	}
	expect(t, h.post(admin, "/calendar/"+id(items[0].ID)+"/delete", url.Values{"scope": {"later"}}), http.StatusSeeOther, "")
	if n := len(h.allItems()); n != 0 {
		t.Fatalf("after deleting the rest: %d left", n)
	}
	expect(t, h.get(admin, "/calendar/"+id(items[0].ID)), http.StatusNotFound, "")
}

func TestVetAppointmentShowsOnAnimal(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	now, _ := nyNow(t)
	an := h.addAnimal("Pickles", "medical_hold")
	r := h.get(admin, "/animals/"+id(an))
	if !strings.Contains(r.body, "/calendar/new?animal="+id(an)+"&amp;kind=vet") {
		t.Fatal("animal page should link to booking a vet appointment")
	}
	expect(t, h.post(admin, "/calendar/new", url.Values{"kind": {"vet"}, "date": {now.AddDate(0, 0, 3).Format("2006-01-02")},
		"start": {"11:00"}, "end": {"11:30"}, "animal_id": {id(an)}, "place": {"Exotics Vet Clinic"}}), http.StatusSeeOther, "")
	if r := h.get(admin, "/animals/"+id(an)); !strings.Contains(r.body, "Vet appointment") || !strings.Contains(r.body, "Exotics Vet Clinic") {
		t.Error("the appointment should show on the animal's page")
	}
}
