package app

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
)

func (h *harness) personByName(q string) store.Person {
	h.t.Helper()
	list, err := h.app.store.ListPeople(context.Background(), store.PersonFilter{Query: q, IncludeInactive: true})
	if err != nil || len(list) == 0 {
		h.t.Fatalf("no person matching %q: %v", q, err)
	}
	return list[0]
}

func TestPeopleOnboardingWithWaiver(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	ctx := context.Background()

	expect(t, h.post(admin, "/people/new", url.Values{"first_name": {"Riley"}, "last_name": {"Park"},
		"phone": {"555-0101"}, "tag_volunteer": {"1"}, "active": {"1"}}), http.StatusSeeOther, "")
	p := h.personByName("Riley")
	if len(p.Tags) != 1 || p.Tags[0].Tag != "volunteer" || p.Tags[0].Status != "applicant" {
		t.Fatalf("tags = %+v, want volunteer applicant", p.Tags)
	}
	expect(t, h.post(admin, "/people/new", url.Values{"first_name": {""}}), http.StatusUnprocessableEntity, "")

	steps, _ := h.app.store.Checklist(ctx, p.ID, "volunteer")
	if len(steps) != 4 {
		t.Fatalf("volunteer checklist = %d steps, want 4", len(steps))
	}
	for _, st := range steps {
		if st.NeedsFile { // upload a photo of the signed waiver
			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			mw.WriteField("done", "1")
			fw, _ := mw.CreateFormFile("file", "waiver.png")
			fw.Write(pngBytes(t))
			mw.Close()
			req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/people/"+id(p.ID)+"/checklist/"+id(st.ID), &body)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			res, err := admin.Do(req)
			if err != nil || res.StatusCode != http.StatusSeeOther {
				t.Fatalf("upload waiver: %v %v", res.StatusCode, err)
			}
			res.Body.Close()
			continue
		}
		expect(t, h.post(admin, "/people/"+id(p.ID)+"/checklist/"+id(st.ID), url.Values{"done": {"1"}}), http.StatusSeeOther, "")
	}
	steps, _ = h.app.store.Checklist(ctx, p.ID, "volunteer")
	var waiver int64
	for _, st := range steps {
		if st.DoneAt == "" {
			t.Errorf("step %q not done", st.Label)
		}
		if st.FileID != 0 {
			waiver = st.FileID
		}
	}
	if waiver == 0 {
		t.Fatal("waiver file not attached")
	}
	r := h.get(admin, "/people/"+id(p.ID))
	if !strings.Contains(r.body, "4 of 4 done") || !strings.Contains(r.body, "make Riley an active volunteer") {
		t.Error("person page should offer to activate a fully onboarded applicant")
	}

	// Signed waivers are staff-only; volunteers can't even confirm they exist.
	vol := h.inviteAs(admin, "vol@example.org", store.RoleVolunteer)
	if res, _ := vol.Get(h.srv.URL + "/files/" + id(waiver)); res.StatusCode != http.StatusNotFound {
		t.Errorf("volunteer fetching a waiver = %d, want 404", res.StatusCode)
	}
	if res, _ := admin.Get(h.srv.URL + "/files/" + id(waiver)); res.StatusCode != http.StatusOK {
		t.Errorf("staff fetching a waiver = %d, want 200", res.StatusCode)
	}
	expect(t, h.get(vol, "/people"), http.StatusForbidden, "")

	expect(t, h.post(admin, "/people/"+id(p.ID)+"/tags", url.Values{"tag": {"volunteer"}, "status": {"active"}}), http.StatusSeeOther, "")
	p = h.personByName("Riley")
	if p.Tags[0].Status != "active" {
		t.Error("volunteer not activated")
	}

	// The picker finds people as you type.
	frag := h.get(admin, "/people/pick?field=person_id&person_id_q=rile")
	if !strings.Contains(frag.body, "Riley Park") || !strings.Contains(frag.body, `name="person_id"`) {
		t.Error("person picker search failed")
	}
}

func TestInviteCreatesLinkedPerson(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	h.inviteAs(admin, "vic@example.org", store.RoleVolunteer)
	p := h.personByName("vic@example.org")
	if p.UserID == 0 || len(p.Tags) == 0 || p.Tags[0].Tag != "volunteer" {
		t.Errorf("invited volunteer should become a linked person: %+v", p)
	}
}

func TestAdoptionWarningsAndInlinePerson(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	ctx := context.Background()
	an := h.addAnimal("Pretzel", "available")
	page := "/animals/" + id(an)
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")

	h.post(admin, "/people/new", url.Values{"first_name": {"Blocked"}, "last_name": {"Adopter"}, "do_not_adopt": {"1"},
		"dna_reason": {"Returned two animals in poor condition"}, "active": {"1"}})
	blocked := h.personByName("Blocked")

	// Adoption needs a person.
	expect(t, h.post(admin, page+"/outcome", url.Values{"outcome": {"adopted"}, "date": {yesterday}}), http.StatusUnprocessableEntity, "")
	// A do-not-adopt person triggers a warning that must be confirmed.
	r := h.post(admin, page+"/outcome", url.Values{"outcome": {"adopted"}, "date": {yesterday}, "person_id": {id(blocked.ID)}, "fee": {"75"}})
	expect(t, r, http.StatusUnprocessableEntity, "")
	if !strings.Contains(r.body, "do-not-adopt list") {
		t.Error("expected the do-not-adopt warning")
	}
	if got, _ := h.app.store.AnimalByID(ctx, an); got.Status != "available" {
		t.Fatal("adopted without confirming the warning")
	}

	// Adopting to someone new, added right in the outcome form.
	expect(t, h.post(admin, page+"/outcome", url.Values{"outcome": {"adopted"}, "date": {yesterday}, "fee": {"$75"},
		"person_id_new_first": {"Jamie"}, "person_id_new_last": {"Rivera"}, "person_id_new_phone": {"555-0199"}}),
		http.StatusSeeOther, page)
	got, _ := h.app.store.AnimalByID(ctx, an)
	if got.Status != "adopted" || got.OutcomeFeeCents == nil || *got.OutcomeFeeCents != 7500 || got.OutcomePersonName != "Jamie Rivera" {
		t.Fatalf("adoption not recorded: status=%s fee=%v person=%q", got.Status, got.OutcomeFeeCents, got.OutcomePersonName)
	}
	jamie := h.personByName("Jamie")
	if !jamie.HasTag("adopter") {
		t.Error("adopter tag not added")
	}
	if r := h.get(admin, "/people/"+id(jamie.ID)); !strings.Contains(r.body, "Pretzel") || !strings.Contains(r.body, "Adopted") {
		t.Error("adopter's page should list the animal")
	}
	// Can't record a second outcome for an animal that already left.
	expect(t, h.post(admin, page+"/outcome", url.Values{"outcome": {"died"}, "date": {yesterday}}), http.StatusNotFound, "")
}

func TestSkillWarningOnAdoption(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	ctx := context.Background()
	an := h.addAnimal("Fang", "available")
	three := 3
	if err := h.app.store.UpdateAnimal(ctx, h.app.store.DB, func() store.Animal {
		a, _ := h.app.store.AnimalByID(ctx, an)
		a.SkillOverride = &three
		return a
	}(), time.Now()); err != nil {
		t.Fatal(err)
	}
	h.post(admin, "/people/new", url.Values{"first_name": {"Newbie"}, "skill": {"1"}, "active": {"1"}})
	nb := h.personByName("Newbie")
	r := h.post(admin, "/animals/"+id(an)+"/outcome", url.Values{"outcome": {"adopted"},
		"date": {time.Now().AddDate(0, 0, -1).Format("2006-01-02")}, "person_id": {id(nb.ID)}})
	if r.status != http.StatusUnprocessableEntity || !strings.Contains(r.body, "Experienced only") {
		t.Errorf("expected a skill warning, got %d", r.status)
	}
	r2 := h.post(admin, "/animals/"+id(an)+"/outcome", url.Values{"outcome": {"adopted"}, "confirm": {"1"},
		"date": {time.Now().AddDate(0, 0, -1).Format("2006-01-02")}, "person_id": {id(nb.ID)}})
	expect(t, r2, http.StatusSeeOther, "/animals/"+id(an))
}

func TestFosterAndIntakeFrom(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	ctx := context.Background()
	an := h.addAnimal("Bean", "available")
	page := "/animals/" + id(an)

	expect(t, h.post(admin, page+"/foster", url.Values{"foster_id_new_first": {"Sam"}, "foster_id_new_last": {"Foster"}}),
		http.StatusSeeOther, page)
	got, _ := h.app.store.AnimalByID(ctx, an)
	if got.Place() != "In foster with Sam Foster" || got.Area() != "In foster" {
		t.Errorf("place = %q / %q", got.Place(), got.Area())
	}
	sam := h.personByName("Sam")
	if !sam.HasTag("foster") {
		t.Error("foster tag not added")
	}
	if r := h.get(admin, "/people/"+id(sam.ID)); !strings.Contains(r.body, "Fostering since") {
		t.Error("foster's page should show the current placement")
	}
	expect(t, h.post(admin, page+"/foster/end", url.Values{}), http.StatusSeeOther, page)
	got, _ = h.app.store.AnimalByID(ctx, an)
	if got.FosterPersonID != 0 {
		t.Error("foster placement not ended")
	}

	// Intake with "came from" creates a surrenderer.
	bp := h.speciesByKey("ball-python")
	h.app.store.SetSpeciesActive(ctx, h.app.store.DB, bp.ID, true, time.Now())
	expect(t, h.post(admin, "/animals/new", url.Values{"species_id": {id(bp.ID)}, "name": {"Dropoff"},
		"intake_date": {time.Now().AddDate(0, 0, -1).Format("2006-01-02")}, "intake_type": {"owner_surrender"},
		"status": {"quarantine"}, "intake_person_new_first": {"Pat"}, "intake_person_new_last": {"Owner"}}), http.StatusSeeOther, "")
	pat := h.personByName("Pat")
	if !pat.HasTag("surrenderer") {
		t.Error("surrendering person should be tagged")
	}
	list, _, _ := h.app.store.ListAnimals(ctx, store.AnimalFilter{Query: "Dropoff"})
	if list[0].IntakePersonName != "Pat Owner" {
		t.Errorf("intake person = %q", list[0].IntakePersonName)
	}
}
