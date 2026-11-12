package app

import (
	"io"
	"net/http"
	"strings"

	"github.com/leethobbit/open-rescue/internal/demo"
	"github.com/leethobbit/open-rescue/internal/store"
)

// Demo mode (-demo): one sign-in button per role instead of passwords, a
// banner on every page, and a few things switched off so a public demo stays
// tidy and can't be used to host files.

// demoLogin signs the visitor in as the demo user for the chosen role.
func (a *App) demoLogin(w http.ResponseWriter, r *http.Request) {
	id, ok := a.cfg.DemoUsers[store.Role(r.PostFormValue("role"))]
	if !ok {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s := currentSession(r); s != nil { // switching roles
		if err := a.store.DeleteSession(r.Context(), s.TokenHash); err != nil {
			a.log.Error("deleting session", "err", err)
		}
	}
	if err := a.startSession(w, r, id); err != nil {
		a.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// demoPhotoCredits attributes the demo's freely licensed species photos.
func (a *App) demoPhotoCredits(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, demo.PhotoCredits())
}

// demoBlocked lists POST routes that are off in the demo: they invite
// strangers, change who can sign in, or fill the disk.
func demoBlocked(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	switch {
	case strings.HasPrefix(p, "/settings/team"), strings.HasPrefix(p, "/invite/"), strings.HasPrefix(p, "/setup"),
		p == "/settings/backups", p == "/account":
		return true
	}
	// Any upload (photos, signed waivers). Forms that are multipart but carry
	// no file, like ticking an onboarding item, still work.
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, 25<<20)
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			return true
		}
		for _, files := range r.MultipartForm.File {
			for _, f := range files {
				if f.Size > 0 || f.Filename != "" {
					return true
				}
			}
		}
	}
	return false
}

func (a *App) demoGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && demoBlocked(w, r) {
			a.renderError(w, r, http.StatusForbidden, "That's switched off in the demo",
				"Uploading files, inviting people, changing accounts and making backups all work in a real install. "+
					"They're off here so the demo stays tidy for everyone.")
			return
		}
		next.ServeHTTP(w, r)
	})
}
