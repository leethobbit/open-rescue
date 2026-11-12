package app

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/leethobbit/open-rescue/internal/care"
	"github.com/leethobbit/open-rescue/internal/store"
	"github.com/leethobbit/open-rescue/internal/units"
)

var (
	frequencyOptions = []Option{
		{"24", "Once a day"}, {"12", "Twice a day (every 12 hours)"}, {"8", "Three times a day (every 8 hours)"},
		{"6", "Four times a day (every 6 hours)"}, {"48", "Every other day"}, {"72", "Every 3 days"},
		{"168", "Once a week"}, {"once", "One dose only"},
	}
	routeOptions = []Option{
		{"oral", "By mouth"}, {"injection", "Injection"}, {"topical", "On the skin"}, {"eye", "Eye drops"},
		{"ear", "Ear drops"}, {"soak", "Soak or bath"}, {"nebulized", "Nebulized"}, {"other", "Other"},
	}
)

func frequencyLabel(everyHours int, total int) string {
	if total == 1 {
		return "one dose"
	}
	for _, o := range frequencyOptions {
		if o.Value == strconv.Itoa(everyHours) {
			return strings.ToLower(strings.SplitN(o.Label, " (", 2)[0])
		}
	}
	return fmt.Sprintf("every %d hours", everyHours)
}

// returnTo maps a form's "return" field to a safe local URL.
func returnTo(r *http.Request, fallback string) string {
	switch r.PostFormValue("return") {
	case "today":
		return "/#meds"
	case "medical":
		return "/medical"
	}
	return fallback
}

func animalMedicalURL(id int64) string { return fmt.Sprintf("/animals/%d#medical", id) }

// --- exams ---

func (a *App) examCreate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	an, ok := a.loadAnimal(w, r)
	if !ok {
		return
	}
	back := animalMedicalURL(an.ID)
	fail := func(msg string) {
		a.flash(w, r, msg)
		http.Redirect(w, r, back, http.StatusSeeOther)
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	now := a.now()
	today := todayIn(now, org)
	e := store.Exam{AnimalID: an.ID, Examiner: r.PostFormValue("examiner"), Findings: r.PostFormValue("findings"),
		Assessment: r.PostFormValue("assessment"), Plan: r.PostFormValue("plan"), VetCleared: r.PostFormValue("vet_cleared") == "1"}
	date, ok := parseDate(r.PostFormValue("exam_date"))
	switch {
	case !ok || date > today:
		fail("The exam date needs to be a real date, not in the future.")
		return
	case date == "":
		date = today
	}
	e.ExamDate = date
	next, ok := parseDate(r.PostFormValue("next_check_date"))
	if !ok {
		fail("The next check date didn't look right.")
		return
	}
	e.NextCheckDate = next
	if v := strings.TrimSpace(r.PostFormValue("weight")); v != "" {
		if e.WeightG, err = units.ParseWeight(v, r.PostFormValue("weight_unit")); err != nil {
			fail("Weight: " + err.Error() + ".")
			return
		}
	}
	for _, s := range []string{e.Examiner, e.Findings, e.Assessment, e.Plan} {
		if len([]rune(s)) > 4000 {
			fail("That exam note is too long.")
			return
		}
	}
	if strings.TrimSpace(e.Findings+e.Assessment+e.Plan) == "" && e.WeightG == 0 && !e.VetCleared {
		fail("Write at least a finding, an assessment, a plan or a weight.")
		return
	}
	setAvailable := r.PostFormValue("set_available") == "1" && (an.Status == "quarantine" || an.Status == "medical_hold")

	u := currentUser(r)
	summary := "Exam"
	if e.VetCleared {
		summary += ": vet cleared"
	} else if line := strings.TrimSpace(strings.SplitN(e.Assessment, "\n", 2)[0]); line != "" {
		summary += ": " + line
	}
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		id, err := a.store.CreateExam(ctx, tx, e, u.ID, now)
		if err != nil {
			return err
		}
		if e.WeightG > 0 { // exam weights count toward weight trends and alerts
			at, _ := time.ParseInLocation("2006-01-02", e.ExamDate, orgLocation(org))
			if e.ExamDate == today {
				at = now
			} else {
				at = at.Add(12 * time.Hour)
			}
			if _, err := a.store.AddCareLog(ctx, tx, store.CareLog{AnimalID: an.ID, Kind: "weight", OccurredAt: at,
				UserID: u.ID, WeightG: e.WeightG, Note: "Vet exam"}, now); err != nil {
				return err
			}
		}
		if err := a.store.AddAnimalEvent(ctx, tx, an.ID, "medical", summary, u.ID, now); err != nil {
			return err
		}
		if setAvailable {
			if err := a.store.SetAnimalOutcome(ctx, tx, an.ID, "available", "", "", now); err != nil {
				return err
			}
			if err := a.store.AddAnimalEvent(ctx, tx, an.ID, "status", "Status: Available (vet cleared)", u.ID, now); err != nil {
				return err
			}
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionCreate, "exam", id, an.DisplayName()+": "+summary)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	msg := "Exam saved."
	if setAvailable {
		msg = "Exam saved. " + an.DisplayName() + " is now available."
	}
	a.flash(w, r, msg)
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// --- treatments ---

func (a *App) treatmentCreate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	an, ok := a.loadAnimal(w, r)
	if !ok {
		return
	}
	back := animalMedicalURL(an.ID)
	fail := func(msg string) {
		a.flash(w, r, msg)
		http.Redirect(w, r, back, http.StatusSeeOther)
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	now := a.now()
	t := store.Treatment{AnimalID: an.ID, Drug: strings.TrimSpace(r.PostFormValue("drug")),
		Dose: strings.TrimSpace(r.PostFormValue("dose")), Route: r.PostFormValue("route"),
		PrescribedBy: r.PostFormValue("prescribed_by"), Notes: r.PostFormValue("notes")}
	if t.Drug == "" {
		fail("Enter the medication name.")
		return
	}
	if len([]rune(t.Drug)) > 120 || len([]rune(t.Dose)) > 120 || len([]rune(t.Notes)) > 2000 || len([]rune(t.PrescribedBy)) > 120 {
		fail("Part of that treatment is too long.")
		return
	}
	if !validOption(routeOptions, t.Route) {
		t.Route = "other"
	}
	total := 1
	t.EveryHours = 24
	if f := r.PostFormValue("frequency"); f != "once" {
		hours, err := strconv.Atoi(f)
		if err != nil || !validOption(frequencyOptions, f) {
			fail("Pick how often to give it.")
			return
		}
		days, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("days")))
		if err != nil || days < 1 || days > 365 {
			fail("Enter how many days the course lasts (1 to 365).")
			return
		}
		t.EveryHours, total = hours, care.DoseCount(hours, days)
	}
	t.StartAt = now
	if v := strings.TrimSpace(r.PostFormValue("start")); v != "" {
		st, err := time.ParseInLocation("2006-01-02T15:04", v, orgLocation(org))
		if err != nil {
			fail("The start time didn't look right.")
			return
		}
		if st.Before(now.AddDate(0, 0, -30)) || st.After(now.AddDate(0, 1, 0)) {
			fail("The first dose should be within a month of today.")
			return
		}
		t.StartAt = st
	}
	times := care.DoseTimes(t.StartAt, t.EveryHours, total)
	u := currentUser(r)
	summary := fmt.Sprintf("Started %s %s, %s", t.Drug, t.Dose, frequencyLabel(t.EveryHours, total))
	if total > 1 {
		summary += fmt.Sprintf(" (%d doses)", total)
	}
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		id, err := a.store.CreateTreatment(ctx, tx, t, times, u.ID, now)
		if err != nil {
			return err
		}
		if err := a.store.AddAnimalEvent(ctx, tx, an.ID, "medical", summary, u.ID, now); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionCreate, "treatment", id, an.DisplayName()+": "+summary)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, fmt.Sprintf("%s scheduled: %d dose%s.", t.Drug, total, plural(total)))
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (a *App) treatmentStop(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := pathID(r)
	if !ok {
		a.notFound(w, r)
		return
	}
	t, err := a.store.TreatmentByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	u := currentUser(r)
	now := a.now()
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.StopTreatment(ctx, tx, t.ID, now); err != nil {
			return err
		}
		if err := a.store.AddAnimalEvent(ctx, tx, t.AnimalID, "medical", "Stopped "+t.Drug, u.ID, now); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "treatment", t.ID, "Stopped "+t.Drug)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, t.Drug+" stopped. Remaining doses were removed.")
	http.Redirect(w, r, animalMedicalURL(t.AnimalID), http.StatusSeeOther)
}

// --- doses ---

func (a *App) doseRecord(skipped bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id, ok := pathID(r)
		if !ok {
			a.notFound(w, r)
			return
		}
		d, t, err := a.store.DoseByID(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			a.notFound(w, r)
			return
		}
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		back := returnTo(r, animalMedicalURL(t.AnimalID))
		note := strings.TrimSpace(r.PostFormValue("note"))
		if len([]rune(note)) > 500 {
			note = string([]rune(note)[:500])
		}
		if skipped && note == "" {
			note = "Skipped"
		}
		u := currentUser(r)
		now := a.now()
		verb := "Gave"
		if skipped {
			verb = "Skipped"
		}
		err = a.store.InTx(ctx, func(tx *sql.Tx) error {
			if err := a.store.RecordDose(ctx, tx, d.ID, skipped, note, u.ID, now); err != nil {
				return err
			}
			return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "dose", d.ID,
				fmt.Sprintf("%s a dose of %s (animal A-%05d)", verb, t.Drug, t.AnimalID))
		})
		if errors.Is(err, store.ErrNotFound) {
			a.flash(w, r, "That dose was already recorded.")
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		a.flash(w, r, fmt.Sprintf("%s: %s %s.", verb, t.Drug, t.Dose))
		http.Redirect(w, r, back, http.StatusSeeOther)
	}
}

func (a *App) doseUndo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := pathID(r)
	if !ok {
		a.notFound(w, r)
		return
	}
	d, t, err := a.store.DoseByID(ctx, id)
	if err != nil {
		a.notFound(w, r)
		return
	}
	u := currentUser(r)
	now := a.now()
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.UndoDose(ctx, tx, d.ID); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "dose", d.ID, "Undid a recorded dose of "+t.Drug)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Dose set back to not given.")
	http.Redirect(w, r, animalMedicalURL(t.AnimalID), http.StatusSeeOther)
}

// --- recurring care ---

func (a *App) recurringCreate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	an, ok := a.loadAnimal(w, r)
	if !ok {
		return
	}
	back := animalMedicalURL(an.ID)
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	rc, problem := parseRecurring(r, store.Recurring{AnimalID: an.ID, Active: true}, todayIn(a.now(), org))
	if problem != "" {
		a.flash(w, r, problem)
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	u := currentUser(r)
	now := a.now()
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		id, err := a.store.CreateRecurring(ctx, tx, rc, now)
		if err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionCreate, "recurring_care", id,
			fmt.Sprintf("%s: added %s every %d days", an.DisplayName(), rc.Name, rc.IntervalDays))
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Added "+rc.Name+".")
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func parseRecurring(r *http.Request, rc store.Recurring, today string) (store.Recurring, string) {
	rc.Name = strings.TrimSpace(r.PostFormValue("name"))
	if rc.Name == "" || len([]rune(rc.Name)) > 120 {
		return rc, "Enter a name, like Rabies vaccine or Fecal test."
	}
	days, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("interval_days")))
	if err != nil || days < 1 || days > 3650 {
		return rc, "Enter how often, in days (365 for yearly)."
	}
	rc.IntervalDays = days
	next, ok := parseDate(r.PostFormValue("next_due"))
	if !ok {
		return rc, "The due date didn't look right."
	}
	if next == "" {
		next = today
	}
	rc.NextDue = next
	return rc, ""
}

func (a *App) loadRecurring(w http.ResponseWriter, r *http.Request) (store.Recurring, bool) {
	id, ok := pathID(r)
	if !ok {
		a.notFound(w, r)
		return store.Recurring{}, false
	}
	rc, err := a.store.RecurringByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return rc, false
	}
	if err != nil {
		a.serverError(w, r, err)
		return rc, false
	}
	return rc, true
}

func (a *App) recurringDone(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rc, ok := a.loadRecurring(w, r)
	if !ok {
		return
	}
	back := returnTo(r, animalMedicalURL(rc.AnimalID))
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	now := a.now()
	today := todayIn(now, org)
	done, ok := parseDate(r.PostFormValue("done_on"))
	if !ok || done > today {
		a.flash(w, r, "The date it was done can't be in the future.")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	if done == "" {
		done = today
	}
	d, _ := time.Parse("2006-01-02", done)
	next := d.AddDate(0, 0, rc.IntervalDays).Format("2006-01-02")
	u := currentUser(r)
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.MarkRecurringDone(ctx, tx, rc, done, next, r.PostFormValue("note"), u.ID, now); err != nil {
			return err
		}
		if err := a.store.AddAnimalEvent(ctx, tx, rc.AnimalID, "medical", rc.Name+" done", u.ID, now); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "recurring_care", rc.ID, rc.Name+" done on "+done)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, fmt.Sprintf("%s recorded. Next due %s.", rc.Name, d.AddDate(0, 0, rc.IntervalDays).Format("Jan 2, 2006")))
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (a *App) recurringUpdate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rc, ok := a.loadRecurring(w, r)
	if !ok {
		return
	}
	back := animalMedicalURL(rc.AnimalID)
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	upd, problem := parseRecurring(r, rc, todayIn(a.now(), org))
	upd.Active = r.PostFormValue("active") == "1"
	if problem != "" {
		a.flash(w, r, problem)
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	u := currentUser(r)
	now := a.now()
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.UpdateRecurring(ctx, tx, upd); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "recurring_care", rc.ID, "Edited "+upd.Name)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Saved "+upd.Name+".")
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// --- medical overview page ---

type doseView struct {
	store.DueDose
	When string
	Late bool
}

func (a *App) doseViews(doses []store.DueDose, now time.Time, org store.Org) []doseView {
	out := make([]doseView, 0, len(doses))
	loc := orgLocation(org)
	for _, d := range doses {
		due, _ := store.ParseTime(d.DueAt)
		v := doseView{DueDose: d, Late: now.Sub(due) > time.Hour}
		if midnightIn(due, loc).Equal(midnightIn(now, loc)) {
			v.When = due.In(loc).Format("3:04 PM")
		} else {
			v.When = due.In(loc).Format("Mon Jan 2, 3:04 PM")
		}
		out = append(out, v)
	}
	return out
}

type medicalData struct {
	Doses     []doseView
	Recurring []store.DueRecurring
	Checks    []store.CheckDue
	Holds     []store.AnimalRef
	Today     string
}

func (a *App) medicalPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	now := a.now()
	loc := orgLocation(org)
	endOfToday := midnightIn(now, loc).AddDate(0, 0, 1)
	weekOut := now.In(loc).AddDate(0, 0, 7).Format("2006-01-02")
	d := medicalData{Today: todayIn(now, org)}
	doses, err := a.store.DosesDue(ctx, endOfToday)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	d.Doses = a.doseViews(doses, now, org)
	if d.Recurring, err = a.store.RecurringDue(ctx, weekOut); err != nil {
		a.serverError(w, r, err)
		return
	}
	if d.Checks, err = a.store.ChecksDue(ctx, weekOut); err != nil {
		a.serverError(w, r, err)
		return
	}
	if d.Holds, err = a.store.HoldAnimals(ctx); err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "medical", Page{Title: "Medical", Active: "medical", Org: org, Data: d})
}

// --- the medical card on the animal page ---

type doseLine struct {
	ID      int64
	When    string
	Late    bool
	CanGive bool // due by the end of today; later doses are shown but not tappable
}

type treatmentView struct {
	store.Treatment
	Next      []doseLine // the next few pending doses
	MoreLater int
	Frequency string
	RouteText string
	LastGiven string // "Mon Nov 10, 8:02 AM by Dana"
}

type animalMedical struct {
	Exams      []store.Exam
	Treatments []treatmentView
	Recurring  []store.Recurring
	Routes     []Option
	Freqs      []Option
	CanStaff   bool
	NowLocal   string
	Upcoming   []itemView // calendar items for this animal (vet appointments)
	BookURL    string
}

func (a *App) loadAnimalMedical(r *http.Request, animalID int64, canStaff bool, now time.Time, org store.Org) (animalMedical, error) {
	ctx := r.Context()
	m := animalMedical{Routes: routeOptions, Freqs: frequencyOptions, CanStaff: canStaff,
		NowLocal: now.In(orgLocation(org)).Format("2006-01-02T15:04"), BookURL: newItemURL("vet", "", animalID)}
	upcoming, err := a.store.AnimalCalendar(ctx, animalID, midnightIn(now, orgLocation(org)))
	if err != nil {
		return m, err
	}
	for _, it := range upcoming {
		m.Upcoming = append(m.Upcoming, viewItem(it, orgLocation(org), now))
	}
	if m.Exams, err = a.store.ExamsFor(ctx, animalID, 10); err != nil {
		return m, err
	}
	ts, err := a.store.TreatmentsFor(ctx, animalID)
	if err != nil {
		return m, err
	}
	for _, t := range ts {
		v := treatmentView{Treatment: t, Frequency: frequencyLabel(t.EveryHours, t.DosesTotal),
			RouteText: labelOr(optionLabels(routeOptions), t.Route)}
		if t.Active() {
			doses, err := a.store.DosesFor(ctx, t.ID)
			if err != nil {
				return m, err
			}
			loc := orgLocation(org)
			for _, d := range doses {
				if d.GivenAt != "" {
					g, _ := store.ParseTime(d.GivenAt)
					v.LastGiven = g.In(loc).Format("Mon Jan 2, 3:04 PM")
					if d.GivenBy != "" {
						v.LastGiven += " by " + d.GivenBy
					}
				}
				if !d.Pending() {
					continue
				}
				if len(v.Next) == 3 {
					v.MoreLater++
					continue
				}
				due, _ := store.ParseTime(d.DueAt)
				v.Next = append(v.Next, doseLine{ID: d.ID, When: due.In(loc).Format("Mon Jan 2, 3:04 PM"),
					Late: now.Sub(due) > time.Hour, CanGive: due.Before(midnightIn(now, loc).AddDate(0, 0, 1))})
			}
		}
		m.Treatments = append(m.Treatments, v)
	}
	m.Recurring, err = a.store.RecurringFor(ctx, animalID)
	return m, err
}
