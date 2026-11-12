package app

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
	"github.com/leethobbit/open-rescue/internal/units"
)

// --- list ---

type animalCard struct {
	store.Animal
	Morph string
}

type animalsListData struct {
	Cards     []animalCard
	Total     int
	Groups    []Option
	Species   []store.Species
	Locations []store.Location
	Filter    store.AnimalFilter
	Page      int
	PrevURL   string
	NextURL   string
	CanIntake bool
}

const animalsPerPage = 48

func (a *App) animalsList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	qs := r.URL.Query()
	f := store.AnimalFilter{
		Group: qs.Get("group"), SpeciesID: atoi64(qs.Get("species")), LocationID: atoi64(qs.Get("location")),
		Query: strings.TrimSpace(qs.Get("q")), Limit: animalsPerPage,
	}
	if !validOption(animalGroups, f.Group) {
		f.Group = "in_care"
	}
	page, _ := strconv.Atoi(qs.Get("page"))
	if page < 1 {
		page = 1
	}
	f.Offset = (page - 1) * animalsPerPage

	list, total, err := a.store.ListAnimals(ctx, f)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	ids := make([]int64, len(list))
	for i, an := range list {
		ids[i] = an.ID
	}
	traits, err := a.store.AnimalTraits(ctx, ids)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	species, err := a.store.ListSpecies(ctx, store.SpeciesFilter{ActiveOnly: true})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	locs, err := a.store.ListLocations(ctx, false)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	d := animalsListData{Total: total, Groups: animalGroups, Species: species, Locations: locs, Filter: f, Page: page,
		CanIntake: currentUser(r).Role.AtLeast(store.RoleStaff)}
	for _, an := range list {
		d.Cards = append(d.Cards, animalCard{Animal: an, Morph: morphName(an.VariantKind, traits[an.ID])})
	}
	pageURL := func(p int) string {
		v := url.Values{}
		for k, vals := range qs {
			v[k] = vals
		}
		v.Set("page", strconv.Itoa(p))
		return "/animals?" + v.Encode()
	}
	if page > 1 {
		d.PrevURL = pageURL(page - 1)
	}
	if f.Offset+len(list) < total {
		d.NextURL = pageURL(page + 1)
	}
	a.render(w, r, http.StatusOK, "animals", Page{Title: "Animals", Active: "animals", Data: d})
}

// --- trait fields (morph / locality / breed pickers) ---

type traitChoice struct {
	store.Trait
	Value string // gene: zygosity code; locality/breed: "1" when chosen
}

type traitChoiceGroup struct {
	Label   string
	Choices []traitChoice
}

type traitFieldsData struct {
	VariantKind string
	Heading     string
	Groups      []traitChoiceGroup
}

// zygosityCode encodes a gene choice for the <select>: visual, super, het, p66, p50.
func zygosityCode(t store.AnimalTrait) string {
	if t.Zygosity == "possible_het" {
		return fmt.Sprintf("p%d", t.Pct)
	}
	return t.Zygosity
}

func (a *App) buildTraitFields(r *http.Request, sp store.Species, current []store.AnimalTrait) (traitFieldsData, error) {
	d := traitFieldsData{VariantKind: sp.VariantKind, Heading: labelOr(traitHeadings, sp.VariantKind)}
	if sp.VariantKind == "none" {
		return d, nil
	}
	traits, err := a.store.TraitsForSpecies(r.Context(), sp.ID, true)
	if err != nil {
		return d, err
	}
	chosen := map[int64]string{}
	for _, t := range current {
		chosen[t.TraitID] = zygosityCode(t)
		if sp.VariantKind != "morph" {
			chosen[t.TraitID] = "1"
		}
	}
	var visible []store.Trait
	for _, t := range traits {
		if t.Active || chosen[t.ID] != "" { // hidden traits still show if the animal has them
			visible = append(visible, t)
		}
	}
	for _, g := range groupTraits(sp.VariantKind, visible) {
		cg := traitChoiceGroup{Label: g.Label}
		for _, t := range g.Traits {
			cg.Choices = append(cg.Choices, traitChoice{Trait: t, Value: chosen[t.ID]})
		}
		d.Groups = append(d.Groups, cg)
	}
	return d, nil
}

func (a *App) traitFields(w http.ResponseWriter, r *http.Request) {
	sp, err := a.store.SpeciesByID(r.Context(), atoi64(r.URL.Query().Get("species_id")))
	if err != nil {
		w.WriteHeader(http.StatusOK) // no species picked yet: empty fragment
		return
	}
	d, err := a.buildTraitFields(r, sp, nil)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "trait_fields", Page{Data: d})
}

// parseTraitChoices reads the trait pickers for a species.
func (a *App) parseTraitChoices(r *http.Request, sp store.Species) ([]store.AnimalTrait, error) {
	traits, err := a.store.TraitsForSpecies(r.Context(), sp.ID, true)
	if err != nil {
		return nil, err
	}
	picked := map[string]bool{}
	for _, v := range r.PostForm["breed"] {
		picked[v] = true
	}
	if v := r.PostFormValue("locality"); v != "" {
		picked[v] = true
	}
	var out []store.AnimalTrait
	for _, t := range traits {
		id := strconv.FormatInt(t.ID, 10)
		if t.Kind == "gene" {
			switch v := r.PostFormValue("g_" + id); v {
			case "visual", "het", "super":
				if v == "super" && t.Inheritance != "codominant" {
					v = "visual"
				}
				out = append(out, store.AnimalTrait{TraitID: t.ID, Zygosity: v})
			case "p66", "p50":
				pct, _ := strconv.Atoi(v[1:])
				out = append(out, store.AnimalTrait{TraitID: t.ID, Zygosity: "possible_het", Pct: pct})
			}
		} else if picked[id] {
			out = append(out, store.AnimalTrait{TraitID: t.ID, Zygosity: "visual"})
		}
	}
	return out, nil
}

// --- intake / edit form ---

type animalFormData struct {
	Animal       store.Animal
	IsNew        bool
	Species      []store.Species
	Locations    []store.Location
	Sexes        []Option
	Stages       []Option
	IntakeTypes  []Option
	Conditions   []Option
	Statuses     []Option
	TraitFields  traitFieldsData
	WeightUnits  []string
	IntakePerson *store.Person
}

func (a *App) animalFormPage(w http.ResponseWriter, r *http.Request, status int, an store.Animal, isNew bool,
	traits []store.AnimalTrait, form, errs map[string]string) {
	ctx := r.Context()
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	species, err := a.store.ListSpecies(ctx, store.SpeciesFilter{ActiveOnly: true})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	speciesID := an.SpeciesID
	if v := atoi64(form["species_id"]); v > 0 {
		speciesID = v
	}
	if speciesID > 0 { // keep the current species selectable even if it's hidden now
		found := false
		for _, s := range species {
			found = found || s.ID == speciesID
		}
		if !found {
			if s, err := a.store.SpeciesByID(ctx, speciesID); err == nil {
				species = append([]store.Species{s}, species...)
			}
		}
	}
	locs, err := a.store.ListLocations(ctx, false)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	d := animalFormData{Animal: an, IsNew: isNew, Species: species, Locations: locs, Sexes: sexOptions,
		Stages: stageOptions, IntakeTypes: intakeTypes, Conditions: conditionOptions,
		Statuses: statusOptions(store.InCareStatuses), WeightUnits: units.WeightUnits}
	if pid := atoi64(form["intake_person"]); pid > 0 || an.IntakePersonID > 0 {
		if pid == 0 {
			pid = an.IntakePersonID
		}
		if p, err := a.store.PersonByID(ctx, pid); err == nil {
			d.IntakePerson = &p
		}
	}
	if speciesID > 0 {
		if sp, err := a.store.SpeciesByID(ctx, speciesID); err == nil {
			if d.TraitFields, err = a.buildTraitFields(r, sp, traits); err != nil {
				a.serverError(w, r, err)
				return
			}
		}
	}
	if form == nil {
		form = animalToForm(an, org)
	}
	title := "New intake"
	if !isNew {
		title = "Edit " + an.DisplayName()
	}
	a.render(w, r, status, "animal_form", Page{Title: title, Active: "animals", Org: org, Form: form, Errors: errs, Data: d})
}

func animalToForm(an store.Animal, org store.Org) map[string]string {
	f := map[string]string{
		"name": an.Name, "sex": an.Sex, "life_stage": an.LifeStage, "birth_date": an.BirthDate,
		"intake_date": an.IntakeDate, "intake_type": an.IntakeType, "intake_condition": an.IntakeCondition,
		"intake_from": an.IntakeFrom, "intake_notes": an.IntakeNotes, "status": an.Status,
		"alerts": an.Alerts, "special_diet": an.SpecialDiet, "adoption_notes": an.AdoptionNotes,
		"description": an.Description, "fee": units.MoneyInput(an.FeeCents), "microchip": an.Microchip,
		"alt_id": an.AltID, "weight_unit": units.DefaultWeightUnit(org.WeightUnits),
	}
	if an.SpeciesID > 0 {
		f["species_id"] = strconv.FormatInt(an.SpeciesID, 10)
	}
	if an.LocationID > 0 {
		f["location_id"] = strconv.FormatInt(an.LocationID, 10)
	}
	if an.BirthEstimated {
		f["birth_estimated"] = "1"
	}
	if an.SkillOverride != nil {
		f["skill_override"] = strconv.Itoa(*an.SkillOverride)
	}
	if an.FeedOverride != nil {
		f["feed_override"] = strconv.Itoa(*an.FeedOverride)
	}
	return f
}

// parseAnimalForm validates the intake/edit form into an (keeping its ID).
func (a *App) parseAnimalForm(r *http.Request, an store.Animal, isNew bool, org store.Org) (store.Animal, store.Species, map[string]string, map[string]string, int) {
	_ = r.ParseForm()
	keys := []string{"name", "species_id", "sex", "life_stage", "birth_date", "birth_estimated", "age_value", "age_unit",
		"intake_date", "intake_type", "intake_condition", "intake_from", "intake_notes", "status", "location_id",
		"alerts", "special_diet", "adoption_notes", "description", "skill_override", "feed_override", "fee",
		"microchip", "alt_id", "weight", "weight_unit", "intake_person"}
	form := map[string]string{}
	for _, k := range keys {
		form[k] = strings.TrimSpace(r.PostFormValue(k))
	}
	errs := map[string]string{}
	limit := func(key string, max int) string {
		if len([]rune(form[key])) > max {
			errs[key] = fmt.Sprintf("Keep this under %d characters.", max)
		}
		return form[key]
	}
	now := a.now()
	today := todayIn(now, org)

	an.Name = limit("name", 80)
	var sp store.Species
	if id := atoi64(form["species_id"]); id > 0 {
		s, err := a.store.SpeciesByID(r.Context(), id)
		if err != nil || (!s.Active && s.ID != an.SpeciesID) {
			errs["species_id"] = "Pick a species from the list."
		} else {
			sp, an.SpeciesID = s, s.ID
		}
	} else {
		errs["species_id"] = "Pick a species. If it's missing, an admin can add it in Settings → Species."
	}
	an.Sex = form["sex"]
	if !validOption(sexOptions, an.Sex) {
		an.Sex = "unknown"
	}
	an.LifeStage = form["life_stage"]
	if !validOption(stageOptions, an.LifeStage) {
		an.LifeStage = "adult"
	}

	birth, ok := parseDate(form["birth_date"])
	an.BirthEstimated = form["birth_estimated"] == "1"
	switch {
	case !ok:
		errs["birth_date"] = "Use a real date, or leave it empty."
	case birth > today:
		errs["birth_date"] = "The birth or hatch date can't be in the future."
	case birth == "" && form["age_value"] != "":
		n, err := strconv.Atoi(form["age_value"])
		if err != nil || n < 0 || n > 100 {
			errs["birth_date"] = "Enter an age as a whole number."
		} else {
			t := now.In(orgLocation(org))
			if form["age_unit"] == "months" {
				t = t.AddDate(0, -n, 0)
			} else {
				t = t.AddDate(-n, 0, 0)
			}
			birth, an.BirthEstimated = t.Format("2006-01-02"), true
		}
	}
	an.BirthDate = birth

	if d, ok := parseDate(form["intake_date"]); !ok || d == "" {
		errs["intake_date"] = "Enter the date the animal arrived."
	} else if d > today {
		errs["intake_date"] = "The intake date can't be in the future."
	} else {
		an.IntakeDate = d
	}
	an.IntakeType = form["intake_type"]
	if !validOption(intakeTypes, an.IntakeType) {
		errs["intake_type"] = "Pick how the animal came in."
	}
	an.IntakeCondition = form["intake_condition"]
	if !validOption(conditionOptions, an.IntakeCondition) {
		an.IntakeCondition = "unknown"
	}
	an.IntakeFrom = limit("intake_from", 300)
	an.IntakeNotes = limit("intake_notes", 4000)
	an.Alerts = limit("alerts", 1000)
	an.SpecialDiet = limit("special_diet", 1000)
	an.AdoptionNotes = limit("adoption_notes", 2000)
	an.Description = limit("description", 4000)
	an.Microchip = limit("microchip", 60)
	an.AltID = limit("alt_id", 60)

	an.SkillOverride = nil
	if v, err := strconv.Atoi(form["skill_override"]); err == nil && v >= 1 && v <= 3 {
		an.SkillOverride = &v
	}
	an.FeedOverride = nil
	if form["feed_override"] != "" {
		v, err := strconv.Atoi(form["feed_override"])
		if err != nil || v < 1 || v > 365 {
			errs["feed_override"] = "Enter a number of days from 1 to 365, or leave it empty."
		} else {
			an.FeedOverride = &v
		}
	}
	var err error
	if an.FeeCents, err = units.ParseMoney(form["fee"]); err != nil {
		errs["fee"] = "Fee: " + err.Error() + "."
	}

	weightG := 0
	if isNew {
		an.Status = form["status"]
		if !validOption(statusOptions(store.InCareStatuses), an.Status) {
			an.Status = "quarantine"
		}
		an.LocationID = 0
		if id := atoi64(form["location_id"]); id > 0 {
			if l, err := a.store.LocationByID(r.Context(), id); err == nil && l.Active {
				an.LocationID = id
			} else {
				errs["location_id"] = "Pick a place from the list."
			}
		}
		if form["weight"] != "" {
			if weightG, err = units.ParseWeight(form["weight"], form["weight_unit"]); err != nil {
				errs["weight"] = "Weight: " + err.Error() + "."
			}
		}
	}
	return an, sp, form, errs, weightG
}

func (a *App) animalNewForm(w http.ResponseWriter, r *http.Request) {
	org, err := a.store.Org(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	an := store.Animal{Sex: "unknown", LifeStage: "adult", IntakeDate: todayIn(a.now(), org),
		IntakeType: "owner_surrender", IntakeCondition: "unknown", Status: "quarantine"}
	if id := atoi64(r.URL.Query().Get("species")); id > 0 {
		an.SpeciesID = id
	}
	a.animalFormPage(w, r, http.StatusOK, an, true, nil, nil, nil)
}

func (a *App) animalNewSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	an, sp, form, errs, weightG := a.parseAnimalForm(r, store.Animal{}, true, org)
	from, problem := a.readPersonChoice(r, "intake_person")
	if problem != "" {
		errs["intake_person"] = problem
	}
	var traits []store.AnimalTrait
	if sp.ID > 0 {
		if traits, err = a.parseTraitChoices(r, sp); err != nil {
			a.serverError(w, r, err)
			return
		}
	}
	if len(errs) > 0 {
		a.animalFormPage(w, r, http.StatusUnprocessableEntity, an, true, traits, form, errs)
		return
	}
	u := currentUser(r)
	now := a.now()
	var id int64
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		var err error
		if id, err = a.store.CreateAnimal(ctx, tx, an, u.ID, now); err != nil {
			return err
		}
		if err := a.store.SetAnimalTraits(ctx, tx, id, sp.ID, traits); err != nil {
			return err
		}
		if err := a.store.CopySpeciesRecurring(ctx, tx, id, sp.ID, an.IntakeDate, now); err != nil {
			return err
		}
		if !from.Empty() {
			pid, err := a.resolvePerson(r, tx, from, intakeTag(an.IntakeType), an.IntakeDate, u.ID)
			if err != nil {
				return err
			}
			if err := a.store.SetIntakePerson(ctx, tx, id, pid); err != nil {
				return err
			}
		}
		summary := fmt.Sprintf("Intake: %s, %s", labelOr(optionLabels(intakeTypes), an.IntakeType), sp.CommonName)
		if err := a.store.AddAnimalEvent(ctx, tx, id, "intake", summary, u.ID, now); err != nil {
			return err
		}
		if weightG > 0 {
			if _, err := a.store.AddCareLog(ctx, tx, store.CareLog{AnimalID: id, Kind: "weight", OccurredAt: now,
				UserID: u.ID, WeightG: weightG, Note: "Intake weight"}, now); err != nil {
				return err
			}
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionCreate, "animal", id,
			fmt.Sprintf("Intake of %s (A-%05d)", an.DisplayName(), id))
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, fmt.Sprintf("Intake saved. %s is A-%05d.", sp.CommonName, id))
	http.Redirect(w, r, fmt.Sprintf("/animals/%d", id), http.StatusSeeOther)
}

// intakeTag is the person tag implied by how an animal came in.
func intakeTag(intakeType string) string {
	switch intakeType {
	case "owner_surrender", "returned":
		return "surrenderer"
	case "transfer_in":
		return "partner"
	}
	return ""
}

func optionLabels(opts []Option) map[string]string {
	m := make(map[string]string, len(opts))
	for _, o := range opts {
		m[o.Value] = o.Label
	}
	return m
}

// loadAnimal fetches the {id} animal or writes 404/500.
func (a *App) loadAnimal(w http.ResponseWriter, r *http.Request) (store.Animal, bool) {
	id, ok := pathID(r)
	if !ok {
		a.notFound(w, r)
		return store.Animal{}, false
	}
	an, err := a.store.AnimalByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return store.Animal{}, false
	}
	if err != nil {
		a.serverError(w, r, err)
		return store.Animal{}, false
	}
	return an, true
}

func (a *App) animalEditForm(w http.ResponseWriter, r *http.Request) {
	an, ok := a.loadAnimal(w, r)
	if !ok {
		return
	}
	traits, err := a.store.AnimalTraits(r.Context(), []int64{an.ID})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.animalFormPage(w, r, http.StatusOK, an, false, traits[an.ID], nil, nil)
}

func (a *App) animalEditSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	orig, ok := a.loadAnimal(w, r)
	if !ok {
		return
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	an, sp, form, errs, _ := a.parseAnimalForm(r, orig, false, org)
	from, problem := a.readPersonChoice(r, "intake_person")
	if problem != "" {
		errs["intake_person"] = problem
	}
	var traits []store.AnimalTrait
	if sp.ID > 0 {
		if traits, err = a.parseTraitChoices(r, sp); err != nil {
			a.serverError(w, r, err)
			return
		}
	}
	if len(errs) > 0 {
		a.animalFormPage(w, r, http.StatusUnprocessableEntity, an, false, traits, form, errs)
		return
	}
	u := currentUser(r)
	now := a.now()
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.UpdateAnimal(ctx, tx, an, now); err != nil {
			return err
		}
		if err := a.store.SetAnimalTraits(ctx, tx, an.ID, sp.ID, traits); err != nil {
			return err
		}
		if !from.Empty() && from.ID != orig.IntakePersonID {
			pid, err := a.resolvePerson(r, tx, from, intakeTag(an.IntakeType), an.IntakeDate, u.ID)
			if err != nil {
				return err
			}
			if err := a.store.SetIntakePerson(ctx, tx, an.ID, pid); err != nil {
				return err
			}
		}
		if orig.SpeciesID != an.SpeciesID {
			if err := a.store.AddAnimalEvent(ctx, tx, an.ID, "edited", "Species changed to "+sp.CommonName, u.ID, now); err != nil {
				return err
			}
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "animal", an.ID, "Edited "+an.DisplayName())
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Saved "+an.DisplayName()+".")
	http.Redirect(w, r, fmt.Sprintf("/animals/%d", an.ID), http.StatusSeeOther)
}

// --- status, move, brumation, delete ---

func (a *App) animalStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	an, ok := a.loadAnimal(w, r)
	if !ok {
		return
	}
	back := fmt.Sprintf("/animals/%d", an.ID)
	status := r.PostFormValue("status")
	if isLeftStatus(status) {
		http.Redirect(w, r, fmt.Sprintf("/animals/%d/outcome", an.ID), http.StatusSeeOther)
		return
	}
	if !validStatus(status) {
		a.flash(w, r, "Pick a status.")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	date, notes := "", ""
	if isLeftStatus(status) {
		var ok bool
		date, ok = parseDate(r.PostFormValue("outcome_date"))
		if !ok || date == "" {
			date = todayIn(a.now(), org)
		}
		notes = strings.TrimSpace(r.PostFormValue("outcome_notes"))
		if len([]rune(notes)) > 2000 {
			notes = string([]rune(notes)[:2000])
		}
	}
	u := currentUser(r)
	now := a.now()
	summary := "Status: " + statusLabels[status]
	if date != "" {
		summary += " on " + date
	}
	if notes != "" {
		summary += ". " + notes
	}
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.SetAnimalOutcome(ctx, tx, an.ID, status, date, notes, now); err != nil {
			return err
		}
		if err := a.store.AddAnimalEvent(ctx, tx, an.ID, "status", summary, u.ID, now); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "animal", an.ID, an.DisplayName()+": "+summary)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Status updated: "+statusLabels[status]+".")
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (a *App) animalMove(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	an, ok := a.loadAnimal(w, r)
	if !ok {
		return
	}
	back := fmt.Sprintf("/animals/%d", an.ID)
	locID := atoi64(r.PostFormValue("location_id"))
	name := "no set place"
	if locID > 0 {
		l, err := a.store.LocationByID(ctx, locID)
		if err != nil || !l.Active {
			a.flash(w, r, "That place no longer exists.")
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		name = l.Name
		if l.ParentName != "" {
			name = l.ParentName + " › " + l.Name
		}
	}
	u := currentUser(r)
	now := a.now()
	err := a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.SetAnimalLocation(ctx, tx, an.ID, locID, now); err != nil {
			return err
		}
		if err := a.store.AddAnimalEvent(ctx, tx, an.ID, "moved", "Moved to "+name, u.ID, now); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "animal", an.ID, an.DisplayName()+" moved to "+name)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, an.DisplayName()+" moved to "+name+".")
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (a *App) animalBrumation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	an, ok := a.loadAnimal(w, r)
	if !ok {
		return
	}
	on := r.PostFormValue("brumating") == "1"
	summary := "Brumation ended"
	if on {
		summary = "Brumating: feeding alerts paused"
	}
	u := currentUser(r)
	now := a.now()
	err := a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.SetAnimalBrumating(ctx, tx, an.ID, on, now); err != nil {
			return err
		}
		if err := a.store.AddAnimalEvent(ctx, tx, an.ID, "brumation", summary, u.ID, now); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "animal", an.ID, an.DisplayName()+": "+summary)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, summary+".")
	http.Redirect(w, r, fmt.Sprintf("/animals/%d", an.ID), http.StatusSeeOther)
}

func (a *App) animalDelete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	an, ok := a.loadAnimal(w, r)
	if !ok {
		return
	}
	if r.PostFormValue("confirm") != an.Tag() {
		a.flash(w, r, "To delete, type the animal's ID ("+an.Tag()+") exactly.")
		http.Redirect(w, r, fmt.Sprintf("/animals/%d", an.ID), http.StatusSeeOther)
		return
	}
	files, err := a.store.FilesFor(ctx, "animal", an.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	u := currentUser(r)
	now := a.now()
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		for _, f := range files {
			if err := a.store.DeleteFile(ctx, tx, f.ID); err != nil {
				return err
			}
		}
		if err := a.store.DeleteAnimal(ctx, tx, an.ID); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionDelete, "animal", an.ID,
			fmt.Sprintf("Deleted the record for %s (%s, %s)", an.DisplayName(), an.Tag(), an.SpeciesName))
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	for _, f := range files { // after commit; a leftover file is harmless, a missing row is not
		a.removeStoredFile(f)
	}
	a.flash(w, r, "Deleted "+an.DisplayName()+".")
	http.Redirect(w, r, "/animals", http.StatusSeeOther)
}

func (a *App) removeStoredFile(f store.File) {
	for _, p := range []string{f.Path, f.ThumbPath} {
		if p == "" {
			continue
		}
		if err := os.Remove(filepath.Join(a.cfg.DataDir, "files", filepath.FromSlash(p))); err != nil && !os.IsNotExist(err) {
			a.log.Error("removing file", "path", p, "err", err)
		}
	}
}

// --- profile ---

type timelineView struct {
	store.TimelineItem
	Title     string
	Detail    string
	When      string
	CanDelete bool
}

type animalPageData struct {
	Animal         store.Animal
	Species        store.Species
	Morph          string
	Photos         []store.File
	Timeline       []timelineView
	FoodButtons    []string
	FeedEvery      int
	LastFedAgo     string
	LastWeight     string
	LastWeightAgo  string
	Age            string
	SuggestedFee   *int64
	CanEdit        bool
	CanDelete      bool
	Locations      []store.Location
	InCareStatuses []Option
	LeftStatuses   []Option
	WeightUnits    []string
	DefaultUnit    string
	MaxWhen        string
	Today          string
	Medical        animalMedical
}

func (a *App) animalPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	an, ok := a.loadAnimal(w, r)
	if !ok {
		return
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	sp, err := a.store.SpeciesByID(ctx, an.SpeciesID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	traitMap, err := a.store.AnimalTraits(ctx, []int64{an.ID})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	traits := traitMap[an.ID]
	photos, err := a.store.FilesFor(ctx, "animal", an.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	items, err := a.store.Timeline(ctx, an.ID, 60)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	fees, err := a.store.TraitFees(ctx, sp.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	lastFood, err := a.store.LastFoodItem(ctx, an.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	u := currentUser(r)
	now := a.now()
	loc := orgLocation(org)

	d := animalPageData{Animal: an, Species: sp, Morph: morphName(sp.VariantKind, traits), Photos: photos,
		FeedEvery: feedInterval(an, sp), CanEdit: u.Role.AtLeast(store.RoleStaff), CanDelete: u.Role.AtLeast(store.RoleAdmin),
		InCareStatuses: statusOptions(store.InCareStatuses), LeftStatuses: statusOptions(store.LeftStatuses),
		WeightUnits: units.WeightUnits, DefaultUnit: units.DefaultWeightUnit(org.WeightUnits),
		MaxWhen: now.In(loc).Format("2006-01-02T15:04"), Today: todayIn(now, org),
		Age: ageText(an.BirthDate, an.BirthEstimated, now.In(loc))}
	if an.LastFedAt != "" {
		d.LastFedAgo = ago(an.LastFedAt, now, org.TimeZone)
	}
	if an.LastWeightG != nil {
		d.LastWeight = units.FormatWeight(*an.LastWeightG, org.WeightUnits)
		d.LastWeightAgo = ago(an.LastWeightAt, now, org.TimeZone)
	}
	d.SuggestedFee = suggestedFee(sp, traits, fees)
	if d.CanEdit {
		if d.Locations, err = a.store.ListLocations(ctx, false); err != nil {
			a.serverError(w, r, err)
			return
		}
	}
	// Quick "Fed" buttons: last food used first, then the species list.
	seen := map[string]bool{}
	for _, f := range append([]string{lastFood}, sp.FoodItems...) {
		if f != "" && !seen[f] {
			seen[f] = true
			d.FoodButtons = append(d.FoodButtons, f)
		}
	}
	for _, it := range items {
		d.Timeline = append(d.Timeline, a.timelineView(it, u, org, now))
	}
	if d.Medical, err = a.loadAnimalMedical(r, an.ID, d.CanEdit, now, org); err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "animal", Page{Title: an.DisplayName(), Active: "animals", Org: org,
		FlashInline: true, Data: d})
}

func (a *App) timelineView(it store.TimelineItem, u *store.User, org store.Org, now time.Time) timelineView {
	v := timelineView{TimelineItem: it, When: ago(it.At, now, org.TimeZone)}
	if it.Source == "event" {
		v.Title = it.Note
		return v
	}
	v.Title = labelOr(logLabels, it.Kind)
	switch it.Kind {
	case "fed":
		if it.FoodItem != "" {
			v.Title += ": " + it.FoodItem
		}
		if it.Quantity > 1 {
			v.Title += fmt.Sprintf(" ×%d", it.Quantity)
		}
	case "shed":
		v.Title = labelOr(shedLabels, it.ShedQuality)
	case "weight":
		v.Title += ": " + units.FormatWeight(it.WeightG, org.WeightUnits)
	}
	v.Detail = it.Note
	created, _ := store.ParseTime(it.CreatedAt)
	v.CanDelete = u.Role.AtLeast(store.RoleAdmin) || (it.UserID == u.ID && now.Sub(created) < 24*time.Hour)
	return v
}
