package app

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/leethobbit/open-rescue/internal/auth"
	"github.com/leethobbit/open-rescue/internal/store"
)

var (
	tagLabels = map[string]string{
		"volunteer": "Volunteer", "foster": "Foster", "adopter": "Adopter", "donor": "Donor",
		"surrenderer": "Surrendered an animal", "vet": "Vet", "staff": "Staff", "board": "Board", "partner": "Partner organization",
	}
	tagStatusLabels = map[string]string{"applicant": "Applicant", "active": "Active", "inactive": "Inactive"}
	peopleTabs      = []Option{
		{"", "Everyone"}, {"volunteer", "Volunteers"}, {"foster", "Fosters"}, {"adopter", "Adopters"},
		{"donor", "Donors"}, {"surrenderer", "Surrendered"}, {"partner", "Partners"}, {"vet", "Vets"},
	}
)

// --- person picker (shared by intake, outcomes and fosters) ---

// personPickerData drives the "personpicker" partial.
type personPickerData struct {
	Field    string // form field holding the chosen person ID
	Label    string
	Hint     string
	Selected *store.Person
	AllowNew bool
	Results  []store.Person
	Query    string
}

func (a *App) personPick(w http.ResponseWriter, r *http.Request) {
	field := r.URL.Query().Get("field")
	if field == "" || len(field) > 40 || strings.ContainsAny(field, `"<> `) {
		field = "person_id"
	}
	q := strings.TrimSpace(r.URL.Query().Get(field + "_q"))
	d := personPickerData{Field: field, Query: q}
	if len([]rune(q)) >= 2 {
		var err error
		if d.Results, err = a.store.ListPeople(r.Context(), store.PersonFilter{Query: q, Limit: 8}); err != nil {
			a.serverError(w, r, err)
			return
		}
	}
	a.render(w, r, http.StatusOK, "people_pick", Page{Data: d})
}

// personChoice is what a picker submitted: an existing person, a new one, or none.
type personChoice struct {
	ID  int64
	New *store.Person
}

func (c personChoice) Empty() bool { return c.ID == 0 && c.New == nil }

// readPersonChoice reads a picker's fields without writing anything.
func (a *App) readPersonChoice(r *http.Request, field string) (personChoice, string) {
	if id := atoi64(r.PostFormValue(field)); id > 0 {
		if _, err := a.store.PersonByID(r.Context(), id); err != nil {
			return personChoice{}, "That person no longer exists."
		}
		return personChoice{ID: id}, ""
	}
	p := store.Person{FirstName: r.PostFormValue(field + "_new_first"), LastName: r.PostFormValue(field + "_new_last"),
		Organization: r.PostFormValue(field + "_new_org"), Phone: r.PostFormValue(field + "_new_phone"),
		Email: r.PostFormValue(field + "_new_email")}
	if strings.TrimSpace(p.FirstName+p.LastName+p.Organization) == "" {
		if strings.TrimSpace(p.Phone+p.Email) != "" {
			return personChoice{}, "Add a name for the new person."
		}
		return personChoice{}, ""
	}
	for _, v := range []string{p.FirstName, p.LastName, p.Organization, p.Phone, p.Email} {
		if len([]rune(v)) > 120 {
			return personChoice{}, "Part of the new person's details is too long."
		}
	}
	return personChoice{New: &p}, ""
}

// resolve creates the new person (with tag) inside tx when needed, and returns the ID.
func (a *App) resolvePerson(r *http.Request, tx *sql.Tx, c personChoice, tag, today string, userID int64) (int64, error) {
	ctx := r.Context()
	now := a.now()
	id := c.ID
	if c.New != nil {
		var err error
		if id, err = a.store.CreatePerson(ctx, tx, *c.New, now); err != nil {
			return 0, err
		}
		if err := a.store.Audit(ctx, tx, now, userID, store.ActionCreate, "person", id, "Added "+c.New.Name()); err != nil {
			return 0, err
		}
	}
	if id > 0 && tag != "" {
		if err := a.store.EnsureTag(ctx, tx, id, tag, today); err != nil {
			return 0, err
		}
	}
	return id, nil
}

// --- list ---

type peopleData struct {
	People []store.Person
	Tabs   []Option
	Tag    string
	Query  string
}

func (a *App) peopleList(w http.ResponseWriter, r *http.Request) {
	tag := r.URL.Query().Get("tag")
	if !validOption(peopleTabs, tag) {
		tag = ""
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	list, err := a.store.ListPeople(r.Context(), store.PersonFilter{Tag: tag, Query: q, IncludeInactive: true})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "people", Page{Title: "People", Active: "people",
		Data: peopleData{People: list, Tabs: peopleTabs, Tag: tag, Query: q}})
}

// --- create / edit ---

type personFormData struct {
	Person store.Person
	IsNew  bool
	Tags   []Option
}

func personToForm(p store.Person) map[string]string {
	f := map[string]string{"first_name": p.FirstName, "last_name": p.LastName, "organization": p.Organization,
		"email": p.Email, "phone": p.Phone, "address": p.Address, "city": p.City, "region": p.Region,
		"postal_code": p.PostalCode, "notes": p.Notes, "species_kept": p.SpeciesKept, "dna_reason": p.DNAReason}
	if p.Skill != nil {
		f["skill"] = strconv.Itoa(*p.Skill)
	}
	if p.DoNotAdopt {
		f["do_not_adopt"] = "1"
	}
	if p.Active || p.ID == 0 {
		f["active"] = "1"
	}
	return f
}

func parsePersonForm(r *http.Request, p store.Person) (store.Person, map[string]string, map[string]string) {
	_ = r.ParseForm()
	keys := []string{"first_name", "last_name", "organization", "email", "phone", "address", "city", "region",
		"postal_code", "notes", "skill", "species_kept", "do_not_adopt", "dna_reason", "active"}
	form := map[string]string{}
	for _, k := range keys {
		form[k] = strings.TrimSpace(r.PostFormValue(k))
	}
	errs := map[string]string{}
	limit := func(k string, max int) string {
		if len([]rune(form[k])) > max {
			errs[k] = fmt.Sprintf("Keep this under %d characters.", max)
		}
		return form[k]
	}
	p.FirstName, p.LastName, p.Organization = limit("first_name", 80), limit("last_name", 80), limit("organization", 120)
	if p.FirstName == "" && p.LastName == "" && p.Organization == "" {
		errs["first_name"] = "Enter a name, or an organization."
	}
	p.Email = limit("email", 200)
	if p.Email != "" && !strings.Contains(p.Email, "@") {
		errs["email"] = "That email address doesn't look right."
	}
	p.Phone, p.Address, p.City = limit("phone", 40), limit("address", 200), limit("city", 80)
	p.Region, p.PostalCode = limit("region", 80), limit("postal_code", 20)
	p.Notes, p.SpeciesKept = limit("notes", 4000), limit("species_kept", 500)
	p.Skill = nil
	if v, err := strconv.Atoi(form["skill"]); err == nil && v >= 1 && v <= 3 {
		p.Skill = &v
	}
	p.DoNotAdopt = form["do_not_adopt"] == "1"
	p.DNAReason = limit("dna_reason", 1000)
	if p.DoNotAdopt && p.DNAReason == "" {
		errs["dna_reason"] = "Write down why, so others understand later."
	}
	p.Active = form["active"] == "1"
	return p, form, errs
}

func tagOptions() []Option {
	out := make([]Option, 0, len(store.PersonTags))
	for _, t := range store.PersonTags {
		out = append(out, Option{t, tagLabels[t]})
	}
	return out
}

func (a *App) personNewForm(w http.ResponseWriter, r *http.Request) {
	form := personToForm(store.Person{})
	if t := r.URL.Query().Get("tag"); tagLabels[t] != "" {
		form["tag_"+t] = "1"
	}
	a.render(w, r, http.StatusOK, "person_form", Page{Title: "Add a person", Active: "people", Form: form,
		Data: personFormData{IsNew: true, Tags: tagOptions()}})
}

func (a *App) personNewSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, form, errs := parsePersonForm(r, store.Person{})
	var tags []string
	for _, t := range store.PersonTags {
		if r.PostFormValue("tag_"+t) == "1" {
			tags = append(tags, t)
			form["tag_"+t] = "1"
		}
	}
	if len(errs) > 0 {
		a.render(w, r, http.StatusUnprocessableEntity, "person_form", Page{Title: "Add a person", Active: "people",
			Form: form, Errors: errs, Data: personFormData{IsNew: true, Tags: tagOptions()}})
		return
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	u := currentUser(r)
	now := a.now()
	var id int64
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		var err error
		if id, err = a.store.CreatePerson(ctx, tx, p, now); err != nil {
			return err
		}
		for _, t := range tags {
			status := "active"
			if store.ChecklistTag[t] && t != "adopter" {
				status = "applicant" // volunteers and fosters start as applicants until onboarding is done
			}
			if err := a.store.SetTag(ctx, tx, id, t, status, todayIn(now, org)); err != nil {
				return err
			}
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionCreate, "person", id, "Added "+p.Name())
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Added "+p.Name()+".")
	http.Redirect(w, r, fmt.Sprintf("/people/%d", id), http.StatusSeeOther)
}

func (a *App) loadPerson(w http.ResponseWriter, r *http.Request) (store.Person, bool) {
	id, ok := pathID(r)
	if !ok {
		a.notFound(w, r)
		return store.Person{}, false
	}
	p, err := a.store.PersonByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return p, false
	}
	if err != nil {
		a.serverError(w, r, err)
		return p, false
	}
	return p, true
}

func (a *App) personEditForm(w http.ResponseWriter, r *http.Request) {
	p, ok := a.loadPerson(w, r)
	if !ok {
		return
	}
	a.render(w, r, http.StatusOK, "person_form", Page{Title: "Edit " + p.Name(), Active: "people", Form: personToForm(p),
		Data: personFormData{Person: p}})
}

func (a *App) personEditSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	orig, ok := a.loadPerson(w, r)
	if !ok {
		return
	}
	p, form, errs := parsePersonForm(r, orig)
	if len(errs) > 0 {
		a.render(w, r, http.StatusUnprocessableEntity, "person_form", Page{Title: "Edit " + orig.Name(), Active: "people",
			Form: form, Errors: errs, Data: personFormData{Person: orig}})
		return
	}
	u := currentUser(r)
	now := a.now()
	err := a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.UpdatePerson(ctx, tx, p, now); err != nil {
			return err
		}
		summary := "Edited " + p.Name()
		if p.DoNotAdopt && !orig.DoNotAdopt {
			summary = "Marked " + p.Name() + " do-not-adopt"
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "person", p.ID, summary)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Saved "+p.Name()+".")
	http.Redirect(w, r, fmt.Sprintf("/people/%d", p.ID), http.StatusSeeOther)
}

// --- person page ---

type checklistBlock struct {
	Tag     string
	Label   string
	Status  string
	Entries []store.ChecklistEntry
	Done    int
}

type personPageData struct {
	Person     store.Person
	Checklists []checklistBlock
	Animals    []store.LinkedAnimal
	TagOptions []Option
	Statuses   []Option
	Missing    []Option // tags the person doesn't have yet
	Shifts     personShifts
	Giving     store.Giving
	GivingYear int
	Money      []store.LedgerEntry // recent entries with this person
}

// personShifts is the "Shifts and hours" card on a person's page.
type personShifts struct {
	Year      int
	YearHours string
	YearCount int
	AllHours  string
	AllCount  int
	Upcoming  []itemView
	Recent    []itemView
}

func (s personShifts) Any() bool { return s.AllCount > 0 || len(s.Upcoming) > 0 || len(s.Recent) > 0 }

func (a *App) personPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, ok := a.loadPerson(w, r)
	if !ok {
		return
	}
	d := personPageData{Person: p, TagOptions: tagOptions(), Statuses: optionsFrom(store.TagStatuses, tagStatusLabels)}
	for _, t := range p.Tags {
		if !store.ChecklistTag[t.Tag] {
			continue
		}
		entries, err := a.store.Checklist(ctx, p.ID, t.Tag)
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		b := checklistBlock{Tag: t.Tag, Label: tagLabels[t.Tag], Status: t.Status, Entries: entries}
		for _, e := range entries {
			if e.DoneAt != "" {
				b.Done++
			}
		}
		d.Checklists = append(d.Checklists, b)
	}
	for _, o := range d.TagOptions {
		if !p.HasTag(o.Value) {
			d.Missing = append(d.Missing, o)
		}
	}
	var err error
	if d.Animals, err = a.store.PersonAnimals(ctx, p.ID); err != nil {
		a.serverError(w, r, err)
		return
	}
	if d.Shifts, err = a.loadPersonShifts(r, p.ID); err != nil {
		a.serverError(w, r, err)
		return
	}
	d.GivingYear = d.Shifts.Year
	if d.Giving, err = a.store.PersonGiving(ctx, p.ID, fmt.Sprintf("%d-01-01", d.GivingYear)); err != nil {
		a.serverError(w, r, err)
		return
	}
	if d.Money, err = a.store.ListLedger(ctx, store.LedgerFilter{PersonID: p.ID, Limit: 8}); err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "person", Page{Title: p.Name(), Active: "people", Data: d})
}

func (a *App) personTag(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, ok := a.loadPerson(w, r)
	if !ok {
		return
	}
	tag, status := r.PostFormValue("tag"), r.PostFormValue("status")
	if tagLabels[tag] == "" || (status != "" && tagStatusLabels[status] == "") {
		a.flash(w, r, "Pick a role and a status.")
		http.Redirect(w, r, fmt.Sprintf("/people/%d", p.ID), http.StatusSeeOther)
		return
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	u := currentUser(r)
	now := a.now()
	summary := fmt.Sprintf("%s: %s %s", p.Name(), tagLabels[tag], strings.ToLower(tagStatusLabels[status]))
	if status == "" {
		summary = fmt.Sprintf("%s: removed %s", p.Name(), strings.ToLower(tagLabels[tag]))
	}
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.SetTag(ctx, tx, p.ID, tag, status, todayIn(now, org)); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "person", p.ID, summary)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Saved.")
	http.Redirect(w, r, fmt.Sprintf("/people/%d", p.ID), http.StatusSeeOther)
}

// personChecklist ticks or unticks an onboarding item, optionally with a file
// (a photo or PDF of the signed paper).
func (a *App) personChecklist(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, ok := a.loadPerson(w, r)
	if !ok {
		return
	}
	back := fmt.Sprintf("/people/%d#onboarding", p.ID)
	tpl, err := a.store.ChecklistTemplateByID(ctx, atoi64(r.PathValue("tid")))
	if err != nil {
		a.notFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 20<<20)
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			a.flash(w, r, "That file is too large (20 MB at most).")
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		defer r.MultipartForm.RemoveAll()
	}
	done := r.PostFormValue("done") == "1"
	u := currentUser(r)
	now := a.now()

	var fileRec *store.File
	if done && r.MultipartForm != nil && len(r.MultipartForm.File["file"]) > 0 {
		fh := r.MultipartForm.File["file"][0]
		rec, problem, err := a.saveDocument(fh, "people", p.ID, u.ID)
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		if problem != "" {
			a.flash(w, r, problem)
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		fileRec = &rec
	}
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		var fileID int64
		if fileRec != nil {
			var err error
			if fileID, err = a.store.CreateFile(ctx, tx, *fileRec, now); err != nil {
				return err
			}
		}
		if err := a.store.MarkChecklist(ctx, tx, p.ID, tpl.ID, done, fileID, u.ID, now); err != nil {
			return err
		}
		verb := "done"
		if !done {
			verb = "not done"
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "person", p.ID,
			fmt.Sprintf("%s: %q marked %s", p.Name(), tpl.Label, verb))
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// saveDocument stores an uploaded photo or PDF under files/<dir>/<id>/.
// It returns a user-facing problem for unsupported files.
func (a *App) saveDocument(fh *multipart.FileHeader, dir string, ownerID, userID int64) (store.File, string, error) {
	name := fh.Filename
	f, err := fh.Open()
	if err != nil {
		return store.File{}, "That file couldn't be read.", nil
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return store.File{}, "That file couldn't be read.", nil
	}
	mime := http.DetectContentType(data)
	ext := map[string]string{"application/pdf": ".pdf", "image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp"}[mime]
	if ext == "" {
		return store.File{}, "Upload a photo (JPEG or PNG) or a PDF.", nil
	}
	token, _, err := auth.NewToken()
	if err != nil {
		return store.File{}, "", err
	}
	rel := filepath.ToSlash(filepath.Join(dir, strconv.FormatInt(ownerID, 10), token[:20]+ext))
	abs := filepath.Join(a.cfg.DataDir, "files", filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o750); err != nil {
		return store.File{}, "", err
	}
	if err := os.WriteFile(abs, data, 0o640); err != nil {
		return store.File{}, "", err
	}
	return store.File{OwnerType: "person", OwnerID: ownerID, Kind: "document", Filename: filepath.Base(name), Mime: mime,
		Bytes: int64(len(data)), Path: rel, UploadedBy: userID}, "", nil
}

// --- checklist templates (Settings) ---

type checklistSettingsData struct {
	Groups []checklistSettingsGroup
	Tags   []Option
}

type checklistSettingsGroup struct {
	Tag   string
	Label string
	Items []store.ChecklistTemplate
}

func (a *App) checklistSettings(w http.ResponseWriter, r *http.Request) {
	all, err := a.store.ChecklistTemplates(r.Context(), true)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	d := checklistSettingsData{}
	for _, t := range []string{"volunteer", "foster", "adopter"} {
		g := checklistSettingsGroup{Tag: t, Label: tagLabels[t]}
		for _, it := range all {
			if it.Tag == t {
				g.Items = append(g.Items, it)
			}
		}
		d.Groups = append(d.Groups, g)
	}
	a.render(w, r, http.StatusOK, "checklists", Page{Title: "Onboarding", Active: "settings", Sub: "checklists", Data: d})
}

func (a *App) checklistTemplateCreate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t := store.ChecklistTemplate{Tag: r.PostFormValue("tag"), Label: strings.TrimSpace(r.PostFormValue("label")),
		NeedsFile: r.PostFormValue("needs_file") == "1"}
	if !store.ChecklistTag[t.Tag] || t.Label == "" || len([]rune(t.Label)) > 120 {
		a.flash(w, r, "Enter a step, like \"Signed waiver\".")
		http.Redirect(w, r, "/settings/checklists", http.StatusSeeOther)
		return
	}
	u := currentUser(r)
	now := a.now()
	err := a.store.InTx(ctx, func(tx *sql.Tx) error {
		id, err := a.store.CreateChecklistTemplate(ctx, tx, t)
		if err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionCreate, "checklist", id, "Added onboarding step: "+t.Label)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Added.")
	http.Redirect(w, r, "/settings/checklists", http.StatusSeeOther)
}

func (a *App) checklistTemplateUpdate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := a.store.ChecklistTemplateByID(ctx, atoi64(r.PathValue("id")))
	if err != nil {
		a.notFound(w, r)
		return
	}
	t.Label = strings.TrimSpace(r.PostFormValue("label"))
	t.NeedsFile, t.Active = r.PostFormValue("needs_file") == "1", r.PostFormValue("active") == "1"
	if t.Label == "" || len([]rune(t.Label)) > 120 {
		a.flash(w, r, "Each step needs a name.")
		http.Redirect(w, r, "/settings/checklists", http.StatusSeeOther)
		return
	}
	u := currentUser(r)
	now := a.now()
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.UpdateChecklistTemplate(ctx, tx, t); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "checklist", t.ID, "Edited onboarding step: "+t.Label)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Saved.")
	http.Redirect(w, r, "/settings/checklists", http.StatusSeeOther)
}

func (a *App) loadPersonShifts(r *http.Request, personID int64) (personShifts, error) {
	ctx := r.Context()
	org, err := a.store.Org(ctx)
	if err != nil {
		return personShifts{}, err
	}
	loc, now := orgLocation(org), a.now()
	s := personShifts{Year: now.In(loc).Year()}
	yearStart := time.Date(s.Year, 1, 1, 0, 0, 0, 0, loc)
	far := now.AddDate(100, 0, 0)
	year, err := a.store.PersonHours(ctx, personID, yearStart, far)
	if err != nil {
		return s, err
	}
	all, err := a.store.PersonHours(ctx, personID, time.Time{}, far)
	if err != nil {
		return s, err
	}
	s.YearHours, s.YearCount, s.AllHours, s.AllCount = hoursText(year.Minutes), year.Shifts, hoursText(all.Minutes), all.Shifts
	start := midnightIn(now, loc)
	up, err := a.store.PersonShifts(ctx, personID, start, start.AddDate(0, 2, 0), false, 8)
	if err != nil {
		return s, err
	}
	past, err := a.store.PersonShifts(ctx, personID, time.Time{}, start, true, 8)
	if err != nil {
		return s, err
	}
	for _, it := range up {
		s.Upcoming = append(s.Upcoming, viewItem(it, loc, now))
	}
	for _, it := range past {
		s.Recent = append(s.Recent, viewItem(it, loc, now))
	}
	return s, nil
}
