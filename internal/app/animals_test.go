package app

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
)

// intakeBallPython records a ball python that is a visual Clown het Piebald.
func (h *harness) intakeBallPython(admin *http.Client) store.Animal {
	h.t.Helper()
	ctx := context.Background()
	bp := h.speciesByKey("ball-python")
	if err := h.app.store.SetSpeciesActive(ctx, h.app.store.DB, bp.ID, true, time.Now()); err != nil {
		h.t.Fatal(err)
	}
	traits, _ := h.app.store.TraitsForSpecies(ctx, bp.ID, false)
	form := url.Values{
		"species_id": {id(bp.ID)}, "name": {"Noodle"}, "sex": {"female"}, "life_stage": {"adult"},
		"intake_date": {time.Now().AddDate(0, 0, -1).Format("2006-01-02")}, "intake_type": {"owner_surrender"},
		"intake_condition": {"underweight"}, "intake_from": {"Pat, 555-0100"}, "status": {"quarantine"},
		"alerts": {"Bites when hungry"}, "weight": {"900"}, "weight_unit": {"g"},
	}
	for _, t := range traits {
		switch t.Name {
		case "Clown":
			form.Set("g_"+id(t.ID), "visual")
		case "Piebald":
			form.Set("g_"+id(t.ID), "het")
		}
	}
	r := h.post(admin, "/animals/new", form)
	expect(h.t, r, http.StatusSeeOther, "")
	list, _, err := h.app.store.ListAnimals(ctx, store.AnimalFilter{Group: "all"})
	if err != nil || len(list) == 0 {
		h.t.Fatalf("no animal after intake: %v", err)
	}
	return list[0]
}

func TestIntakeProfileAndSearch(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	an := h.intakeBallPython(admin)
	page := "/animals/" + id(an.ID)

	r := h.get(admin, page)
	expect(t, r, http.StatusOK, "")
	for _, want := range []string{"Noodle", an.Tag(), "Clown het Piebald", "Bites when hungry", "Pat, 555-0100", "Quarantine"} {
		if !strings.Contains(r.body, want) {
			t.Errorf("profile missing %q", want)
		}
	}
	if an.LastWeightG == nil || *an.LastWeightG != 900 {
		t.Errorf("intake weight not logged: %v", an.LastWeightG)
	}

	for _, q := range []string{"clown", "noodle", an.Tag(), "ball"} {
		if r := h.get(admin, "/animals?q="+url.QueryEscape(q)); !strings.Contains(r.body, "Noodle") {
			t.Errorf("search %q did not find the animal", q)
		}
	}
	if r := h.get(admin, "/animals?q=corn"); strings.Contains(r.body, "Noodle") {
		t.Error("search for corn matched a ball python")
	}

	vol := h.inviteAs(admin, "vol@example.org", store.RoleVolunteer)
	r = h.get(vol, page)
	expect(t, r, http.StatusOK, "")
	if strings.Contains(r.body, "555-0100") {
		t.Error("volunteers must not see who surrendered the animal")
	}
	if strings.Contains(r.body, "Edit details") {
		t.Error("volunteers see staff actions")
	}
	expect(t, h.get(vol, "/animals/new"), http.StatusForbidden, "")
	expect(t, h.post(vol, page+"/status", url.Values{"status": {"available"}}), http.StatusForbidden, "")

	frag := h.get(admin, "/animals/trait-fields?species_id="+id(an.SpeciesID))
	if !strings.Contains(frag.body, "Piebald") || strings.Contains(frag.body, "<html") {
		t.Error("trait-fields should return a gene picker fragment")
	}
}

func TestIntakeValidation(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	r := h.post(admin, "/animals/new", url.Values{"intake_date": {"2099-01-01"}, "intake_type": {"stray"}})
	expect(t, r, http.StatusUnprocessableEntity, "")
	if !strings.Contains(r.body, "Pick a species") || !strings.Contains(r.body, "can&#39;t be in the future") {
		t.Error("expected species and future-date errors")
	}
}

func TestCareLogQuickEntriesAndDeleteRules(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	an := h.intakeBallPython(admin)
	vol := h.inviteAs(admin, "vol@example.org", store.RoleVolunteer)
	logURL := "/animals/" + id(an.ID) + "/log"

	expect(t, h.post(vol, logURL, url.Values{"kind": {"fed"}, "food_item": {"Small rat (F/T)"}}), http.StatusSeeOther, "")
	expect(t, h.post(vol, logURL, url.Values{"kind": {"shed"}, "shed_quality": {"stuck"}}), http.StatusSeeOther, "")
	expect(t, h.post(vol, logURL, url.Values{"kind": {"weight"}, "weight": {"2 lb 3 oz"}, "weight_unit": {"g"}}), http.StatusSeeOther, "")
	expect(t, h.post(vol, logURL, url.Values{"kind": {"refused"}, "when": {"2099-01-01T10:00"}}), http.StatusSeeOther, "")

	r := h.get(vol, "/animals/"+id(an.ID))
	for _, want := range []string{"Fed: Small rat (F/T)", "Stuck shed", "Weighed: 992 g", "Last fed", "can&#39;t be logged in the future"} {
		if !strings.Contains(r.body, want) {
			t.Errorf("profile missing %q", want)
		}
	}
	items, _ := h.app.store.Timeline(context.Background(), an.ID, 50)
	var volLog, adminLog int64
	for _, it := range items {
		if it.Source != "log" {
			continue
		}
		if it.Kind == "fed" {
			volLog = it.ID
		}
		if it.Kind == "weight" && it.Note == "Intake weight" {
			adminLog = it.ID
		}
	}
	if volLog == 0 || adminLog == 0 {
		t.Fatalf("expected both entries: vol=%d admin=%d", volLog, adminLog)
	}
	expect(t, h.post(vol, "/carelogs/"+id(adminLog)+"/delete", url.Values{}), http.StatusForbidden, "")
	expect(t, h.post(vol, "/carelogs/"+id(volLog)+"/delete", url.Values{}), http.StatusSeeOther, "")
	if _, err := h.app.store.CareLogByID(context.Background(), volLog); err == nil {
		t.Error("volunteer's own entry was not removed")
	}
}

func TestStatusMoveAndOutcome(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	ctx := context.Background()
	an := h.intakeBallPython(admin)
	page := "/animals/" + id(an.ID)

	h.post(admin, "/settings/locations", url.Values{"name": {"Reptile room"}, "kind": {"room"}})
	locs, _ := h.app.store.ListLocations(ctx, false)
	expect(t, h.post(admin, page+"/move", url.Values{"location_id": {id(locs[0].ID)}}), http.StatusSeeOther, page)
	got, _ := h.app.store.AnimalByID(ctx, an.ID)
	if got.LocationID != locs[0].ID {
		t.Error("move not saved")
	}

	// Leaving the rescue goes through the outcome flow; the plain status form redirects there.
	expect(t, h.post(admin, page+"/status", url.Values{"status": {"died"}}), http.StatusSeeOther, page+"/outcome")
	expect(t, h.post(admin, page+"/outcome", url.Values{"outcome": {"died"}, "date": {time.Now().AddDate(0, 0, -1).Format("2006-01-02")},
		"notes": {"Respiratory infection"}}), http.StatusSeeOther, page)
	got, _ = h.app.store.AnimalByID(ctx, an.ID)
	if got.Status != "died" || got.OutcomeDate != time.Now().AddDate(0, 0, -1).Format("2006-01-02") {
		t.Errorf("outcome = %s %s", got.Status, got.OutcomeDate)
	}
	card := `href="/animals/` + id(an.ID) + `"`
	if r := h.get(admin, "/animals"); strings.Contains(r.body, card) {
		t.Error("an animal that died still shows as in care")
	}
	if r := h.get(admin, "/animals?group=left"); !strings.Contains(r.body, card) {
		t.Error("left-the-rescue list is missing the animal")
	}

	// Coming back into care clears the outcome.
	h.post(admin, page+"/status", url.Values{"status": {"available"}})
	got, _ = h.app.store.AnimalByID(ctx, an.ID)
	if got.OutcomeDate != "" {
		t.Error("returning to care should clear the outcome date")
	}
}

func pngBytes(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 300, 200))
	for x := 0; x < 300; x++ {
		img.Set(x, 10, color.RGBA{200, 50, 50, 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (h *harness) upload(c *http.Client, path string, data []byte) resp {
	h.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("photos", "noodle.png")
	fw.Write(data)
	mw.Close()
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	res, err := c.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	res.Body.Close()
	return resp{status: res.StatusCode, location: res.Header.Get("Location")}
}

func TestPhotosAndDelete(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	ctx := context.Background()
	an := h.intakeBallPython(admin)
	page := "/animals/" + id(an.ID)
	vol := h.inviteAs(admin, "vol@example.org", store.RoleVolunteer)

	expect(t, h.upload(vol, page+"/photos", pngBytes(t)), http.StatusForbidden, "")
	expect(t, h.upload(admin, page+"/photos", pngBytes(t)), http.StatusSeeOther, "")
	got, _ := h.app.store.AnimalByID(ctx, an.ID)
	if got.PrimaryPhotoID == 0 {
		t.Fatal("first photo should become the main photo")
	}
	f, _ := h.app.store.FileByID(ctx, got.PrimaryPhotoID)
	full := filepath.Join(h.app.cfg.DataDir, "files", filepath.FromSlash(f.Path))
	if _, err := os.Stat(full); err != nil {
		t.Fatalf("photo not on disk: %v", err)
	}

	res, err := vol.Get(h.srv.URL + "/files/" + id(f.ID) + "?size=thumb")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/jpeg" {
		t.Errorf("serving photo: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if res, _ := h.client().Get(h.srv.URL + "/files/" + id(f.ID)); res.StatusCode != http.StatusSeeOther {
		t.Errorf("logged-out file access = %d, want redirect to login", res.StatusCode)
	}

	// Not-an-image is rejected politely.
	expect(t, h.upload(admin, page+"/photos", []byte("hello")), http.StatusSeeOther, "")

	// Delete needs the exact tag, then removes record and files.
	expect(t, h.post(admin, page+"/delete", url.Values{"confirm": {"nope"}}), http.StatusSeeOther, page)
	if _, err := h.app.store.AnimalByID(ctx, an.ID); err != nil {
		t.Fatal("deleted without confirmation")
	}
	expect(t, h.post(admin, page+"/delete", url.Values{"confirm": {an.Tag()}}), http.StatusSeeOther, "/animals")
	if _, err := h.app.store.AnimalByID(ctx, an.ID); err == nil {
		t.Error("animal still exists")
	}
	if _, err := os.Stat(full); !os.IsNotExist(err) {
		t.Error("photo file left on disk")
	}
}
