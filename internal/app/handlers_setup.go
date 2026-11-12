package app

import (
	"database/sql"
	"net/http"
	"strings"
	"time"

	"github.com/leethobbit/open-rescue/internal/auth"
	"github.com/leethobbit/open-rescue/internal/store"
)

// Setup wizard. Step 1 creates the first admin (guarded by the one-time setup
// code from the server log). Step 2 records the rescue's details. Later
// milestones add species, locations and team steps.

func (a *App) setupAdminForm(w http.ResponseWriter, r *http.Request) {
	if a.setupDone.Load() {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	n, err := a.store.CountUsers(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	if n > 0 { // admin exists; continue to step 2
		http.Redirect(w, r, "/setup/rescue", http.StatusSeeOther)
		return
	}
	a.render(w, r, http.StatusOK, "setup_admin", Page{Title: "Welcome to Open Rescue"})
}

func (a *App) setupAdminSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if a.setupDone.Load() {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	now := a.now()
	ip := a.clientIP(r)
	form := map[string]string{
		"display_name": strings.TrimSpace(r.PostFormValue("display_name")),
		"email":        strings.TrimSpace(r.PostFormValue("email")),
	}
	page := func(status int, errs map[string]string) {
		a.render(w, r, status, "setup_admin", Page{Title: "Welcome to Open Rescue", Form: form, Errors: errs})
	}

	if !a.limiter.Allowed(ip, now) {
		page(http.StatusTooManyRequests, map[string]string{"setup_code": "Too many attempts. Wait 15 minutes and try again."})
		return
	}
	errs := map[string]string{}
	if !auth.SetupCodeMatches(a.cfg.SetupCode, r.PostFormValue("setup_code")) {
		a.limiter.Fail(ip, now)
		errs["setup_code"] = "That code doesn't match. It's printed in the window or log where Open Rescue is running."
	}
	if form["display_name"] == "" {
		errs["display_name"] = "Please enter your name."
	}
	if !strings.Contains(form["email"], "@") {
		errs["email"] = "Please enter a valid email address. It's what you'll sign in with."
	}
	if msg := passwordProblem(r.PostFormValue("password"), r.PostFormValue("password_confirm")); msg != "" {
		errs["password"] = msg
	}
	if len(errs) > 0 {
		page(http.StatusUnprocessableEntity, errs)
		return
	}
	hash, err := a.hasher.Hash(r.PostFormValue("password"))
	if err != nil {
		a.serverError(w, r, err)
		return
	}

	var userID int64
	var alreadyDone bool
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			alreadyDone = true
			return nil
		}
		id, err := a.store.CreateUser(ctx, tx, store.User{
			Email: form["email"], DisplayName: form["display_name"], Role: store.RoleAdmin, PasswordHash: hash,
		}, now)
		if err != nil {
			return err
		}
		userID = id
		if err := a.store.SetSetting(ctx, tx, store.KeySetupStep, "rescue"); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, id, store.ActionCreate, "user", id, "First admin created during setup")
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	if alreadyDone {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	a.limiter.Reset(ip)
	if err := a.startSession(w, r, userID); err != nil {
		a.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, "/setup/rescue", http.StatusSeeOther)
}

func (a *App) setupRescueForm(w http.ResponseWriter, r *http.Request) {
	if a.setupDone.Load() {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	org, err := a.store.Org(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	form := orgToForm(org)
	if org.Name == "" {
		form["timezone"] = "America/New_York"
	}
	a.render(w, r, http.StatusOK, "setup_rescue", Page{Title: "About your rescue", Org: org, Form: form,
		Data: newOrgFormData(form["timezone"])})
}

func (a *App) setupRescueSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if a.setupDone.Load() {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	org, form, errs := parseOrgForm(r)
	if len(errs) > 0 {
		a.render(w, r, http.StatusUnprocessableEntity, "setup_rescue", Page{Title: "About your rescue",
			Form: form, Errors: errs, Data: newOrgFormData(form["timezone"])})
		return
	}
	u := currentUser(r)
	now := a.now()
	err := a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.SaveOrgDetails(ctx, tx, org); err != nil {
			return err
		}
		if err := a.store.SetSetting(ctx, tx, store.KeySetupStep, "done"); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "settings", 0, "Setup finished: "+org.Name)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.setupDone.Store(true) // from now on the setup code is never checked again
	http.Redirect(w, r, "/setup/species", http.StatusSeeOther)
}

// Steps 3 and 4 are optional: the app is fully usable after step 2, and the
// Today checklist links back here for anything skipped.

func (a *App) setupSpeciesForm(w http.ResponseWriter, r *http.Request) {
	a.pickerPage(w, r, "setup_species", true)
}

func (a *App) setupSpeciesSubmit(w http.ResponseWriter, r *http.Request) {
	if _, err := a.savePicker(r); err != nil {
		a.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, "/setup/locations", http.StatusSeeOther)
}

func (a *App) setupLocationsForm(w http.ResponseWriter, r *http.Request) {
	a.render(w, r, http.StatusOK, "setup_locations", Page{Title: "Where animals live"})
}

func (a *App) setupLocationsSubmit(w http.ResponseWriter, r *http.Request) {
	var names []string
	seen := map[string]bool{}
	for _, l := range strings.Split(r.PostFormValue("rooms"), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || seen[strings.ToLower(l)] {
			continue
		}
		if len([]rune(l)) > 80 {
			l = string([]rune(l)[:80])
		}
		seen[strings.ToLower(l)] = true
		names = append(names, l)
	}
	if len(names) > 50 {
		a.render(w, r, http.StatusUnprocessableEntity, "setup_locations", Page{Title: "Where animals live",
			Form:   map[string]string{"rooms": r.PostFormValue("rooms")},
			Errors: map[string]string{"rooms": "That's a lot! Add up to 50 here; you can add more later in Settings."}})
		return
	}
	u := currentUser(r)
	now := a.now()
	err := a.store.InTx(r.Context(), func(tx *sql.Tx) error {
		for _, n := range names {
			id, err := a.store.CreateLocation(r.Context(), tx, store.Location{Name: n, Kind: "room"}, now)
			if err != nil {
				return err
			}
			if err := a.store.Audit(r.Context(), tx, now, u.ID, store.ActionCreate, "location", id, "Added location "+n); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, "/setup/team", http.StatusSeeOther)
}

// Step 5 (optional): invite the team. Each invite shows its link right away,
// so the admin can text it, then invite the next person or finish.

type setupTeamData struct {
	RoleOptions []Option
	NewLink     string
	NewLinkFor  string
	Invited     []store.Invite
}

func (a *App) setupTeamPage(w http.ResponseWriter, r *http.Request, status int, d setupTeamData, form, errs map[string]string) {
	inv, err := a.store.PendingInvites(r.Context(), a.now())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	d.RoleOptions, d.Invited = roleOptions, inv
	a.render(w, r, status, "setup_team", Page{Title: "Invite your team", Data: d, Form: form, Errors: errs})
}

func (a *App) setupTeamForm(w http.ResponseWriter, r *http.Request) {
	a.setupTeamPage(w, r, http.StatusOK, setupTeamData{}, nil, nil)
}

func (a *App) setupTeamSubmit(w http.ResponseWriter, r *http.Request) {
	if r.PostFormValue("finish") == "1" {
		a.flash(w, r, "You're all set. Welcome to Open Rescue!")
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	link, form, errs, err := a.createInvite(r)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	if len(errs) > 0 {
		a.setupTeamPage(w, r, http.StatusUnprocessableEntity, setupTeamData{}, form, errs)
		return
	}
	a.setupTeamPage(w, r, http.StatusOK, setupTeamData{NewLink: link, NewLinkFor: form["email"]}, nil, nil)
}

func orgToForm(o store.Org) map[string]string {
	f := map[string]string{
		"org_name":     o.Name,
		"timezone":     o.TimeZone,
		"units":        o.Units,
		"currency":     o.Currency,
		"weight_units": o.WeightUnits,
	}
	if !validOption(timeZones, o.TimeZone) {
		f["timezone"] = "other"
		f["timezone_other"] = o.TimeZone
	}
	return f
}

// parseOrgForm validates the rescue-details form used by setup and settings.
func parseOrgForm(r *http.Request) (store.Org, map[string]string, map[string]string) {
	form := map[string]string{
		"org_name":       strings.TrimSpace(r.PostFormValue("org_name")),
		"timezone":       r.PostFormValue("timezone"),
		"timezone_other": strings.TrimSpace(r.PostFormValue("timezone_other")),
		"units":          r.PostFormValue("units"),
		"currency":       r.PostFormValue("currency"),
		"weight_units":   r.PostFormValue("weight_units"),
	}
	errs := map[string]string{}
	org := store.Org{Name: form["org_name"], Units: form["units"], Currency: form["currency"], WeightUnits: form["weight_units"]}
	if org.WeightUnits != "us" {
		org.WeightUnits = "metric"
	}
	if org.Name == "" {
		errs["org_name"] = "Please enter your rescue's name."
	} else if len(org.Name) > 120 {
		errs["org_name"] = "That name is too long (120 characters max)."
	}
	tz := form["timezone"]
	if tz == "other" {
		tz = form["timezone_other"]
	}
	if _, err := time.LoadLocation(tz); err != nil || tz == "" || tz == "Local" {
		errs["timezone"] = "Pick a time zone from the list, or enter one like America/Toronto."
	}
	org.TimeZone = tz
	if !validOption(unitSystems, org.Units) {
		errs["units"] = "Pick a unit system."
	}
	if !validOption(currencies, org.Currency) {
		errs["currency"] = "Pick a currency."
	}
	return org, form, errs
}
