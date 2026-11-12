package app

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"

	"github.com/leethobbit/open-rescue/internal/store"
	"github.com/leethobbit/open-rescue/internal/units"
)

var outcomeOptions = []Option{
	{"adopted", "Adopted"}, {"transferred_out", "Transferred to another rescue or shelter"},
	{"returned_to_owner", "Returned to its owner"}, {"released", "Released (wildlife)"},
	{"died", "Died in our care"}, {"euthanized", "Euthanized"},
}

// outcomes that require a person, and the tag that person gets.
var outcomeNeedsPerson = map[string]string{"adopted": "adopter", "returned_to_owner": "surrenderer"}

// feeMethods are the ways an adoption fee can be paid (not in-kind).
var feeMethods = []Option{{"cash", "Cash"}, {"check", "Check"}, {"card", "Card"}, {"online", "Online"}, {"other", "Other"}}

type outcomePageData struct {
	Animal       store.Animal
	Options      []Option
	Picker       personPickerData
	SuggestedFee string
	Warnings     []string
	Today        string
	Methods      []Option
}

func (a *App) outcomeForm(w http.ResponseWriter, r *http.Request) {
	an, ok := a.loadAnimal(w, r)
	if !ok {
		return
	}
	a.outcomePage(w, r, http.StatusOK, an, nil, nil, nil)
}

func (a *App) outcomePage(w http.ResponseWriter, r *http.Request, status int, an store.Animal, form, errs map[string]string, warnings []string) {
	ctx := r.Context()
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	if !an.InCare() {
		a.flash(w, r, an.DisplayName()+" has already left the rescue. Change the status to bring it back into care first.")
		http.Redirect(w, r, fmt.Sprintf("/animals/%d", an.ID), http.StatusSeeOther)
		return
	}
	d := outcomePageData{Animal: an, Options: outcomeOptions, Methods: feeMethods, Warnings: warnings, Today: todayIn(a.now(), org),
		Picker: personPickerData{Field: "person_id", Label: "Who is taking the animal?",
			Hint: "Needed for adoptions and returns to an owner. For transfers, pick the partner organization.", AllowNew: true}}
	// Prefill the fee from the animal, else the suggested fee.
	fee := an.FeeCents
	if fee == nil {
		sp, err := a.store.SpeciesByID(ctx, an.SpeciesID)
		if err == nil {
			traits, _ := a.store.AnimalTraits(ctx, []int64{an.ID})
			fees, _ := a.store.TraitFees(ctx, sp.ID)
			fee = suggestedFee(sp, traits[an.ID], fees)
		}
	}
	if form == nil {
		form = map[string]string{"outcome": "adopted", "date": d.Today, "fee": units.MoneyInput(fee), "method": "cash"}
	}
	if id := atoi64(form["person_id"]); id > 0 {
		if p, err := a.store.PersonByID(ctx, id); err == nil {
			d.Picker.Selected = &p
		}
	}
	a.render(w, r, status, "outcome", Page{Title: "Outcome for " + an.DisplayName(), Active: "animals", Org: org,
		Form: form, Errors: errs, Data: d})
}

func (a *App) outcomeSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	an, ok := a.loadAnimal(w, r)
	if !ok {
		return
	}
	if !an.InCare() {
		a.notFound(w, r)
		return
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	_ = r.ParseForm()
	form := map[string]string{}
	for _, k := range []string{"outcome", "date", "fee", "method", "notes", "person_id"} {
		form[k] = strings.TrimSpace(r.PostFormValue(k))
	}
	errs := map[string]string{}
	today := todayIn(a.now(), org)
	outcome := form["outcome"]
	if !validOption(outcomeOptions, outcome) {
		errs["outcome"] = "Pick what happened."
	}
	date, ok := parseDate(form["date"])
	switch {
	case !ok || date == "":
		errs["date"] = "Enter the date."
	case date > today:
		errs["date"] = "The date can't be in the future."
	case date < an.IntakeDate:
		errs["date"] = "The date can't be before the animal arrived (" + an.IntakeDate + ")."
	}
	choice, problem := a.readPersonChoice(r, "person_id")
	if problem != "" {
		errs["person_id"] = problem
	} else if outcomeNeedsPerson[outcome] != "" && choice.Empty() {
		errs["person_id"] = "Choose or add the person taking the animal."
	}
	var fee *int64
	if outcome == "adopted" {
		if fee, err = units.ParseMoney(form["fee"]); err != nil {
			errs["fee"] = "Fee: " + err.Error() + "."
		}
		if form["method"] == "" || form["method"] == "in_kind" || methodLabels[form["method"]] == "" {
			form["method"] = "other"
		}
	}
	if len([]rune(form["notes"])) > 2000 {
		errs["notes"] = "Keep notes under 2000 characters."
	}
	if len(errs) > 0 {
		a.outcomePage(w, r, http.StatusUnprocessableEntity, an, form, errs, nil)
		return
	}

	// Warnings that need a deliberate "yes, continue".
	var warnings []string
	if choice.ID > 0 && (outcome == "adopted" || outcome == "returned_to_owner") {
		p, err := a.store.PersonByID(ctx, choice.ID)
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		if p.DoNotAdopt {
			warnings = append(warnings, fmt.Sprintf("%s is on the do-not-adopt list: %s", p.Name(), p.DNAReason))
		}
		if outcome == "adopted" {
			switch {
			case p.Skill == nil && an.Skill() >= 2:
				warnings = append(warnings, fmt.Sprintf("%s needs an %s owner, and %s's experience isn't recorded.",
					an.SpeciesName, strings.ToLower(skillLabels[fmt.Sprint(an.Skill())]), p.Name()))
			case p.Skill != nil && *p.Skill < an.Skill():
				warnings = append(warnings, fmt.Sprintf("%s needs: %s. %s is recorded as: %s.", an.DisplayName(),
					skillLabels[fmt.Sprint(an.Skill())], p.Name(), skillLabels[fmt.Sprint(*p.Skill)]))
			}
		}
	}
	if len(warnings) > 0 && r.PostFormValue("confirm") != "1" {
		a.outcomePage(w, r, http.StatusUnprocessableEntity, an, form, nil, warnings)
		return
	}

	u := currentUser(r)
	now := a.now()
	tag := outcomeNeedsPerson[outcome]
	if outcome == "transferred_out" {
		tag = "partner"
	}
	var personName string
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		pid, err := a.resolvePerson(r, tx, choice, tag, today, u.ID)
		if err != nil {
			return err
		}
		if pid > 0 {
			p, err := a.store.PersonName(ctx, tx, pid)
			if err != nil {
				return err
			}
			personName = p
		}
		if err := a.store.RecordOutcome(ctx, tx, an.ID, outcome, date, pid, fee, form["notes"], now); err != nil {
			return err
		}
		if fee != nil && *fee > 0 { // the fee goes in the money ledger too
			e := store.LedgerEntry{Date: date, Kind: "adoption_fee", AmountCents: *fee, Method: form["method"],
				PersonID: pid, AnimalID: an.ID, Note: "Recorded with the adoption"}
			lid, err := a.store.CreateLedger(ctx, tx, e, u.ID, now)
			if err != nil {
				return err
			}
			if err := a.store.Audit(ctx, tx, now, u.ID, store.ActionCreate, "money", lid, "Adoption fee "+
				units.FormatMoney(*fee, org.Currency)+" · "+an.DisplayName()); err != nil {
				return err
			}
		}
		summary := labelOr(statusLabels, outcome) + " on " + date
		if personName != "" {
			summary += " · " + personName
		}
		if fee != nil && *fee > 0 {
			summary += " · fee " + units.FormatMoney(*fee, org.Currency)
		}
		if len(warnings) > 0 {
			summary += " (warnings acknowledged)"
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
	a.flash(w, r, fmt.Sprintf("Recorded: %s %s.", an.DisplayName(), strings.ToLower(labelOr(statusLabels, outcome))))
	http.Redirect(w, r, fmt.Sprintf("/animals/%d", an.ID), http.StatusSeeOther)
}

// --- fosters ---

func (a *App) fosterStart(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	an, ok := a.loadAnimal(w, r)
	if !ok {
		return
	}
	back := fmt.Sprintf("/animals/%d", an.ID)
	fail := func(msg string) {
		a.flash(w, r, msg)
		http.Redirect(w, r, back, http.StatusSeeOther)
	}
	if !an.InCare() {
		fail("Only animals in our care can go to a foster home.")
		return
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	choice, problem := a.readPersonChoice(r, "foster_id")
	if problem != "" {
		fail(problem)
		return
	}
	if choice.Empty() {
		fail("Choose or add the foster.")
		return
	}
	if choice.ID > 0 {
		if p, err := a.store.PersonByID(ctx, choice.ID); err == nil && p.DoNotAdopt && r.PostFormValue("confirm") != "1" {
			fail(p.Name() + " is on the do-not-adopt list (" + p.DNAReason + "). Choose someone else.")
			return
		}
	}
	today := todayIn(a.now(), org)
	u := currentUser(r)
	now := a.now()
	var name string
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		pid, err := a.resolvePerson(r, tx, choice, "foster", today, u.ID)
		if err != nil {
			return err
		}
		if name, err = a.store.PersonName(ctx, tx, pid); err != nil {
			return err
		}
		if err := a.store.StartFoster(ctx, tx, an.ID, pid, today, now); err != nil {
			return err
		}
		if err := a.store.AddAnimalEvent(ctx, tx, an.ID, "moved", "Placed in foster with "+name, u.ID, now); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "animal", an.ID, an.DisplayName()+" placed in foster with "+name)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, an.DisplayName()+" is now in foster with "+name+".")
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (a *App) fosterEnd(w http.ResponseWriter, r *http.Request) {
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
	u := currentUser(r)
	now := a.now()
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.EndFoster(ctx, tx, an.ID, todayIn(now, org), now); err != nil {
			return err
		}
		if err := a.store.AddAnimalEvent(ctx, tx, an.ID, "moved", "Back from foster with "+an.FosterName, u.ID, now); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "animal", an.ID, an.DisplayName()+" back from foster")
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, an.DisplayName()+" is back from foster. Set where it's kept below.")
	http.Redirect(w, r, fmt.Sprintf("/animals/%d", an.ID), http.StatusSeeOther)
}
