package app

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/leethobbit/open-rescue/internal/auth"
	"github.com/leethobbit/open-rescue/internal/store"
)

func (a *App) settingsForm(w http.ResponseWriter, r *http.Request) {
	org, err := a.store.Org(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	form := orgToForm(org)
	a.render(w, r, http.StatusOK, "settings", Page{Title: "Settings", Active: "settings", Sub: "details", Org: org,
		Form: form, Data: newOrgFormData(org.TimeZone)})
}

func (a *App) settingsSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	org, form, errs := parseOrgForm(r)
	if len(errs) > 0 {
		a.render(w, r, http.StatusUnprocessableEntity, "settings", Page{Title: "Settings", Active: "settings", Sub: "details",
			Form: form, Errors: errs, Data: newOrgFormData(form["timezone"])})
		return
	}
	u := currentUser(r)
	now := a.now()
	err := a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.SaveOrgDetails(ctx, tx, org); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "settings", 0, "Rescue details updated")
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Saved.")
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

type teamData struct {
	Users       []store.User
	Invites     []store.Invite
	RoleOptions []Option
	NewLink     string // shown once, right after creating an invite or reset
	NewLinkFor  string
	NewLinkKind string
}

func (a *App) teamPageData(r *http.Request) (teamData, error) {
	users, err := a.store.ListUsers(r.Context())
	if err != nil {
		return teamData{}, err
	}
	invites, err := a.store.PendingInvites(r.Context(), a.now())
	if err != nil {
		return teamData{}, err
	}
	return teamData{Users: users, Invites: invites, RoleOptions: roleOptions}, nil
}

func (a *App) teamPage(w http.ResponseWriter, r *http.Request) {
	d, err := a.teamPageData(r)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "team", Page{Title: "Team", Active: "settings", Sub: "team", Data: d})
}

func (a *App) linkFor(r *http.Request, token string) string {
	scheme := "http"
	if a.secure(r) {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s/invite/%s", scheme, r.Host, token)
}

// createInvite validates the invite form and makes a one-time link. With
// form errors it returns them (and no link); err is for server failures.
func (a *App) createInvite(r *http.Request) (link string, form, errs map[string]string, err error) {
	ctx := r.Context()
	email := store.NormalizeEmail(r.PostFormValue("email"))
	role := store.Role(r.PostFormValue("role"))
	form = map[string]string{"email": email, "role": string(role)}
	errs = map[string]string{}
	if !strings.Contains(email, "@") {
		errs["email"] = "Enter the email address they'll sign in with."
	} else if _, err := a.store.UserByEmail(ctx, email); err == nil {
		errs["email"] = "Someone on the team already uses that email."
	}
	if !role.Valid() {
		errs["role"] = "Pick a role."
	}
	if len(errs) > 0 {
		return "", form, errs, nil
	}
	token, hash, err := auth.NewToken()
	if err != nil {
		return "", form, nil, err
	}
	u := currentUser(r)
	now := a.now()
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		id, err := a.store.CreateInvite(ctx, tx, hash, store.Invite{Kind: store.InviteKindInvite, Email: email,
			Role: role, CreatedBy: u.ID}, now, now.Add(inviteLifetime))
		if err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionCreate, "invite", id,
			fmt.Sprintf("Invited %s as %s", email, role.Label()))
	})
	return a.linkFor(r, token), form, nil, err
}

func (a *App) teamInvite(w http.ResponseWriter, r *http.Request) {
	link, form, errs, err := a.createInvite(r)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	d, err := a.teamPageData(r)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	if len(errs) > 0 {
		a.render(w, r, http.StatusUnprocessableEntity, "team", Page{Title: "Team", Active: "settings", Sub: "team", Data: d,
			Errors: errs, Form: form})
		return
	}
	d.NewLink, d.NewLinkFor, d.NewLinkKind = link, form["email"], store.InviteKindInvite
	a.render(w, r, http.StatusOK, "team", Page{Title: "Team", Active: "settings", Sub: "team", Data: d})
}

func (a *App) teamRevokeInvite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		a.notFound(w, r)
		return
	}
	u := currentUser(r)
	now := a.now()
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.RevokeInvite(ctx, tx, id, now); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionDelete, "invite", id, "Invite cancelled")
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Invite cancelled.")
	http.Redirect(w, r, "/settings/team", http.StatusSeeOther)
}

var errLastAdmin = errors.New("last admin")

func (a *App) teamUpdate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		a.notFound(w, r)
		return
	}
	target, err := a.store.UserByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	role := store.Role(r.PostFormValue("role"))
	active := r.PostFormValue("active") == "1"
	if !role.Valid() {
		a.flash(w, r, "Pick a valid role.")
		http.Redirect(w, r, "/settings/team", http.StatusSeeOther)
		return
	}
	me := currentUser(r)
	if target.ID == me.ID && (role != store.RoleAdmin || !active) {
		a.flash(w, r, "You can't remove your own admin access. Ask another admin to do it.")
		http.Redirect(w, r, "/settings/team", http.StatusSeeOther)
		return
	}
	now := a.now()
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.SetRoleActive(ctx, tx, id, role, active, now); err != nil {
			return err
		}
		n, err := a.store.CountActiveAdmins(ctx, tx)
		if err != nil {
			return err
		}
		if n == 0 {
			return errLastAdmin
		}
		if !active {
			if err := a.store.DeleteUserSessions(ctx, tx, id); err != nil {
				return err
			}
		}
		state := "active"
		if !active {
			state = "deactivated"
		}
		return a.store.Audit(ctx, tx, now, me.ID, store.ActionUpdate, "user", id,
			fmt.Sprintf("%s: %s, %s", target.DisplayName, role.Label(), state))
	})
	if errors.Is(err, errLastAdmin) {
		a.flash(w, r, "The rescue needs at least one active admin.")
		http.Redirect(w, r, "/settings/team", http.StatusSeeOther)
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Saved changes for "+target.DisplayName+".")
	http.Redirect(w, r, "/settings/team", http.StatusSeeOther)
}

func (a *App) teamReset(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		a.notFound(w, r)
		return
	}
	target, err := a.store.UserByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	token, hash, err := auth.NewToken()
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	me := currentUser(r)
	now := a.now()
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		inviteID, err := a.store.CreateInvite(ctx, tx, hash, store.Invite{Kind: store.InviteKindReset, Email: target.Email,
			UserID: target.ID, CreatedBy: me.ID}, now, now.Add(resetLifetime))
		if err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, me.ID, store.ActionCreate, "invite", inviteID,
			"Password reset link for "+target.DisplayName)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	d, err := a.teamPageData(r)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	d.NewLink, d.NewLinkFor, d.NewLinkKind = a.linkFor(r, token), target.DisplayName, store.InviteKindReset
	a.render(w, r, http.StatusOK, "team", Page{Title: "Team", Active: "settings", Sub: "team", Data: d})
}

func (a *App) activityPage(w http.ResponseWriter, r *http.Request) {
	entries, err := a.store.RecentAudit(r.Context(), 200)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.render(w, r, http.StatusOK, "activity", Page{Title: "Activity", Active: "settings", Sub: "activity", Data: entries})
}
