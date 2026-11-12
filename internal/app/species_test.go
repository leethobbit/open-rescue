package app

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/leethobbit/open-rescue/internal/store"
	"github.com/leethobbit/open-rescue/internal/version"
)

func (h *harness) speciesByKey(key string) store.Species {
	h.t.Helper()
	list, err := h.app.store.ListSpecies(context.Background(), store.SpeciesFilter{})
	if err != nil {
		h.t.Fatal(err)
	}
	for _, s := range list {
		if s.LibraryKey == key {
			return s
		}
	}
	h.t.Fatalf("library species %q missing", key)
	return store.Species{}
}

// inviteAs creates a user with the given role and returns their logged-in client.
func (h *harness) inviteAs(admin *http.Client, email string, role store.Role) *http.Client {
	h.t.Helper()
	r := h.post(admin, "/settings/team/invite", url.Values{"email": {email}, "role": {string(role)}})
	link := linkRe.FindString(r.body)
	if link == "" {
		h.t.Fatal("no invite link")
	}
	c := h.client()
	expect(h.t, h.post(c, link, url.Values{"display_name": {"Test " + string(role)},
		"password": {"long enough pw"}, "password_confirm": {"long enough pw"}}), http.StatusSeeOther, "/")
	return c
}

func id(n int64) string { return strconv.FormatInt(n, 10) }

func TestSetupSpeciesAndLocationsSteps(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()

	r := h.get(admin, "/setup/species")
	expect(t, r, http.StatusOK, "")
	cat := h.speciesByKey("domestic-cat")
	if !strings.Contains(r.body, "Domestic cat") || !strings.Contains(r.body, `value="`+id(cat.ID)+`" checked`) {
		t.Fatal("picker should list the cat and preselect common rescue species")
	}

	axo := h.speciesByKey("axolotl")
	expect(t, h.post(admin, "/setup/species", url.Values{"species": {id(cat.ID), id(axo.ID)}}),
		http.StatusSeeOther, "/setup/locations")
	inUse, _ := h.app.store.ListSpecies(context.Background(), store.SpeciesFilter{ActiveOnly: true})
	if len(inUse) != 2 {
		t.Fatalf("in use = %d, want 2", len(inUse))
	}

	expect(t, h.post(admin, "/setup/locations", url.Values{"rooms": {"Reptile room\n\nQuarantine\nreptile room\n"}}),
		http.StatusSeeOther, "/setup/team")
	if n, _ := h.app.store.CountLocations(context.Background()); n != 2 {
		t.Fatalf("locations = %d, want 2 (blank and duplicate lines skipped)", n)
	}

	// Step 5: invite the team, one link at a time, then finish.
	expect(t, h.get(admin, "/setup/team"), http.StatusOK, "")
	expect(t, h.post(admin, "/setup/team", url.Values{"email": {"nope"}, "role": {"volunteer"}}), http.StatusUnprocessableEntity, "")
	r = h.post(admin, "/setup/team", url.Values{"email": {"kim@example.org"}, "role": {"volunteer"}})
	expect(t, r, http.StatusOK, "")
	if !linkRe.MatchString(r.body) || !strings.Contains(r.body, "Invited so far: kim@example.org") {
		t.Errorf("the invite link should show right away:\n%.500s", r.body)
	}
	expect(t, h.post(admin, "/setup/team", url.Values{"finish": {"1"}}), http.StatusSeeOther, "/")
	if r := h.get(admin, "/"); !strings.Contains(r.body, "You&#39;re all set") {
		t.Error("finishing setup should welcome the admin")
	}
}

func TestSpeciesEditCustomizeRevertAndRoles(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	vol := h.inviteAs(admin, "vol@example.org", store.RoleVolunteer)
	sp := h.speciesByKey("axolotl")
	page := "/species/" + id(sp.ID)

	r := h.get(vol, page)
	expect(t, r, http.StatusOK, "")
	if strings.Contains(r.body, "Edit care profile") {
		t.Error("volunteer sees edit button")
	}
	expect(t, h.get(vol, "/settings/species/"+id(sp.ID)+"/edit"), http.StatusForbidden, "")

	r = h.get(admin, "/settings/species/"+id(sp.ID)+"/edit")
	expect(t, r, http.StatusOK, "")

	form := url.Values{
		"common_name": {"Axolotl"}, "group": {"amphibian"}, "variant_kind": {sp.VariantKind}, "uvb": {"none"},
		"skill": {"2"}, "temp_hot": {"66"}, "feed_juv": {"2"}, "feed_adult": {"3"},
		"care_notes": {"Keep the water cool."}, "base_fee": {"$40"},
		"rec_name": {"Water test", ""}, "rec_days": {"7", ""},
	}
	expect(t, h.post(admin, "/settings/species/"+id(sp.ID)+"/edit", form), http.StatusSeeOther, page)
	got, _ := h.app.store.SpeciesByID(context.Background(), sp.ID)
	if !got.Customized || got.CareNotes != "Keep the water cool." || got.BaseFeeCents == nil || *got.BaseFeeCents != 4000 {
		t.Fatalf("edit not saved: %+v", got)
	}
	if got.TempHotC == nil || *got.TempHotC != 18.9 {
		t.Errorf("66°F stored as %v, want 18.9", got.TempHotC)
	}
	rec, _ := h.app.store.SpeciesRecurring(context.Background(), sp.ID)
	if len(rec) != 1 || rec[0].Name != "Water test" {
		t.Errorf("recurring = %+v", rec)
	}

	// Bad input re-renders with a field error.
	bad := url.Values{"common_name": {""}, "group": {"amphibian"}, "variant_kind": {sp.VariantKind},
		"uvb": {"none"}, "skill": {"2"}, "humidity_min": {"90"}, "humidity_max": {"40"}}
	r = h.post(admin, "/settings/species/"+id(sp.ID)+"/edit", bad)
	expect(t, r, http.StatusUnprocessableEntity, "")
	if !strings.Contains(r.body, "Please enter a name.") || !strings.Contains(r.body, "can&#39;t be above") {
		t.Error("expected name and humidity errors")
	}

	r = h.get(admin, page)
	if !strings.Contains(r.body, "Revert to library version") {
		t.Error("customized species should offer revert")
	}
	expect(t, h.post(admin, "/settings/species/"+id(sp.ID)+"/revert", url.Values{}), http.StatusSeeOther, page)
	got, _ = h.app.store.SpeciesByID(context.Background(), sp.ID)
	if got.Customized || got.CareNotes == "Keep the water cool." {
		t.Error("revert didn't restore the library version")
	}
	if got.BaseFeeCents == nil || *got.BaseFeeCents != 4000 {
		t.Error("revert must keep the rescue's fee")
	}
}

func TestTraitsAndCustomSpecies(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()

	expect(t, h.post(admin, "/settings/species/new", url.Values{
		"common_name": {"Mystery skink"}, "group": {"reptile"}, "variant_kind": {"locality"},
		"uvb": {"medium"}, "skill": {"2"}, "food_items": {"Dubia roach\nGreens"},
	}), http.StatusSeeOther, "")
	list, _ := h.app.store.ListSpecies(context.Background(), store.SpeciesFilter{Query: "Mystery skink"})
	if len(list) != 1 || !list[0].Active || list[0].IsLibrary() {
		t.Fatalf("custom species = %+v", list)
	}
	sp := list[0]

	expect(t, h.post(admin, "/settings/species/"+id(sp.ID)+"/traits", url.Values{"name": {"Merauke"}, "fee_addon": {"25"}}),
		http.StatusSeeOther, "/species/"+id(sp.ID)+"#traits")
	traits, _ := h.app.store.TraitsForSpecies(context.Background(), sp.ID, true)
	if len(traits) != 1 || traits[0].Kind != "locality" || *traits[0].FeeAddonCents != 2500 {
		t.Fatalf("traits = %+v", traits)
	}

	// Hiding the trait.
	expect(t, h.post(admin, "/settings/traits/"+id(traits[0].ID), url.Values{"name": {"Merauke"}}),
		http.StatusSeeOther, "")
	visible, _ := h.app.store.TraitsForSpecies(context.Background(), sp.ID, false)
	if len(visible) != 0 {
		t.Error("trait should be hidden")
	}

	// With a trait on file, the variant kind is locked.
	r := h.post(admin, "/settings/species/"+id(sp.ID)+"/edit", url.Values{
		"common_name": {"Mystery skink"}, "group": {"reptile"}, "variant_kind": {"morph"}, "uvb": {"medium"}, "skill": {"2"},
	})
	expect(t, r, http.StatusUnprocessableEntity, "")
}

func TestLocationsNesting(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	ctx := context.Background()

	expect(t, h.post(admin, "/settings/locations", url.Values{"name": {"Reptile room"}, "kind": {"room"}}),
		http.StatusSeeOther, "/settings/locations")
	all, _ := h.app.store.ListLocations(ctx, false)
	room := all[0]

	expect(t, h.post(admin, "/settings/locations", url.Values{"name": {"Tank 4"}, "kind": {"enclosure"},
		"parent_id": {id(room.ID)}, "capacity": {"1"}}), http.StatusSeeOther, "/settings/locations")
	expect(t, h.post(admin, "/settings/locations", url.Values{"name": {"Oops"}, "kind": {"enclosure"},
		"capacity": {"lots"}}), http.StatusUnprocessableEntity, "")

	all, _ = h.app.store.ListLocations(ctx, false)
	var tank store.Location
	for _, l := range all {
		if l.Name == "Tank 4" {
			tank = l
		}
	}
	if tank.ParentID != room.ID || tank.Capacity == nil || *tank.Capacity != 1 {
		t.Fatalf("tank = %+v", tank)
	}

	// A room with an enclosure inside can't itself go inside the tank.
	expect(t, h.post(admin, "/settings/locations/"+id(room.ID), url.Values{"name": {"Reptile room"}, "kind": {"room"},
		"parent_id": {id(tank.ID)}, "active": {"1"}}), http.StatusSeeOther, "/settings/locations")
	room2, _ := h.app.store.LocationByID(ctx, room.ID)
	if room2.ParentID != 0 {
		t.Error("room was nested inside its own enclosure")
	}

	r := h.get(admin, "/settings/locations")
	if !strings.Contains(r.body, "Tank 4") || !strings.Contains(r.body, "fits 1") {
		t.Error("locations page missing nested enclosure")
	}
}

func TestVersionShown(t *testing.T) {
	h := newHarness(t)
	c := h.client()
	r := h.get(c, "/setup")
	if !strings.Contains(r.body, "Open Rescue v"+version.Number) {
		t.Error("logged-out pages should show the version")
	}
	r = h.get(c, "/healthz")
	if !strings.Contains(r.body, "version: v"+version.Number) {
		t.Errorf("healthz body = %q", r.body)
	}
	admin := h.setupRescue()
	for _, path := range []string{"/", "/about", "/account"} {
		if r := h.get(admin, path); !strings.Contains(r.body, "v"+version.Number) {
			t.Errorf("%s does not show the version", path)
		}
	}
}
