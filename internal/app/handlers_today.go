package app

import (
	"database/sql"
	"net/http"
	"strings"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
)

type checklistItem struct {
	Label, Href string
	Done        bool
}

type todayData struct {
	Greeting      string
	Checklist     []checklistItem
	ChecklistDone bool
}

func greeting(now time.Time, tz string) string {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	switch h := now.In(loc).Hour(); {
	case h < 12:
		return "Good morning"
	case h < 17:
		return "Good afternoon"
	default:
		return "Good evening"
	}
}

func (a *App) today(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := currentUser(r)
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	d := todayData{Greeting: greeting(a.now(), org.TimeZone)}

	// Getting-started checklist (admins only). Items are added as features ship.
	if u.Role.AtLeast(store.RoleAdmin) {
		n, err := a.store.CountUsers(ctx)
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		invites, err := a.store.PendingInvites(ctx, a.now())
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		nSpecies, err := a.store.CountActiveSpecies(ctx)
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		nLocations, err := a.store.CountLocations(ctx)
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		nAnimals, err := a.store.CountAnimals(ctx)
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		nFed, err := a.store.CountCareLogs(ctx, "fed")
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		d.Checklist = []checklistItem{
			{Label: "Set up your rescue", Href: "/settings", Done: true},
			{Label: "Choose the species you care for", Href: "/settings/species/library", Done: nSpecies > 0},
			{Label: "Add your rooms and enclosures", Href: "/settings/locations", Done: nLocations > 0},
			{Label: "Add your first animal", Href: "/animals/new", Done: nAnimals > 0},
			{Label: "Log a feeding", Href: "/animals", Done: nFed > 0},
			{Label: "Invite your team", Href: "/settings/team", Done: n > 1 || len(invites) > 0},
		}
		d.ChecklistDone = true
		for _, c := range d.Checklist {
			d.ChecklistDone = d.ChecklistDone && c.Done
		}
	}
	a.render(w, r, http.StatusOK, "today", Page{Title: "Today", Active: "today", Org: org, Data: d})
}

func (a *App) accountForm(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	a.render(w, r, http.StatusOK, "account", Page{Title: "Your account",
		Form: map[string]string{"display_name": u.DisplayName}})
}

func (a *App) accountSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := currentUser(r)
	name := strings.TrimSpace(r.PostFormValue("display_name"))
	current := r.PostFormValue("current_password")
	newPw := r.PostFormValue("new_password")
	errs := map[string]string{}
	if name == "" {
		errs["display_name"] = "Please enter your name."
	}
	changePw := newPw != ""
	if changePw {
		if a.hasher.Verify(u.PasswordHash, current) != nil {
			errs["current_password"] = "That isn't your current password."
		}
		if msg := passwordProblem(newPw, r.PostFormValue("new_password_confirm")); msg != "" {
			errs["new_password"] = msg
		}
	}
	if len(errs) > 0 {
		a.render(w, r, http.StatusUnprocessableEntity, "account", Page{Title: "Your account",
			Errors: errs, Form: map[string]string{"display_name": name}})
		return
	}
	var hash string
	if changePw {
		var err error
		if hash, err = a.hasher.Hash(newPw); err != nil {
			a.serverError(w, r, err)
			return
		}
	}
	now := a.now()
	err := a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.SetDisplayName(ctx, tx, u.ID, name, now); err != nil {
			return err
		}
		summary := "Updated own profile"
		if changePw {
			if err := a.store.SetPassword(ctx, tx, u.ID, hash, now); err != nil {
				return err
			}
			// Sign out other browsers; keep this one.
			if err := a.store.DeleteOtherSessions(ctx, tx, u.ID, currentSession(r).TokenHash); err != nil {
				return err
			}
			summary = "Changed own password"
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "user", u.ID, summary)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Saved.")
	http.Redirect(w, r, "/account", http.StatusSeeOther)
}
