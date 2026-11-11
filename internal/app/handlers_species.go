package app

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/leethobbit/open-rescue/internal/library"
	"github.com/leethobbit/open-rescue/internal/store"
	"github.com/leethobbit/open-rescue/internal/units"
)

// --- shared helpers ---

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

// loadSpecies fetches the {id} species or writes a 404/500 and returns false.
func (a *App) loadSpecies(w http.ResponseWriter, r *http.Request) (store.Species, bool) {
	id, ok := pathID(r)
	if !ok {
		a.notFound(w, r)
		return store.Species{}, false
	}
	sp, err := a.store.SpeciesByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return store.Species{}, false
	}
	if err != nil {
		a.serverError(w, r, err)
		return store.Species{}, false
	}
	return sp, true
}

type speciesGroup struct {
	Group   string
	Label   string
	Species []store.Species
}

func groupSpecies(list []store.Species) []speciesGroup {
	var out []speciesGroup
	for _, s := range list {
		if len(out) == 0 || out[len(out)-1].Group != s.Group {
			out = append(out, speciesGroup{Group: s.Group, Label: labelOr(groupLabels, s.Group)})
		}
		last := &out[len(out)-1]
		last.Species = append(last.Species, s)
	}
	return out
}

// --- list, picker ---

type speciesListData struct {
	Groups      []speciesGroup
	LibraryLeft int // library species not in use
}

func (a *App) speciesList(w http.ResponseWriter, r *http.Request) {
	all, err := a.store.ListSpecies(r.Context(), store.SpeciesFilter{})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	var active []store.Species
	left := 0
	for _, s := range all {
		if s.Active {
			active = append(active, s)
		} else {
			left++
		}
	}
	a.render(w, r, http.StatusOK, "species_list", Page{Title: "Species", Active: "settings", Sub: "species",
		Data: speciesListData{Groups: groupSpecies(active), LibraryLeft: left}})
}

type pickerData struct {
	Groups   []speciesGroup
	Checked  map[int64]bool
	InWizard bool
}

// pickerChecked preselects current in-use species, or common rescue species
// when nothing has been chosen yet.
func pickerChecked(all []store.Species) map[int64]bool {
	checked := map[int64]bool{}
	any := false
	for _, s := range all {
		if s.Active {
			checked[s.ID], any = true, true
		}
	}
	if !any {
		for _, s := range all {
			if s.CommonInRescue {
				checked[s.ID] = true
			}
		}
	}
	return checked
}

func (a *App) pickerPage(w http.ResponseWriter, r *http.Request, page string, inWizard bool) {
	all, err := a.store.ListSpecies(r.Context(), store.SpeciesFilter{})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, page, Page{Title: "Choose your species", Active: "settings", Sub: "species",
		Data: pickerData{Groups: groupSpecies(all), Checked: pickerChecked(all), InWizard: inWizard}})
}

// savePicker stores the checked species and returns how many are in use.
func (a *App) savePicker(r *http.Request) (int, error) {
	if err := r.ParseForm(); err != nil {
		return 0, err
	}
	var ids []int64
	for _, v := range r.PostForm["species"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	u := currentUser(r)
	now := a.now()
	err := a.store.InTx(r.Context(), func(tx *sql.Tx) error {
		if err := a.store.SetSpeciesInUse(r.Context(), tx, ids, now); err != nil {
			return err
		}
		return a.store.Audit(r.Context(), tx, now, u.ID, store.ActionUpdate, "species", 0,
			fmt.Sprintf("Chose %d species to care for", len(ids)))
	})
	return len(ids), err
}

func (a *App) speciesLibraryForm(w http.ResponseWriter, r *http.Request) {
	a.pickerPage(w, r, "species_library", false)
}

func (a *App) speciesLibrarySubmit(w http.ResponseWriter, r *http.Request) {
	n, err := a.savePicker(r)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, fmt.Sprintf("Saved. Your rescue now uses %d species.", n))
	http.Redirect(w, r, "/settings/species", http.StatusSeeOther)
}

func (a *App) speciesToggleActive(w http.ResponseWriter, r *http.Request) {
	sp, ok := a.loadSpecies(w, r)
	if !ok {
		return
	}
	active := r.PostFormValue("active") == "1"
	u := currentUser(r)
	now := a.now()
	err := a.store.InTx(r.Context(), func(tx *sql.Tx) error {
		if err := a.store.SetSpeciesActive(r.Context(), tx, sp.ID, active, now); err != nil {
			return err
		}
		verb := "Stopped using"
		if active {
			verb = "Started using"
		}
		return a.store.Audit(r.Context(), tx, now, u.ID, store.ActionUpdate, "species", sp.ID, verb+" "+sp.CommonName)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	if active {
		a.flash(w, r, sp.CommonName+" is now in your species list.")
	} else {
		a.flash(w, r, sp.CommonName+" is hidden. Animals of this species keep it.")
	}
	http.Redirect(w, r, fmt.Sprintf("/species/%d", sp.ID), http.StatusSeeOther)
}

// --- species page (care sheet) ---

type traitGroup struct {
	Label  string
	Traits []store.Trait
}

type speciesPageData struct {
	Species      store.Species
	Recurring    []store.RecurringCare
	TraitGroups  []traitGroup
	Hidden       []store.Trait
	CanEdit      bool
	CanRevert    bool
	TraitKind    string
	Inheritances []Option
}

func groupTraits(variantKind string, traits []store.Trait) []traitGroup {
	if variantKind != "morph" {
		if len(traits) == 0 {
			return nil
		}
		return []traitGroup{{Label: "", Traits: traits}}
	}
	var out []traitGroup
	for _, inh := range library.Inheritances {
		var g []store.Trait
		for _, t := range traits {
			if t.Inheritance == inh {
				g = append(g, t)
			}
		}
		if len(g) > 0 {
			out = append(out, traitGroup{Label: inheritLabels[inh], Traits: g})
		}
	}
	return out
}

func (a *App) speciesPage(w http.ResponseWriter, r *http.Request) {
	sp, ok := a.loadSpecies(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	u := currentUser(r)
	canEdit := u.Role.AtLeast(store.RoleAdmin)
	traits, err := a.store.TraitsForSpecies(ctx, sp.ID, canEdit)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	var visible, hidden []store.Trait
	for _, t := range traits {
		if t.Active {
			visible = append(visible, t)
		} else {
			hidden = append(hidden, t)
		}
	}
	rec, err := a.store.SpeciesRecurring(ctx, sp.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	_, inLibrary := a.library[sp.LibraryKey]
	active := ""
	if canEdit {
		active = "settings"
	}
	a.render(w, r, http.StatusOK, "species", Page{Title: sp.CommonName, Active: active, Sub: "species",
		Data: speciesPageData{
			Species: sp, Recurring: rec, TraitGroups: groupTraits(sp.VariantKind, visible), Hidden: hidden,
			CanEdit: canEdit, CanRevert: canEdit && sp.Customized && inLibrary,
			TraitKind:    library.TraitKindFor(sp.VariantKind),
			Inheritances: optionsFrom(library.Inheritances, inheritLabels),
		}})
}

// --- create / edit ---

type speciesFormData struct {
	Species      store.Species
	IsNew        bool
	HasTraits    bool
	Groups       []Option
	VariantKinds []Option
	Diets        []Option
	UVBLevels    []Option
	Recurring    []store.RecurringCare // existing rows plus blanks
}

func (a *App) speciesFormPage(w http.ResponseWriter, r *http.Request, status int, sp store.Species, rec []store.RecurringCare,
	form map[string]string, errs map[string]string) {
	org, err := a.store.Org(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	if form == nil {
		form = speciesToForm(sp, org.Units)
	}
	rows := append(append([]store.RecurringCare(nil), rec...), store.RecurringCare{}, store.RecurringCare{})
	title := "Add a species"
	if sp.ID != 0 {
		title = "Edit " + sp.CommonName
	}
	a.render(w, r, status, "species_form", Page{Title: title, Active: "settings", Sub: "species", Org: org,
		Form: form, Errors: errs, Data: speciesFormData{
			Species: sp, IsNew: sp.ID == 0, HasTraits: sp.TraitTotal > 0,
			Groups:       optionsFrom(library.Groups, groupLabels),
			VariantKinds: optionsFrom(library.VariantKinds, variantLabels),
			Diets:        append([]Option{{"", "Not set"}}, optionsFrom(library.Diets, dietLabels)...),
			UVBLevels:    optionsFrom(library.UVBLevels, uvbLabels),
			Recurring:    rows,
		}})
}

func speciesToForm(sp store.Species, unitSystem string) map[string]string {
	itoa := strconv.Itoa
	tempIn := func(c *float64) string {
		if c == nil {
			return ""
		}
		return itoa(units.TempValue(*c, unitSystem))
	}
	pct := func(p *int) string {
		if p == nil {
			return ""
		}
		return itoa(*p)
	}
	f := map[string]string{
		"common_name": sp.CommonName, "scientific_name": sp.ScientificName, "group": sp.Group,
		"variant_kind": sp.VariantKind, "diet": sp.Diet, "food_items": strings.Join(sp.FoodItems, "\n"),
		"feed_juv": itoa(sp.FeedJuvDays), "feed_adult": itoa(sp.FeedAdultDays),
		"temp_hot": tempIn(sp.TempHotC), "temp_cool": tempIn(sp.TempCoolC),
		"humidity_min": pct(sp.HumidityMin), "humidity_max": pct(sp.HumidityMax),
		"uvb": sp.UVB, "min_enclosure": sp.MinEnclosure, "adult_size": sp.AdultSize, "lifespan": sp.Lifespan,
		"skill": itoa(sp.Skill), "permit_note": sp.PermitNote, "care_notes": sp.CareNotes,
		"base_fee": units.MoneyInput(sp.BaseFeeCents),
	}
	if sp.Venomous {
		f["venomous"] = "1"
	}
	if sp.Brumates {
		f["brumates"] = "1"
	}
	if sp.Group == "" {
		f["group"], f["variant_kind"], f["uvb"], f["skill"] = "reptile", "none", "none", "1"
	}
	return f
}

// parseSpeciesForm validates the species form into sp (keeping ID/library fields).
func parseSpeciesForm(r *http.Request, sp store.Species, unitSystem string) (store.Species, []store.RecurringCare, map[string]string, map[string]string) {
	_ = r.ParseForm()
	keys := []string{"common_name", "scientific_name", "group", "variant_kind", "diet", "food_items", "feed_juv",
		"feed_adult", "temp_hot", "temp_cool", "humidity_min", "humidity_max", "uvb", "min_enclosure", "adult_size",
		"lifespan", "skill", "venomous", "permit_note", "brumates", "care_notes", "base_fee"}
	form := map[string]string{}
	for _, k := range keys {
		form[k] = strings.TrimSpace(r.PostFormValue(k))
	}
	errs := map[string]string{}
	textLimit := func(key string, max int) string {
		v := form[key]
		if len([]rune(v)) > max {
			errs[key] = fmt.Sprintf("Keep this under %d characters.", max)
		}
		return v
	}

	sp.CommonName = textLimit("common_name", 80)
	if sp.CommonName == "" {
		errs["common_name"] = "Please enter a name."
	}
	sp.ScientificName = textLimit("scientific_name", 120)
	sp.Group = form["group"]
	if !library.In(sp.Group, library.Groups) {
		errs["group"] = "Pick a group."
	}
	newKind := form["variant_kind"]
	if !library.In(newKind, library.VariantKinds) {
		errs["variant_kind"] = "Pick what kind of variants this species has."
	} else if sp.TraitTotal > 0 && newKind != sp.VariantKind {
		errs["variant_kind"] = "This species already has " + strings.ToLower(labelOr(traitHeadings, sp.VariantKind)) +
			" on file (including hidden ones), so its kind of variant can't change. Add a new species instead."
	} else {
		sp.VariantKind = newKind
	}
	sp.Diet = form["diet"]
	if sp.Diet != "" && !library.In(sp.Diet, library.Diets) {
		errs["diet"] = "Pick a diet."
	}
	sp.FoodItems = nil
	for _, l := range strings.Split(form["food_items"], "\n") {
		if l = strings.TrimSpace(l); l != "" {
			sp.FoodItems = append(sp.FoodItems, l)
		}
	}
	if len(sp.FoodItems) > 8 {
		errs["food_items"] = "Up to 8 foods. These become the quick feeding buttons."
	}
	days := func(key string) int {
		if form[key] == "" {
			return 0
		}
		n, err := strconv.Atoi(form[key])
		if err != nil || n < 0 || n > 365 {
			errs[key] = "Enter a number of days between 0 and 365 (0 = not tracked)."
			return 0
		}
		return n
	}
	sp.FeedJuvDays, sp.FeedAdultDays = days("feed_juv"), days("feed_adult")
	var err error
	if sp.TempHotC, err = units.ParseTemp(form["temp_hot"], unitSystem); err != nil {
		errs["temp_hot"] = "Hot side: " + err.Error() + "."
	}
	if sp.TempCoolC, err = units.ParseTemp(form["temp_cool"], unitSystem); err != nil {
		errs["temp_cool"] = "Cool side: " + err.Error() + "."
	}
	pct := func(key string) *int {
		if form[key] == "" {
			return nil
		}
		n, err := strconv.Atoi(strings.TrimSuffix(form[key], "%"))
		if err != nil || n < 0 || n > 100 {
			errs["humidity"] = "Humidity is a percentage from 0 to 100."
			return nil
		}
		return &n
	}
	sp.HumidityMin, sp.HumidityMax = pct("humidity_min"), pct("humidity_max")
	if sp.HumidityMin != nil && sp.HumidityMax != nil && *sp.HumidityMin > *sp.HumidityMax {
		errs["humidity"] = "The lowest humidity can't be above the highest."
	}
	if (sp.HumidityMin == nil) != (sp.HumidityMax == nil) {
		errs["humidity"] = "Fill in both humidity numbers, or neither."
	}
	sp.UVB = form["uvb"]
	if !library.In(sp.UVB, library.UVBLevels) {
		errs["uvb"] = "Pick a UVB level."
	}
	sp.MinEnclosure = textLimit("min_enclosure", 200)
	sp.AdultSize = textLimit("adult_size", 100)
	sp.Lifespan = textLimit("lifespan", 100)
	sp.Skill, _ = strconv.Atoi(form["skill"])
	if sp.Skill < 1 || sp.Skill > 3 {
		errs["skill"] = "Pick a skill level."
	}
	sp.Venomous = form["venomous"] == "1"
	sp.Brumates = form["brumates"] == "1"
	sp.PermitNote = textLimit("permit_note", 300)
	sp.CareNotes = textLimit("care_notes", 4000)
	if sp.BaseFeeCents, err = units.ParseMoney(form["base_fee"]); err != nil {
		errs["base_fee"] = "Fee: " + err.Error() + "."
	}

	var rec []store.RecurringCare
	names, intervals := r.PostForm["rec_name"], r.PostForm["rec_days"]
	for i, n := range names {
		n = strings.TrimSpace(n)
		d := ""
		if i < len(intervals) {
			d = strings.TrimSpace(intervals[i])
		}
		if n == "" && d == "" {
			continue
		}
		days, err := strconv.Atoi(d)
		if n == "" || err != nil || days <= 0 || days > 3650 {
			errs["recurring"] = "Each recurring item needs a name and a number of days (for example: Rabies vaccine, 365)."
			continue
		}
		rec = append(rec, store.RecurringCare{Name: n, IntervalDays: days})
	}
	return sp, rec, form, errs
}

func (a *App) speciesNewForm(w http.ResponseWriter, r *http.Request) {
	a.speciesFormPage(w, r, http.StatusOK, store.Species{}, nil, nil, nil)
}

func (a *App) speciesNewSubmit(w http.ResponseWriter, r *http.Request) {
	org, err := a.store.Org(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	sp, rec, form, errs := parseSpeciesForm(r, store.Species{}, org.Units)
	if len(errs) > 0 {
		a.speciesFormPage(w, r, http.StatusUnprocessableEntity, store.Species{}, rec, form, errs)
		return
	}
	u := currentUser(r)
	now := a.now()
	var id int64
	err = a.store.InTx(r.Context(), func(tx *sql.Tx) error {
		var err error
		if id, err = a.store.CreateSpecies(r.Context(), tx, sp, now); err != nil {
			return err
		}
		if err := a.store.ReplaceSpeciesRecurring(r.Context(), tx, id, rec); err != nil {
			return err
		}
		return a.store.Audit(r.Context(), tx, now, u.ID, store.ActionCreate, "species", id, "Added species "+sp.CommonName)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, sp.CommonName+" added.")
	http.Redirect(w, r, fmt.Sprintf("/species/%d", id), http.StatusSeeOther)
}

func (a *App) speciesEditForm(w http.ResponseWriter, r *http.Request) {
	sp, ok := a.loadSpecies(w, r)
	if !ok {
		return
	}
	rec, err := a.store.SpeciesRecurring(r.Context(), sp.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.speciesFormPage(w, r, http.StatusOK, sp, rec, nil, nil)
}

func (a *App) speciesEditSubmit(w http.ResponseWriter, r *http.Request) {
	orig, ok := a.loadSpecies(w, r)
	if !ok {
		return
	}
	org, err := a.store.Org(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	sp, rec, form, errs := parseSpeciesForm(r, orig, org.Units)
	if len(errs) > 0 {
		a.speciesFormPage(w, r, http.StatusUnprocessableEntity, orig, rec, form, errs)
		return
	}
	u := currentUser(r)
	now := a.now()
	err = a.store.InTx(r.Context(), func(tx *sql.Tx) error {
		if err := a.store.UpdateSpecies(r.Context(), tx, sp, now); err != nil {
			return err
		}
		if err := a.store.ReplaceSpeciesRecurring(r.Context(), tx, sp.ID, rec); err != nil {
			return err
		}
		return a.store.Audit(r.Context(), tx, now, u.ID, store.ActionUpdate, "species", sp.ID, "Edited species "+sp.CommonName)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Saved "+sp.CommonName+".")
	http.Redirect(w, r, fmt.Sprintf("/species/%d", sp.ID), http.StatusSeeOther)
}

func (a *App) speciesRevert(w http.ResponseWriter, r *http.Request) {
	sp, ok := a.loadSpecies(w, r)
	if !ok {
		return
	}
	lib, inLibrary := a.library[sp.LibraryKey]
	if !inLibrary {
		a.flash(w, r, "This species isn't in the shipped library, so there's nothing to revert to.")
		http.Redirect(w, r, fmt.Sprintf("/species/%d", sp.ID), http.StatusSeeOther)
		return
	}
	u := currentUser(r)
	now := a.now()
	err := a.store.InTx(r.Context(), func(tx *sql.Tx) error {
		if err := a.store.ApplyLibrarySpecies(r.Context(), tx, lib, now, true); err != nil {
			return err
		}
		return a.store.Audit(r.Context(), tx, now, u.ID, store.ActionUpdate, "species", sp.ID,
			"Reverted "+sp.CommonName+" to the library version")
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, sp.CommonName+" now matches the shipped library again. Your fee settings were kept.")
	http.Redirect(w, r, fmt.Sprintf("/species/%d", sp.ID), http.StatusSeeOther)
}

// --- traits ---

func parseTraitForm(r *http.Request, t store.Trait) (store.Trait, string) {
	t.Name = strings.TrimSpace(r.PostFormValue("name"))
	t.Aliases = strings.TrimSpace(r.PostFormValue("aliases"))
	if t.Kind == "gene" {
		t.Inheritance = r.PostFormValue("inheritance")
	}
	var err error
	switch {
	case t.Name == "":
		return t, "Please enter a name."
	case len([]rune(t.Name)) > 80 || len([]rune(t.Aliases)) > 200:
		return t, "That name is too long."
	case t.Kind == "gene" && !library.In(t.Inheritance, library.Inheritances):
		return t, "Pick how the gene is inherited."
	}
	if t.FeeAddonCents, err = units.ParseMoney(r.PostFormValue("fee_addon")); err != nil {
		return t, "Fee add-on: " + err.Error() + "."
	}
	return t, ""
}

func (a *App) traitCreate(w http.ResponseWriter, r *http.Request) {
	sp, ok := a.loadSpecies(w, r)
	if !ok {
		return
	}
	back := fmt.Sprintf("/species/%d#traits", sp.ID)
	kind := library.TraitKindFor(sp.VariantKind)
	if kind == "" {
		a.flash(w, r, "This species is set to have no variants. Edit the species first.")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	t, problem := parseTraitForm(r, store.Trait{SpeciesID: sp.ID, Kind: kind, Active: true})
	if problem != "" {
		a.flash(w, r, problem)
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	u := currentUser(r)
	now := a.now()
	err := a.store.InTx(r.Context(), func(tx *sql.Tx) error {
		id, err := a.store.CreateTrait(r.Context(), tx, t, now)
		if err != nil {
			return err
		}
		return a.store.Audit(r.Context(), tx, now, u.ID, store.ActionCreate, "trait", id,
			fmt.Sprintf("Added %s to %s", t.Name, sp.CommonName))
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Added "+t.Name+".")
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (a *App) traitUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		a.notFound(w, r)
		return
	}
	orig, err := a.store.TraitByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	back := fmt.Sprintf("/species/%d#traits", orig.SpeciesID)
	t, problem := parseTraitForm(r, orig)
	t.Active = r.PostFormValue("active") == "1"
	if problem != "" {
		a.flash(w, r, problem)
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	u := currentUser(r)
	now := a.now()
	err = a.store.InTx(r.Context(), func(tx *sql.Tx) error {
		if err := a.store.UpdateTrait(r.Context(), tx, t, now); err != nil {
			return err
		}
		summary := "Edited " + t.Name
		if orig.Active && !t.Active {
			summary = "Hid " + t.Name
		}
		return a.store.Audit(r.Context(), tx, now, u.ID, store.ActionUpdate, "trait", t.ID, summary)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Saved "+t.Name+".")
	http.Redirect(w, r, back, http.StatusSeeOther)
}
