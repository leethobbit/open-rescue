package app

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
)

func TestTreatmentDosesOnTodayGiveSkipStop(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	ctx := context.Background()
	an := h.addAnimal("Wheezy", "medical_hold")
	vol := h.inviteAs(admin, "vol@example.org", store.RoleVolunteer)

	// Volunteers can't prescribe.
	expect(t, h.post(vol, "/animals/"+id(an)+"/treatments", url.Values{"drug": {"Baytril"}}), http.StatusForbidden, "")

	// Exit check: a 10-day Baytril course, twice a day, first dose now.
	expect(t, h.post(admin, "/animals/"+id(an)+"/treatments", url.Values{"drug": {"Baytril"}, "dose": {"0.1 ml"},
		"route": {"injection"}, "frequency": {"12"}, "days": {"10"}}), http.StatusSeeOther, "/animals/"+id(an)+"#medical")
	ts, _ := h.app.store.TreatmentsFor(ctx, an)
	if len(ts) != 1 || ts[0].DosesTotal != 20 || ts[0].Pending != 20 {
		t.Fatalf("treatment = %+v, want 20 pending doses", ts)
	}

	r := h.get(vol, "/")
	meds := section(r.body, "meds")
	if !strings.Contains(meds, "Baytril") || !strings.Contains(meds, "Wheezy") {
		t.Fatalf("the first dose should be on Today:\n%s", meds)
	}
	doses, _ := h.app.store.DosesFor(ctx, ts[0].ID)

	// A volunteer gives the first dose from Today; a second tap doesn't double-count.
	expect(t, h.post(vol, "/doses/"+id(doses[0].ID)+"/give", url.Values{"return": {"today"}}), http.StatusSeeOther, "/#meds")
	expect(t, h.post(vol, "/doses/"+id(doses[0].ID)+"/give", url.Values{"return": {"today"}}), http.StatusSeeOther, "/#meds")
	// Check the given dose by ID: before local noon the next dose (12 hours
	// later) is still due today, so "Baytril" can rightly still be listed.
	if r := h.get(vol, "/"); strings.Contains(section(r.body, "meds"), "/doses/"+id(doses[0].ID)+"/give") {
		t.Error("given dose still listed on Today")
	}
	expect(t, h.post(vol, "/doses/"+id(doses[1].ID)+"/skip", url.Values{"note": {"Refused the syringe"}}), http.StatusSeeOther, "")
	ts, _ = h.app.store.TreatmentsFor(ctx, an)
	if ts[0].Given != 1 || ts[0].Skipped != 1 || ts[0].Pending != 18 {
		t.Errorf("after give+skip: given=%d skipped=%d pending=%d", ts[0].Given, ts[0].Skipped, ts[0].Pending)
	}

	// The profile shows the course; volunteers can't stop it, staff can.
	r = h.get(vol, "/animals/"+id(an))
	if !strings.Contains(r.body, "1 of 20 given, 1 skipped") || strings.Contains(r.body, "Stop this treatment") {
		t.Error("volunteer view of the treatment is wrong")
	}
	expect(t, h.post(vol, "/treatments/"+id(ts[0].ID)+"/stop", url.Values{}), http.StatusForbidden, "")
	expect(t, h.post(admin, "/treatments/"+id(ts[0].ID)+"/stop", url.Values{}), http.StatusSeeOther, "")
	ts, _ = h.app.store.TreatmentsFor(ctx, an)
	if ts[0].Pending != 0 || ts[0].Given != 1 || ts[0].StoppedAt == "" {
		t.Errorf("stop should remove pending doses and keep history: %+v", ts[0])
	}
}

func TestExamClearsQuarantineAndLogsWeight(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	ctx := context.Background()
	an := h.addAnimal("Patch", "quarantine")
	nextWeek := time.Now().AddDate(0, 0, 5).Format("2006-01-02")

	expect(t, h.post(admin, "/animals/"+id(an)+"/exams", url.Values{"examiner": {"Dr. Lee"}, "weight": {"1200"},
		"weight_unit": {"g"}, "assessment": {"Healthy, mites cleared"}, "vet_cleared": {"1"}, "set_available": {"1"},
		"next_check_date": {nextWeek}}), http.StatusSeeOther, "/animals/"+id(an)+"#medical")
	got, _ := h.app.store.AnimalByID(ctx, an)
	if got.Status != "available" {
		t.Errorf("status = %s, want available after vet clearance", got.Status)
	}
	if got.LastWeightG == nil || *got.LastWeightG != 1200 {
		t.Error("exam weight should be logged as a weight")
	}
	r := h.get(admin, "/medical")
	if !strings.Contains(section(r.body, "checks"), "Patch") {
		t.Error("recheck due this week missing from the Medical page")
	}
	r = h.get(admin, "/animals/"+id(an))
	if !strings.Contains(r.body, "Vet cleared") || !strings.Contains(r.body, "Dr. Lee") {
		t.Error("exam not shown on the profile")
	}
	// An empty exam is refused.
	h.post(admin, "/animals/"+id(an)+"/exams", url.Values{})
	if exams, _ := h.app.store.ExamsFor(ctx, an, 10); len(exams) != 1 {
		t.Errorf("exams = %d, want 1", len(exams))
	}
}

func TestRecurringCareFromSpeciesDefaults(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	ctx := context.Background()
	cat := h.speciesByKey("domestic-cat")
	h.app.store.SetSpeciesActive(ctx, h.app.store.DB, cat.ID, true, time.Now())
	defaults, _ := h.app.store.SpeciesRecurring(ctx, cat.ID)
	if len(defaults) == 0 {
		t.Skip("the cat library entry has no recurring care")
	}

	today := time.Now().Format("2006-01-02")
	expect(t, h.post(admin, "/animals/new", url.Values{"species_id": {id(cat.ID)}, "name": {"Mittens"},
		"intake_date": {time.Now().AddDate(0, 0, -1).Format("2006-01-02")}, "intake_type": {"stray"}, "status": {"quarantine"}}),
		http.StatusSeeOther, "")
	list, _, _ := h.app.store.ListAnimals(ctx, store.AnimalFilter{Query: "Mittens"})
	rec, _ := h.app.store.RecurringFor(ctx, list[0].ID)
	if len(rec) != len(defaults) {
		t.Fatalf("recurring = %d, want %d from species defaults", len(rec), len(defaults))
	}

	r := h.get(admin, "/")
	if !strings.Contains(section(r.body, "recurring"), rec[0].Name) {
		t.Error("recurring care due should show on Today for staff")
	}
	vol := h.inviteAs(admin, "vol@example.org", store.RoleVolunteer)
	if r := h.get(vol, "/"); strings.Contains(r.body, `id="recurring"`) {
		t.Error("volunteers shouldn't see recurring care on Today")
	}
	expect(t, h.get(vol, "/medical"), http.StatusForbidden, "")

	expect(t, h.post(admin, "/recurring/"+id(rec[0].ID)+"/done", url.Values{"return": {"today"}}), http.StatusSeeOther, "/#meds")
	done, _ := h.app.store.RecurringByID(ctx, rec[0].ID)
	want := time.Now().AddDate(0, 0, done.IntervalDays).Format("2006-01-02")
	if done.LastDone != today || done.NextDue != want {
		t.Errorf("after done: last=%s next=%s, want %s / %s", done.LastDone, done.NextDue, today, want)
	}
}
