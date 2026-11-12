package app

import (
	"database/sql"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
	"github.com/leethobbit/open-rescue/internal/units"
)

// Printables (spec §4.9): plain pages with print CSS, no PDF library. Each
// has a no-print toolbar (Back, Print) and prints cleanly from any browser.

// maxCards caps a batch of enclosure cards (about 25 sheets of paper).
const maxCards = 200

// printAnimal loads what every animal printable needs.
type printAnimal struct {
	Animal    store.Animal
	Species   store.Species
	Morph     string
	Age       string
	FeedEvery int
	Weight    string
}

func (a *App) loadPrintAnimal(w http.ResponseWriter, r *http.Request, org store.Org) (printAnimal, bool) {
	ctx := r.Context()
	an, ok := a.loadAnimal(w, r)
	if !ok {
		return printAnimal{}, false
	}
	sp, err := a.store.SpeciesByID(ctx, an.SpeciesID)
	if err != nil {
		a.serverError(w, r, err)
		return printAnimal{}, false
	}
	traits, err := a.store.AnimalTraits(ctx, []int64{an.ID})
	if err != nil {
		a.serverError(w, r, err)
		return printAnimal{}, false
	}
	p := printAnimal{Animal: an, Species: sp, Morph: morphName(sp.VariantKind, traits[an.ID]),
		Age: ageText(an.BirthDate, an.BirthEstimated, a.now().In(orgLocation(org))), FeedEvery: feedInterval(an, sp)}
	if an.LastWeightG != nil {
		p.Weight = units.FormatWeight(*an.LastWeightG, org.WeightUnits)
	}
	return p, true
}

// --- care sheet for adopters ---

type feedingRow struct {
	Date, Food string
	Refused    bool
}

type careSheetData struct {
	printAnimal
	Feedings   []feedingRow
	Today      string
	OrgAddress []string
}

func (a *App) careSheet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	p, ok := a.loadPrintAnimal(w, r, org)
	if !ok {
		return
	}
	items, err := a.store.Timeline(ctx, p.Animal.ID, 80)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	loc := orgLocation(org)
	d := careSheetData{printAnimal: p, Today: a.now().In(loc).Format("January 2, 2006"), OrgAddress: splitLines(org.Address)}
	for _, it := range items {
		if it.Source != "log" || (it.Kind != "fed" && it.Kind != "refused") {
			continue
		}
		t, err := store.ParseTime(it.At)
		if err != nil {
			continue
		}
		food := it.FoodItem
		if it.Quantity > 1 {
			food = fmt.Sprintf("%s ×%d", food, it.Quantity)
		}
		d.Feedings = append(d.Feedings, feedingRow{Date: t.In(loc).Format("Jan 2"), Food: food, Refused: it.Kind == "refused"})
		if len(d.Feedings) == 8 {
			break
		}
	}
	a.render(w, r, http.StatusOK, "care_sheet", Page{Title: "Care sheet: " + p.Animal.DisplayName(), Active: "animals",
		Org: org, Data: d})
}

// --- enclosure cards ---

type cardView struct {
	Animal    store.Animal
	Morph     string
	FeedEvery int
	Foods     []string
	Venomous  bool
}

type cardsData struct {
	Cards     []cardView
	Back      string
	Truncated bool
}

func (a *App) enclosureCard(w http.ResponseWriter, r *http.Request) {
	org, err := a.store.Org(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	p, ok := a.loadPrintAnimal(w, r, org)
	if !ok {
		return
	}
	c := cardView{Animal: p.Animal, Morph: p.Morph, FeedEvery: p.FeedEvery, Foods: p.Species.FoodItems, Venomous: p.Species.Venomous}
	a.render(w, r, http.StatusOK, "print_cards", Page{Title: "Enclosure card: " + p.Animal.DisplayName(), Active: "animals",
		Org: org, Data: cardsData{Cards: []cardView{c}, Back: fmt.Sprintf("/animals/%d", p.Animal.ID)}})
}

// enclosureCards prints a card for every animal matching the Animals list
// filters (for example one room), so a whole rack can be labeled at once.
func (a *App) enclosureCards(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	qs := r.URL.Query()
	f := store.AnimalFilter{Group: qs.Get("group"), SpeciesID: atoi64(qs.Get("species")), LocationID: atoi64(qs.Get("location")),
		Query: strings.TrimSpace(qs.Get("q")), Limit: maxCards}
	if !validOption(animalGroups, f.Group) {
		f.Group = "in_care"
	}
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
	species, err := a.store.ListSpecies(ctx, store.SpeciesFilter{})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	byID := make(map[int64]store.Species, len(species))
	for _, sp := range species {
		byID[sp.ID] = sp
	}
	// Group cards by place so a room's cards print together, in enclosure order.
	sort.SliceStable(list, func(i, j int) bool {
		if pi, pj := list[i].Place(), list[j].Place(); pi != pj {
			return pi < pj
		}
		return list[i].DisplayName() < list[j].DisplayName()
	})
	d := cardsData{Back: "/animals?" + r.URL.RawQuery, Truncated: total > len(list)}
	for _, an := range list {
		sp := byID[an.SpeciesID]
		d.Cards = append(d.Cards, cardView{Animal: an, Morph: morphName(sp.VariantKind, traits[an.ID]),
			FeedEvery: feedInterval(an, sp), Foods: sp.FoodItems, Venomous: sp.Venomous})
	}
	a.render(w, r, http.StatusOK, "print_cards", Page{Title: "Enclosure cards", Active: "animals", Data: d})
}

// --- adoption record ---

// blank is printed where the record has nothing yet, for filling in by hand.
const blank = "____________________"

type adoptionData struct {
	printAnimal
	Adopted      bool
	AdopterLines []string
	Date         string
	Fee          string
	Paragraphs   []string
	OrgAddress   []string
	Problems     []string
}

func (a *App) adoptionRecord(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	p, ok := a.loadPrintAnimal(w, r, org)
	if !ok {
		return
	}
	an := p.Animal
	d := adoptionData{printAnimal: p, Adopted: an.Status == "adopted", OrgAddress: splitLines(org.Address)}
	adopter, date, fee := blank, blank, blank
	if d.Adopted {
		if an.OutcomePersonID != 0 {
			per, err := a.store.PersonByID(ctx, an.OutcomePersonID)
			if err != nil {
				a.serverError(w, r, err)
				return
			}
			adopter = per.Name()
			d.AdopterLines = personLines(per)
		}
		if t, err := time.Parse("2006-01-02", an.OutcomeDate); err == nil {
			date = t.Format("January 2, 2006")
		}
		if an.OutcomeFeeCents != nil {
			fee = units.FormatMoney(*an.OutcomeFeeCents, org.Currency)
		}
	} else {
		d.Problems = append(d.Problems, an.DisplayName()+" hasn't been adopted yet, so the adopter, date and fee are left blank "+
			"to fill in by hand. Record the adoption first to print them.")
		if an.FeeCents != nil {
			fee = units.FormatMoney(*an.FeeCents, org.Currency)
		}
	}
	if org.Address == "" {
		d.Problems = append(d.Problems, "Your rescue's mailing address is empty. Add it under Settings → Paperwork.")
	}
	d.Date, d.Fee = date, fee
	// {species} is the species name only; the morph is in the animal table.
	text := fillLetter(org.AdoptionTemplate, map[string]string{"adopter": adopter, "animal": an.DisplayName(), "tag": an.Tag(),
		"species": an.SpeciesName, "rescue": org.Name, "date": date, "fee": fee})
	for _, para := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n") {
		if para = strings.TrimSpace(para); para != "" {
			d.Paragraphs = append(d.Paragraphs, para)
		}
	}
	a.render(w, r, http.StatusOK, "adoption_record", Page{Title: "Adoption record: " + an.DisplayName(), Active: "animals",
		Org: org, Data: d})
}

// personLines is a person's name, mailing address and contact details, one per line.
func personLines(p store.Person) []string {
	lines := []string{p.Name()}
	lines = append(lines, splitLines(p.Address)...)
	city := strings.TrimSpace(p.City)
	if region := strings.TrimSpace(p.Region); region != "" {
		if city != "" {
			city += ", "
		}
		city += region
	}
	if city = strings.TrimSpace(city + " " + strings.TrimSpace(p.PostalCode)); city != "" {
		lines = append(lines, city)
	}
	for _, c := range []string{p.Phone, p.Email} {
		if c = strings.TrimSpace(c); c != "" {
			lines = append(lines, c)
		}
	}
	return lines
}

// --- settings: paperwork ---

func (a *App) paperworkSettings(w http.ResponseWriter, r *http.Request) {
	org, err := a.store.Org(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "paperwork_settings", Page{Title: "Settings", Active: "settings", Sub: "paperwork", Org: org,
		Form: map[string]string{"org_address": org.Address, "adoption_template": org.AdoptionTemplate}})
}

func (a *App) paperworkSettingsSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	form := map[string]string{
		"org_address":       strings.TrimSpace(r.PostFormValue("org_address")),
		"adoption_template": strings.TrimSpace(r.PostFormValue("adoption_template")),
	}
	if r.PostFormValue("reset") == "1" {
		form["adoption_template"] = store.DefaultAdoptionTemplate
	}
	errs := map[string]string{}
	for k, max := range map[string]int{"org_address": 400, "adoption_template": 8000} {
		if len([]rune(form[k])) > max {
			errs[k] = fmt.Sprintf("Keep this under %d characters.", max)
		}
	}
	if form["adoption_template"] == "" {
		errs["adoption_template"] = "The agreement can't be empty. Use \"Put back the original wording\" to start over."
	}
	if len(errs) > 0 {
		a.render(w, r, http.StatusUnprocessableEntity, "paperwork_settings", Page{Title: "Settings", Active: "settings",
			Sub: "paperwork", Form: form, Errors: errs})
		return
	}
	u, now := currentUser(r), a.now()
	err := a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.SetSetting(ctx, tx, store.KeyOrgAddress, form["org_address"]); err != nil {
			return err
		}
		if err := a.store.SetSetting(ctx, tx, store.KeyAdoptionTemplate, form["adoption_template"]); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "settings", 0, "Paperwork settings")
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Paperwork settings saved.")
	http.Redirect(w, r, "/settings/paperwork", http.StatusSeeOther)
}
