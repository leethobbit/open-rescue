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

func mustContain(t *testing.T, what, body string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(body, w) {
			t.Errorf("%s missing %q", what, w)
		}
	}
	if strings.Contains(body, "style=") {
		t.Errorf("%s: inline style breaks the CSP", what)
	}
}

func TestHelpIsRoleAware(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	vol := h.inviteAs(admin, "vol@example.org", store.RoleVolunteer)
	a := h.get(admin, "/help")
	expect(t, a, http.StatusOK, "")
	mustContain(t, "admin help", a.body, `id="daily-care"`, `id="money"`, `id="data"`, `aria-label="Help"`)
	v := h.get(vol, "/help")
	expect(t, v, http.StatusOK, "")
	mustContain(t, "volunteer help", v.body, `id="daily-care"`, `id="printing"`)
	for _, hidden := range []string{`id="money"`, `id="medical"`, `id="data"`, "adoption record"} {
		if strings.Contains(v.body, hidden) {
			t.Errorf("volunteers' help shouldn't include %s", hidden)
		}
	}
}

// The M10 printables: care sheet, enclosure cards, adoption record.
func TestPrintables(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	ctx := context.Background()
	an := h.intakeBallPython(admin)
	page := "/animals/" + id(an.ID)
	expect(t, h.post(admin, page+"/log", url.Values{"kind": {"fed"}, "food_item": {"Small rat"}}), http.StatusSeeOther, "")

	sheet := h.get(admin, page+"/care-sheet")
	expect(t, sheet, http.StatusOK, "")
	mustContain(t, "care sheet", sheet.body, "Care sheet", "Noodle", an.Tag(), "Clown het Piebald", "Bites when hungry",
		"Small rat", "Home setup", "data-print")
	if r := h.get(admin, page); !strings.Contains(r.body, page+"/care-sheet") || !strings.Contains(r.body, page+"/adoption-record") {
		t.Error("the animal page should link its printables")
	}

	card := h.get(admin, page+"/card")
	expect(t, card, http.StatusOK, "")
	mustContain(t, "enclosure card", card.body, "Noodle", an.Tag(), "Feed every", "Bites when hungry", `class="encl-card"`)
	cards := h.get(admin, "/animals/cards?group=in_care")
	expect(t, cards, http.StatusOK, "")
	mustContain(t, "cards", cards.body, "Noodle", "1 card.")
	other := h.speciesByKey("corn-snake")
	if r := h.get(admin, "/animals/cards?species="+id(other.ID)); strings.Contains(r.body, "Noodle") || !strings.Contains(r.body, "No animals match") {
		t.Error("cards should follow the Animals list filters")
	}

	// Before adoption the record prints with blanks to fill in by hand.
	rec := h.get(admin, page+"/adoption-record")
	expect(t, rec, http.StatusOK, "")
	mustContain(t, "blank adoption record", rec.body, "Adoption record", "hasn&#39;t been adopted yet", blank, "Adopter's signature")

	expect(t, h.post(admin, "/settings/paperwork", url.Values{"org_address": {"12 Gecko Lane\nAkron, OH 44301"},
		"adoption_template": {"Custom: {adopter} takes {animal} ({tag}) for {fee} on {date}."}}), http.StatusSeeOther, "/settings/paperwork")
	yesterday := time.Now().AddDate(0, 0, -1)
	expect(t, h.post(admin, page+"/outcome", url.Values{"outcome": {"adopted"}, "date": {yesterday.Format("2006-01-02")},
		"fee": {"75"}, "method": {"cash"}, "person_id_new_first": {"Jamie"}, "person_id_new_last": {"Rivera"},
		"person_id_new_phone": {"555-0199"}}), http.StatusSeeOther, page)
	rec = h.get(admin, page+"/adoption-record")
	mustContain(t, "adoption record", rec.body, "Custom: Jamie Rivera takes Noodle ("+an.Tag()+") for $75.00 on "+
		yesterday.Format("January 2, 2006")+".", "555-0199", "12 Gecko Lane")
	if strings.Contains(rec.body, "been adopted yet") {
		t.Error("an adopted animal's record shouldn't ask to record the adoption")
	}

	// The agreement can't be emptied, and can be put back.
	expect(t, h.post(admin, "/settings/paperwork", url.Values{"adoption_template": {"  "}}), http.StatusUnprocessableEntity, "")
	expect(t, h.post(admin, "/settings/paperwork", url.Values{"reset": {"1"}}), http.StatusSeeOther, "/settings/paperwork")
	if org, _ := h.app.store.Org(ctx); org.AdoptionTemplate != store.DefaultAdoptionTemplate {
		t.Error("reset should restore the original agreement")
	}

	// Volunteers print care sheets and cards; adoption paperwork has adopter details.
	vol := h.inviteAs(admin, "vol@example.org", store.RoleVolunteer)
	expect(t, h.get(vol, page+"/care-sheet"), http.StatusOK, "")
	expect(t, h.get(vol, page+"/card"), http.StatusOK, "")
	expect(t, h.get(vol, page+"/adoption-record"), http.StatusForbidden, "")
	staff := h.inviteAs(admin, "staff@example.org", store.RoleStaff)
	expect(t, h.get(staff, page+"/adoption-record"), http.StatusOK, "")
	expect(t, h.get(staff, "/settings/paperwork"), http.StatusForbidden, "")
}
