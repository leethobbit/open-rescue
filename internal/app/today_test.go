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

// addAnimal inserts an in-care ball python directly through the store.
func (h *harness) addAnimal(name, status string) int64 {
	h.t.Helper()
	ctx := context.Background()
	bp := h.speciesByKey("ball-python")
	id, err := h.app.store.CreateAnimal(ctx, h.app.store.DB, store.Animal{
		Name: name, SpeciesID: bp.ID, Sex: "unknown", LifeStage: "adult",
		IntakeDate: time.Now().AddDate(0, 0, -90).Format("2006-01-02"), IntakeType: "stray",
		IntakeCondition: "unknown", Status: status,
	}, 0, time.Now())
	if err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *harness) logAt(animalID int64, kind string, daysAgo int, weightG int) {
	h.t.Helper()
	at := time.Now().Add(-time.Duration(daysAgo) * 24 * time.Hour)
	if _, err := h.app.store.AddCareLog(context.Background(), h.app.store.DB, store.CareLog{
		AnimalID: animalID, Kind: kind, OccurredAt: at, FoodItem: map[string]string{"fed": "Small rat (F/T)"}[kind],
		WeightG: weightG,
	}, time.Now()); err != nil {
		h.t.Fatal(err)
	}
}

func section(body, id string) string {
	i := strings.Index(body, `id="`+id+`"`)
	if i < 0 {
		return ""
	}
	rest := body[i:]
	if j := strings.Index(rest, "</section>"); j >= 0 {
		return rest[:j]
	}
	return rest
}

func TestTodayFeedingAlertsAndHolds(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	ctx := context.Background()

	hungry := h.addAnimal("Hungry", "available") // ball python adults: every 14 days
	h.logAt(hungry, "fed", 20, 0)                // 6 days overdue
	h.logAt(hungry, "refused", 13, 0)            // three refusals in a row since
	h.logAt(hungry, "refused", 6, 0)
	h.logAt(hungry, "refused", 1, 0)

	fine := h.addAnimal("Fine", "quarantine")
	h.logAt(fine, "fed", 2, 0)
	h.logAt(fine, "weight", 10, 1000)
	h.logAt(fine, "weight", 0, 880) // 12% loss

	sleepy := h.addAnimal("Sleepy", "available")
	h.logAt(sleepy, "fed", 60, 0)
	if err := h.app.store.SetAnimalBrumating(ctx, h.app.store.DB, sleepy, true, time.Now()); err != nil {
		t.Fatal(err)
	}

	r := h.get(admin, "/")
	expect(t, r, http.StatusOK, "")
	feeding := section(r.body, "feeding")
	if !strings.Contains(feeding, "Hungry") || !strings.Contains(feeding, "Overdue by 6 days") {
		t.Errorf("feeding section should list Hungry as 6 days overdue:\n%s", feeding)
	}
	if strings.Contains(feeding, "Fine") || strings.Contains(feeding, "Sleepy") {
		t.Error("recently fed and brumating animals must not be listed as due")
	}
	if !strings.Contains(feeding, "1 brumating") {
		t.Error("brumating count missing")
	}

	attention := section(r.body, "attention")
	if !strings.Contains(attention, "Refused food 3 times in a row") {
		t.Errorf("refusal streak alert missing:\n%s", attention)
	}
	if !strings.Contains(attention, "Lost 12% of its weight (1 kg → 880 g)") {
		t.Errorf("weight loss alert missing:\n%s", attention)
	}

	holds := section(r.body, "holds")
	if !strings.Contains(holds, "Fine") || strings.Contains(holds, "Hungry") {
		t.Error("quarantine list wrong")
	}

	// One tap from Today logs the feeding and returns to Today.
	expect(t, h.post(admin, "/animals/"+id(hungry)+"/log", url.Values{"kind": {"fed"},
		"food_item": {"Small rat (F/T)"}, "return": {"today"}}), http.StatusSeeOther, "/#feeding")
	r = h.get(admin, "/")
	if strings.Contains(section(r.body, "feeding"), "Hungry") {
		t.Error("Hungry still due after being fed")
	}
	if strings.Contains(section(r.body, "attention"), "Refused food") {
		t.Error("refusal streak should reset after a feeding")
	}

	// Volunteers get the same care view, without the admin checklist.
	vol := h.inviteAs(admin, "vol@example.org", store.RoleVolunteer)
	r = h.get(vol, "/")
	if !strings.Contains(r.body, `id="attention"`) || strings.Contains(r.body, "Getting started") {
		t.Error("volunteer Today view wrong")
	}
}

func TestWeightUnitsSetting(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	an := h.addAnimal("Scale", "available")
	h.logAt(an, "weight", 0, 1000)
	if r := h.get(admin, "/animals/"+id(an)); !strings.Contains(r.body, "Weight <strong>1 kg</strong>") {
		t.Error("default should be grams/kg")
	}
	expect(t, h.post(admin, "/settings", url.Values{"org_name": {"Scales & Tails Rescue"}, "timezone": {"America/New_York"},
		"units": {"us"}, "currency": {"USD"}, "weight_units": {"us"}}), http.StatusSeeOther, "/settings")
	if r := h.get(admin, "/animals/"+id(an)); !strings.Contains(r.body, "Weight <strong>2 lb 3.3 oz</strong>") {
		t.Error("weights should follow the pounds-and-ounces setting")
	}
}
