package app

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
	"github.com/leethobbit/open-rescue/internal/units"
)

// LetterThresholdCents is the U.S. rule: gifts of $250 or more need a written acknowledgment.
const LetterThresholdCents = 25000

var (
	ledgerKindLabels = map[string]string{"donation": "Donation", "adoption_fee": "Adoption fee", "grant": "Grant",
		"other_income": "Other income", "expense": "Expense"}
	ledgerKindOptions = optionsFrom(store.LedgerKinds, ledgerKindLabels)
	methodLabels      = map[string]string{"cash": "Cash", "check": "Check", "card": "Card", "online": "Online (PayPal, Venmo…)",
		"in_kind": "In-kind (items, not money)", "other": "Other"}
	methodOptions = optionsFrom(store.PaymentMethods, methodLabels)
	moneyDirs     = []Option{{"", "Everything"}, {"in", "Money in"}, {"out", "Money out"}}
	// Who an income entry tags the person as.
	ledgerTag = map[string]string{"donation": "donor", "grant": "donor", "adoption_fee": "adopter"}
)

func moneyURL(id int64) string { return fmt.Sprintf("/money/%d", id) }

// --- list ---

type moneyData struct {
	MonthLabel string
	Month      string // first day of the month shown, YYYY-MM-DD
	PrevURL    string
	NextURL    string
	ThisMonth  store.Totals
	Year       store.Totals
	YearNum    int
	Entries    []store.LedgerEntry
	Dir        string
	Dirs       []Option
	LettersDue []store.LedgerEntry
	Threshold  int64
	IsCurrent  bool
}

func (a *App) moneyPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	today := todayIn(a.now(), org)
	anchor, ok := parseDate(r.URL.Query().Get("month"))
	if !ok || anchor == "" {
		anchor = today
	}
	m, _ := time.Parse("2006-01-02", anchor)
	first := time.Date(m.Year(), m.Month(), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1)
	d := moneyData{MonthLabel: first.Format("January 2006"), Month: first.Format("2006-01-02"), Dirs: moneyDirs,
		YearNum: first.Year(), Threshold: LetterThresholdCents, IsCurrent: today[:7] == anchor[:7]}
	d.Dir = r.URL.Query().Get("dir")
	if !validOption(moneyDirs, d.Dir) {
		d.Dir = ""
	}
	link := func(t time.Time) string {
		v := url.Values{"month": {t.Format("2006-01-02")}}
		if d.Dir != "" {
			v.Set("dir", d.Dir)
		}
		return "/money?" + v.Encode()
	}
	d.PrevURL, d.NextURL = link(first.AddDate(0, -1, 0)), link(first.AddDate(0, 1, 0))
	if d.ThisMonth, err = a.store.LedgerTotals(ctx, first.Format("2006-01-02"), last.Format("2006-01-02")); err != nil {
		a.serverError(w, r, err)
		return
	}
	yearEnd := last.Format("2006-01-02")
	if d.IsCurrent {
		yearEnd = today
	}
	if d.Year, err = a.store.LedgerTotals(ctx, fmt.Sprintf("%d-01-01", first.Year()), yearEnd); err != nil {
		a.serverError(w, r, err)
		return
	}
	if d.Entries, err = a.store.ListLedger(ctx, store.LedgerFilter{From: first.Format("2006-01-02"),
		To: last.Format("2006-01-02"), Direction: d.Dir}); err != nil {
		a.serverError(w, r, err)
		return
	}
	since := a.now().AddDate(-1, 0, 0).Format("2006-01-02")
	if d.LettersDue, err = a.store.LettersDue(ctx, since, LetterThresholdCents); err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "money", Page{Title: "Money", Active: "money", Org: org, Data: d})
}

// --- create / edit ---

type moneyFormData struct {
	IsNew      bool
	Entry      store.LedgerEntry
	Kinds      []Option
	Methods    []Option
	Categories []store.Category
	Animals    []store.Animal
	Picker     personPickerData
}

func ledgerToForm(e store.LedgerEntry) map[string]string {
	f := map[string]string{"kind": e.Kind, "date": e.Date, "method": e.Method, "payee": e.Payee,
		"in_kind": e.InKind, "reference": e.Reference, "note": e.Note, "amount": units.MoneyInput(&e.AmountCents)}
	if e.CategoryID != 0 {
		f["category_id"] = strconv.FormatInt(e.CategoryID, 10)
	}
	if e.AnimalID != 0 {
		f["animal_id"] = strconv.FormatInt(e.AnimalID, 10)
	}
	return f
}

func (a *App) moneyFormPage(w http.ResponseWriter, r *http.Request, status int, d moneyFormData, form, errs map[string]string) {
	ctx := r.Context()
	var err error
	if d.Categories, err = a.store.Categories(ctx, false); err != nil {
		a.serverError(w, r, err)
		return
	}
	if id := d.Entry.CategoryID; id != 0 { // keep a category that has since been retired
		found := false
		for _, c := range d.Categories {
			found = found || c.ID == id
		}
		if !found {
			if c, err := a.store.CategoryByID(ctx, id); err == nil {
				d.Categories = append(d.Categories, c)
			}
		}
	}
	if d.Animals, _, err = a.store.ListAnimals(ctx, store.AnimalFilter{Group: "all", Limit: 500}); err != nil {
		a.serverError(w, r, err)
		return
	}
	d.Kinds, d.Methods = ledgerKindOptions, methodOptions
	d.Picker = personPickerData{Field: "person_id", Label: "From", AllowNew: true,
		Hint: "Who gave or paid it. Leave empty for an anonymous gift."}
	if d.Entry.PersonID != 0 {
		if p, err := a.store.PersonByID(ctx, d.Entry.PersonID); err == nil {
			d.Picker.Selected = &p
		}
	}
	title := "Record money"
	if !d.IsNew {
		title = "Edit " + strings.ToLower(ledgerKindLabels[d.Entry.Kind])
	}
	a.render(w, r, status, "money_form", Page{Title: title, Active: "money", Form: form, Errors: errs, Data: d})
}

func (a *App) parseMoneyForm(r *http.Request, e store.LedgerEntry, today string) (store.LedgerEntry, personChoice, map[string]string, map[string]string) {
	ctx := r.Context()
	form := map[string]string{}
	for _, k := range []string{"kind", "date", "amount", "method", "category_id", "payee", "animal_id", "in_kind", "reference", "note"} {
		form[k] = strings.TrimSpace(r.PostFormValue(k))
	}
	errs := map[string]string{}
	e.Kind = form["kind"]
	if ledgerKindLabels[e.Kind] == "" {
		errs["kind"] = "Pick what kind of money this is."
	}
	date, ok := parseDate(form["date"])
	switch {
	case !ok || date == "":
		errs["date"] = "Enter the date."
	case date > today:
		errs["date"] = "The date can't be in the future."
	}
	e.Date = date
	e.Method = form["method"]
	if methodLabels[e.Method] == "" {
		errs["method"] = "Pick how it was paid."
	}
	inKind := e.Method == "in_kind"
	if inKind && e.Kind != "donation" {
		errs["method"] = "Only donations can be in-kind."
	}
	amount, err := units.ParseMoney(form["amount"])
	switch {
	case err != nil:
		errs["amount"] = "Amount: " + err.Error() + "."
	case amount == nil && !inKind:
		errs["amount"] = "Enter the amount."
	case amount != nil && *amount == 0 && !inKind:
		errs["amount"] = "The amount can't be zero."
	}
	e.AmountCents = 0
	if amount != nil {
		e.AmountCents = *amount
	}
	e.InKind = ""
	if inKind {
		e.InKind = form["in_kind"]
		if e.InKind == "" {
			errs["in_kind"] = "Describe what was donated."
		}
	}
	e.CategoryID, e.Payee = 0, ""
	var choice personChoice
	if e.Kind == "expense" {
		if id := atoi64(form["category_id"]); id > 0 {
			if _, err := a.store.CategoryByID(ctx, id); err != nil {
				errs["category_id"] = "That category no longer exists."
			}
			e.CategoryID = id
		} else {
			errs["category_id"] = "Pick a category."
		}
		e.Payee = form["payee"]
		e.PersonID = 0
	} else {
		var problem string
		if choice, problem = a.readPersonChoice(r, "person_id"); problem != "" {
			errs["person_id"] = problem
		}
		if choice.Empty() {
			e.PersonID = 0
		}
	}
	e.AnimalID = 0
	if id := atoi64(form["animal_id"]); id > 0 {
		if _, err := a.store.AnimalByID(ctx, id); err != nil {
			errs["animal_id"] = "That animal no longer exists."
		}
		e.AnimalID = id
	}
	e.Reference, e.Note = form["reference"], r.PostFormValue("note")
	for k, max := range map[string]int{"payee": 120, "reference": 60, "in_kind": 1000, "note": 2000} {
		if len([]rune(form[k])) > max {
			errs[k] = fmt.Sprintf("Keep this under %d characters.", max)
		}
	}
	return e, choice, form, errs
}

func (a *App) moneyNewForm(w http.ResponseWriter, r *http.Request) {
	org, err := a.store.Org(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	kind := r.URL.Query().Get("kind")
	if ledgerKindLabels[kind] == "" {
		kind = "donation"
	}
	e := store.LedgerEntry{Kind: kind, AnimalID: atoi64(r.URL.Query().Get("animal"))}
	form := map[string]string{"kind": kind, "date": todayIn(a.now(), org), "method": "cash"}
	if e.AnimalID != 0 {
		form["animal_id"] = strconv.FormatInt(e.AnimalID, 10)
	}
	if id := atoi64(r.URL.Query().Get("person")); id > 0 {
		e.PersonID = id
	}
	a.moneyFormPage(w, r, http.StatusOK, moneyFormData{IsNew: true, Entry: e}, form, nil)
}

// saveLedger writes a new or edited entry, creating or tagging the person.
func (a *App) saveLedger(r *http.Request, e store.LedgerEntry, choice personChoice, isNew bool, today string) (int64, error) {
	ctx := r.Context()
	u, now := currentUser(r), a.now()
	org, err := a.store.Org(ctx)
	if err != nil {
		return 0, err
	}
	id := e.ID
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if e.Kind != "expense" && !choice.Empty() {
			pid, err := a.resolvePerson(r, tx, choice, ledgerTag[e.Kind], today, u.ID)
			if err != nil {
				return err
			}
			e.PersonID = pid
			if e.PersonName, err = a.store.PersonName(ctx, tx, pid); err != nil {
				return err
			}
		}
		action := store.ActionUpdate
		if isNew {
			action = store.ActionCreate
			if id, err = a.store.CreateLedger(ctx, tx, e, u.ID, now); err != nil {
				return err
			}
		} else if err := a.store.UpdateLedger(ctx, tx, e, now); err != nil {
			return err
		}
		summary := fmt.Sprintf("%s %s on %s", ledgerKindLabels[e.Kind], units.FormatMoney(e.AmountCents, org.Currency), e.Date)
		if who := e.Who(); who != "" {
			summary += " · " + who
		}
		return a.store.Audit(ctx, tx, now, u.ID, action, "money", id, summary)
	})
	return id, err
}

func (a *App) moneyNewSubmit(w http.ResponseWriter, r *http.Request) {
	org, err := a.store.Org(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	today := todayIn(a.now(), org)
	e, choice, form, errs := a.parseMoneyForm(r, store.LedgerEntry{}, today)
	if len(errs) > 0 {
		a.moneyFormPage(w, r, http.StatusUnprocessableEntity, moneyFormData{IsNew: true, Entry: e}, form, errs)
		return
	}
	id, err := a.saveLedger(r, e, choice, true, today)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	msg := ledgerKindLabels[e.Kind] + " recorded."
	if e.Kind == "donation" && e.AmountCents >= LetterThresholdCents {
		msg += " Gifts this size need a thank-you letter; print it from here."
	}
	a.flash(w, r, msg)
	http.Redirect(w, r, moneyURL(id), http.StatusSeeOther)
}

func (a *App) loadLedger(w http.ResponseWriter, r *http.Request) (store.LedgerEntry, bool) {
	id, ok := pathID(r)
	if !ok {
		a.notFound(w, r)
		return store.LedgerEntry{}, false
	}
	e, err := a.store.LedgerByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return e, false
	}
	if err != nil {
		a.serverError(w, r, err)
		return e, false
	}
	return e, true
}

func (a *App) moneyEditForm(w http.ResponseWriter, r *http.Request) {
	e, ok := a.loadLedger(w, r)
	if !ok {
		return
	}
	a.moneyFormPage(w, r, http.StatusOK, moneyFormData{Entry: e}, ledgerToForm(e), nil)
}

func (a *App) moneyEditSubmit(w http.ResponseWriter, r *http.Request) {
	old, ok := a.loadLedger(w, r)
	if !ok {
		return
	}
	org, err := a.store.Org(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	today := todayIn(a.now(), org)
	e, choice, form, errs := a.parseMoneyForm(r, old, today)
	if len(errs) > 0 {
		a.moneyFormPage(w, r, http.StatusUnprocessableEntity, moneyFormData{Entry: e}, form, errs)
		return
	}
	if _, err := a.saveLedger(r, e, choice, false, today); err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Saved.")
	http.Redirect(w, r, moneyURL(e.ID), http.StatusSeeOther)
}

func (a *App) moneyDelete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	e, ok := a.loadLedger(w, r)
	if !ok {
		return
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	u, now := currentUser(r), a.now()
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.DeleteLedger(ctx, tx, e.ID); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionDelete, "money", e.ID, fmt.Sprintf("Deleted %s %s on %s",
			strings.ToLower(ledgerKindLabels[e.Kind]), units.FormatMoney(e.AmountCents, org.Currency), e.Date))
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, ledgerKindLabels[e.Kind]+" deleted.")
	http.Redirect(w, r, "/money?month="+e.Date, http.StatusSeeOther)
}

// --- entry page and thank-you letter ---

type moneyEntryData struct {
	Entry      store.LedgerEntry
	NeedLetter bool
	CanLetter  bool
}

func (a *App) moneyEntryPage(w http.ResponseWriter, r *http.Request) {
	e, ok := a.loadLedger(w, r)
	if !ok {
		return
	}
	d := moneyEntryData{Entry: e, CanLetter: e.Kind == "donation"}
	d.NeedLetter = d.CanLetter && e.AmountCents >= LetterThresholdCents && e.AcknowledgedAt == ""
	a.render(w, r, http.StatusOK, "money_entry", Page{Title: ledgerKindLabels[e.Kind], Active: "money", Data: d})
}

type letterData struct {
	Entry      store.LedgerEntry
	Today      string
	Donor      store.Person
	Anonymous  bool
	Paragraphs []string
	OrgAddress []string
	DonorLines []string
	Problems   []string
}

// fillLetter replaces the {tokens} in the letter template.
func fillLetter(tmpl string, vals map[string]string) string {
	pairs := make([]string, 0, len(vals)*2)
	for k, v := range vals {
		pairs = append(pairs, "{"+k+"}", v)
	}
	return strings.NewReplacer(pairs...).Replace(tmpl)
}

// giftText describes a gift for a letter: an amount for money, a description
// for items (the donor, not the rescue, values in-kind gifts).
func giftText(e store.LedgerEntry, currency string) string {
	if e.Method == "in_kind" {
		return "the following items: " + strings.TrimSpace(e.InKind)
	}
	return units.FormatMoney(e.AmountCents, currency)
}

func splitLines(s string) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func (a *App) moneyLetter(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	e, ok := a.loadLedger(w, r)
	if !ok {
		return
	}
	if e.Kind != "donation" {
		a.notFound(w, r)
		return
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	d := letterData{Entry: e, Today: a.now().In(orgLocation(org)).Format("January 2, 2006"), OrgAddress: splitLines(org.Address)}
	donor := "Friend"
	if e.PersonID != 0 {
		if d.Donor, err = a.store.PersonByID(ctx, e.PersonID); err != nil {
			a.serverError(w, r, err)
			return
		}
		donor = strings.TrimSpace(d.Donor.FirstName + " " + d.Donor.LastName)
		if donor == "" {
			donor = d.Donor.Name()
		}
		d.DonorLines = append(d.DonorLines, d.Donor.Name())
		d.DonorLines = append(d.DonorLines, splitLines(d.Donor.Address)...)
		city := strings.TrimSpace(d.Donor.City)
		if region := strings.TrimSpace(d.Donor.Region); region != "" {
			if city != "" {
				city += ", "
			}
			city += region
		}
		if city = strings.TrimSpace(city + " " + strings.TrimSpace(d.Donor.PostalCode)); city != "" {
			d.DonorLines = append(d.DonorLines, city)
		}
		if d.Donor.Address == "" {
			d.Problems = append(d.Problems, fmt.Sprintf("No mailing address for %s. Add it on their page if you're posting the letter.", d.Donor.Name()))
		}
		if org.Address == "" {
			d.Problems = append(d.Problems, "Your rescue's mailing address is empty. Add it under Settings → Paperwork.")
		}
	} else {
		d.Anonymous = true
		d.Problems = append(d.Problems, "This gift has no donor recorded, so the letter is addressed to \"Friend\".")
	}
	if strings.Contains(org.LetterTemplate, "{tax_id}") && org.TaxID == "" {
		d.Problems = append(d.Problems, "Your tax ID is empty. Add it under Settings → Money.")
	}
	if strings.Contains(org.LetterTemplate, "{signer}") && org.LetterSigner == "" {
		d.Problems = append(d.Problems, "No one is set to sign letters. Add a name under Settings → Money.")
	}
	gd, _ := time.Parse("2006-01-02", e.Date)
	text := fillLetter(org.LetterTemplate, map[string]string{"donor": donor, "gift": giftText(e, org.Currency),
		"date": gd.Format("January 2, 2006"), "rescue": org.Name, "tax_id": org.TaxID, "signer": org.LetterSigner})
	for _, p := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n") {
		if p = strings.TrimSpace(p); p != "" {
			d.Paragraphs = append(d.Paragraphs, p)
		}
	}
	a.render(w, r, http.StatusOK, "money_letter", Page{Title: "Thank-you letter", Active: "money", Org: org, Data: d})
}

func (a *App) moneyAcknowledge(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	e, ok := a.loadLedger(w, r)
	if !ok {
		return
	}
	u, now := currentUser(r), a.now()
	var at *time.Time
	summary := "Thank-you letter not sent yet"
	if r.PostFormValue("sent") == "1" {
		at, summary = &now, "Thank-you letter sent"
	}
	err := a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.SetAcknowledged(ctx, tx, e.ID, at); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "money", e.ID, summary+" · "+e.Who())
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, summary+".")
	http.Redirect(w, r, moneyURL(e.ID), http.StatusSeeOther)
}

// --- settings: categories and letter ---

type moneySettingsData struct {
	Categories      []store.Category
	DefaultTemplate string
}

func (a *App) moneySettings(w http.ResponseWriter, r *http.Request) {
	a.moneySettingsPage(w, r, http.StatusOK, nil, nil)
}

func (a *App) moneySettingsPage(w http.ResponseWriter, r *http.Request, status int, form, errs map[string]string) {
	ctx := r.Context()
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	cats, err := a.store.Categories(ctx, true)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	if form == nil {
		form = map[string]string{"tax_id": org.TaxID, "letter_signer": org.LetterSigner, "letter_template": org.LetterTemplate}
	}
	a.render(w, r, status, "money_settings", Page{Title: "Settings", Active: "settings", Sub: "money", Org: org,
		Form: form, Errors: errs, Data: moneySettingsData{Categories: cats, DefaultTemplate: store.DefaultLetterTemplate}})
}

func (a *App) moneySettingsSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	form := map[string]string{}
	for _, k := range []string{"tax_id", "letter_signer", "letter_template"} {
		form[k] = strings.TrimSpace(r.PostFormValue(k))
	}
	if r.PostFormValue("reset") == "1" {
		form["letter_template"] = store.DefaultLetterTemplate
	}
	errs := map[string]string{}
	for k, max := range map[string]int{"tax_id": 40, "letter_signer": 200, "letter_template": 6000} {
		if len([]rune(form[k])) > max {
			errs[k] = fmt.Sprintf("Keep this under %d characters.", max)
		}
	}
	if form["letter_template"] == "" {
		errs["letter_template"] = "The letter can't be empty. Use \"Put back the original\" to start over."
	}
	if len(errs) > 0 {
		a.moneySettingsPage(w, r, http.StatusUnprocessableEntity, form, errs)
		return
	}
	u, now := currentUser(r), a.now()
	err := a.store.InTx(ctx, func(tx *sql.Tx) error {
		for key, field := range map[string]string{store.KeyTaxID: "tax_id",
			store.KeyLetterSigner: "letter_signer", store.KeyLetterTemplate: "letter_template"} {
			if err := a.store.SetSetting(ctx, tx, key, form[field]); err != nil {
				return err
			}
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "settings", 0, "Thank-you letter settings")
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Letter settings saved.")
	http.Redirect(w, r, "/settings/money", http.StatusSeeOther)
}

func (a *App) categoryCreate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := strings.TrimSpace(r.PostFormValue("name"))
	back := "/settings/money#categories"
	if name == "" || len([]rune(name)) > 60 {
		a.flash(w, r, "Enter a category name (up to 60 characters).")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	if taken, err := a.store.CategoryNameTaken(ctx, name, 0); err != nil {
		a.serverError(w, r, err)
		return
	} else if taken {
		a.flash(w, r, "There's already a category called "+name+".")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	u, now := currentUser(r), a.now()
	err := a.store.InTx(ctx, func(tx *sql.Tx) error {
		id, err := a.store.CreateCategory(ctx, tx, name)
		if err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionCreate, "category", id, "Added category "+name)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, name+" added.")
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (a *App) categoryUpdate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := pathID(r)
	if !ok {
		a.notFound(w, r)
		return
	}
	c, err := a.store.CategoryByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	back := "/settings/money#categories"
	c.Name = strings.TrimSpace(r.PostFormValue("name"))
	c.Active = r.PostFormValue("active") == "1"
	if c.Name == "" || len([]rune(c.Name)) > 60 {
		a.flash(w, r, "Enter a category name (up to 60 characters).")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	if taken, err := a.store.CategoryNameTaken(ctx, c.Name, c.ID); err != nil {
		a.serverError(w, r, err)
		return
	} else if taken {
		a.flash(w, r, "There's already a category called "+c.Name+".")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	u, now := currentUser(r), a.now()
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.UpdateCategory(ctx, tx, c); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "category", c.ID, "Category "+c.Name)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, c.Name+" saved.")
	http.Redirect(w, r, back, http.StatusSeeOther)
}
