package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/leethobbit/open-rescue/internal/auth"
	"github.com/leethobbit/open-rescue/internal/demo"
	"github.com/leethobbit/open-rescue/internal/store"
)

// startSession logs the user in on this browser.
func (a *App) startSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	token, hash, err := auth.NewToken()
	if err != nil {
		return err
	}
	now := a.now()
	if err := a.store.CreateSession(r.Context(), a.store.DB, hash, userID, now, now.Add(sessionLifetime)); err != nil {
		return err
	}
	if err := a.store.TouchLogin(r.Context(), userID, now); err != nil {
		return fmt.Errorf("recording login: %w", err)
	}
	a.setCookie(w, r, sessionCookie, token, sessionLifetime)
	return nil
}

func (a *App) loginForm(w http.ResponseWriter, r *http.Request) {
	if currentUser(r) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	p := Page{Title: "Sign in", Form: map[string]string{"next": r.URL.Query().Get("next")}}
	if a.cfg.Demo {
		p.Title, p.Data = "Try the demo", demo.Logins
	}
	a.render(w, r, http.StatusOK, "login", p)
}

func (a *App) loginSubmit(w http.ResponseWriter, r *http.Request) {
	email := strings.TrimSpace(r.PostFormValue("email"))
	password := r.PostFormValue("password")
	next := r.PostFormValue("next")
	form := map[string]string{"email": email, "next": next}
	ip := a.clientIP(r)
	now := a.now()

	if !a.limiter.Allowed(ip, now) {
		a.render(w, r, http.StatusTooManyRequests, "login", Page{Title: "Sign in", Form: form,
			Errors: map[string]string{"form": "Too many attempts. Please wait 15 minutes and try again."}})
		return
	}

	u, err := a.store.UserByEmail(r.Context(), email)
	switch {
	case errors.Is(err, store.ErrNotFound):
		_ = a.hasher.Verify(dummyHash, password) // keep timing similar to a real check
	case err != nil:
		a.serverError(w, r, err)
		return
	}
	if err != nil || !u.Active || a.hasher.Verify(u.PasswordHash, password) != nil {
		a.limiter.Fail(ip, now)
		a.render(w, r, http.StatusUnauthorized, "login", Page{Title: "Sign in", Form: form,
			Errors: map[string]string{"form": "That email and password don't match an active account."}})
		return
	}
	a.limiter.Reset(ip)
	if err := a.startSession(w, r, u.ID); err != nil {
		a.serverError(w, r, err)
		return
	}
	if err := a.store.Audit(r.Context(), a.store.DB, now, u.ID, store.ActionLogin, "user", u.ID, "Signed in"); err != nil {
		a.log.Error("audit login", "err", err)
	}
	if !a.setupDone.Load() {
		next = "/setup"
	}
	http.Redirect(w, r, safeNext(next), http.StatusSeeOther)
}

func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	if s := currentSession(r); s != nil {
		if err := a.store.DeleteSession(r.Context(), s.TokenHash); err != nil {
			a.log.Error("deleting session", "err", err)
		}
	}
	a.clearCookie(w, r, sessionCookie)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

type inviteData struct {
	Invite store.Invite
}

func (a *App) lookupInvite(ctx context.Context, token string) (store.Invite, error) {
	return a.store.InviteByToken(ctx, auth.HashToken(token), a.now())
}

func (a *App) inviteForm(w http.ResponseWriter, r *http.Request) {
	inv, err := a.lookupInvite(r.Context(), r.PathValue("token"))
	if errors.Is(err, store.ErrNotFound) {
		a.renderError(w, r, http.StatusNotFound, "This link has expired or was already used",
			"Ask an admin at your rescue to send you a new one.")
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	title := "Join your rescue"
	if inv.Kind == store.InviteKindReset {
		title = "Choose a new password"
	}
	a.render(w, r, http.StatusOK, "invite", Page{Title: title, Data: inviteData{inv}})
}

func (a *App) inviteSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	inv, err := a.lookupInvite(ctx, r.PathValue("token"))
	if errors.Is(err, store.ErrNotFound) {
		a.renderError(w, r, http.StatusNotFound, "This link has expired or was already used",
			"Ask an admin at your rescue to send you a new one.")
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}

	name := strings.TrimSpace(r.PostFormValue("display_name"))
	password := r.PostFormValue("password")
	errs := map[string]string{}
	if inv.Kind == store.InviteKindInvite && name == "" {
		errs["display_name"] = "Please enter your name."
	}
	if msg := passwordProblem(password, r.PostFormValue("password_confirm")); msg != "" {
		errs["password"] = msg
	}
	if len(errs) > 0 {
		a.render(w, r, http.StatusUnprocessableEntity, "invite", Page{Title: "Join your rescue",
			Data: inviteData{inv}, Errors: errs, Form: map[string]string{"display_name": name}})
		return
	}
	hash, err := a.hasher.Hash(password)
	if err != nil {
		a.serverError(w, r, err)
		return
	}

	now := a.now()
	var userID int64
	var emailTaken bool
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.MarkInviteUsed(ctx, tx, inv.ID, now); err != nil {
			return err
		}
		if inv.Kind == store.InviteKindReset {
			userID = inv.UserID
			if err := a.store.SetPassword(ctx, tx, userID, hash, now); err != nil {
				return err
			}
			if err := a.store.DeleteUserSessions(ctx, tx, userID); err != nil {
				return err
			}
			return a.store.Audit(ctx, tx, now, userID, store.ActionUpdate, "user", userID, "Password reset with admin link")
		}
		if _, err := a.store.UserByEmail(ctx, inv.Email); err == nil {
			emailTaken = true
			return errors.New("email already registered")
		}
		id, err := a.store.CreateUser(ctx, tx, store.User{Email: inv.Email, DisplayName: name, Role: inv.Role, PasswordHash: hash}, now)
		if err != nil {
			return err
		}
		userID = id
		// Everyone with a login is also a person, so shifts and onboarding can refer to them.
		first, last, _ := strings.Cut(name, " ")
		pid, err := a.store.CreatePerson(ctx, tx, store.Person{FirstName: first, LastName: strings.TrimSpace(last), Email: inv.Email}, now)
		if err != nil {
			return err
		}
		tag := "staff"
		if inv.Role == store.RoleVolunteer {
			tag = "volunteer"
		}
		if err := a.store.SetTag(ctx, tx, pid, tag, "active", now.Format("2006-01-02")); err != nil {
			return err
		}
		if err := a.store.LinkUserPerson(ctx, tx, id, pid); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, id, store.ActionCreate, "user", id,
			fmt.Sprintf("Joined as %s from an invite", inv.Role.Label()))
	})
	if emailTaken {
		a.renderError(w, r, http.StatusConflict, "You already have an account",
			"Sign in with your email instead, or ask an admin for a password reset link.")
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		a.renderError(w, r, http.StatusConflict, "This link was just used",
			"Ask an admin at your rescue to send you a new one.")
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	if err := a.startSession(w, r, userID); err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Welcome! You're signed in.")
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// passwordProblem returns a user-facing message, or "" when the password is acceptable.
func passwordProblem(password, confirm string) string {
	switch {
	case len([]rune(password)) < auth.MinPasswordLen:
		return fmt.Sprintf("Use at least %d characters. A short phrase works well.", auth.MinPasswordLen)
	case len(password) > 256:
		return "That password is too long."
	case password != confirm:
		return "The two passwords don't match."
	}
	return ""
}

// dummyHash is verified when an email is unknown, so response time doesn't
// reveal which emails have accounts. Generated once with default iterations.
var dummyHash = func() string {
	h, err := auth.Hasher{}.Hash("open-rescue-dummy-password")
	if err != nil {
		panic(err) // crypto/rand failure at startup
	}
	return h
}()
