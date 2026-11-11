package app

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
)

// pageLayouts maps each page template (web/templates/pages/<name>.html) to
// its layout: "app" has the navigation shell, "bare" is for logged-out pages.
var pageLayouts = map[string]string{
	"login":        "bare",
	"setup_admin":  "bare",
	"setup_rescue": "bare",
	"invite":       "bare",
	"error":        "bare",
	"today":        "app",
	"account":      "app",
	"settings":     "app",
	"team":         "app",
	"activity":     "app",
}

// Page is the data every template receives.
type Page struct {
	Title  string
	User   *store.User
	Org    store.Org
	Nav    []NavItem
	Active string // nav key to highlight
	Flash  string
	Errors map[string]string
	Form   map[string]string
	Data   any
}

// NavItem is one entry in the sidebar / bottom bar.
type NavItem struct {
	Key, Label, Href, Icon string
}

type navEntry struct {
	NavItem
	min store.Role
}

// navEntries lists shipped sections only; add rows as milestones land so
// nobody ever sees a menu item that leads nowhere.
var navEntries = []navEntry{
	{NavItem{"today", "Today", "/", "home"}, store.RoleVolunteer},
	{NavItem{"settings", "Settings", "/settings", "gear"}, store.RoleAdmin},
}

func navFor(u *store.User) []NavItem {
	if u == nil {
		return nil
	}
	var out []NavItem
	for _, e := range navEntries {
		if u.Role.AtLeast(e.min) {
			out = append(out, e.NavItem)
		}
	}
	return out
}

var funcs = template.FuncMap{
	"initials": func(name string) string {
		var b strings.Builder
		for _, f := range strings.Fields(name) {
			for _, r := range f {
				b.WriteRune(r)
				break
			}
			if b.Len() >= 2 {
				break
			}
		}
		return strings.ToUpper(b.String())
	},
	// localTime renders a stored UTC timestamp in the org's time zone.
	"localTime": func(stored, tz string) string {
		t, err := store.ParseTime(stored)
		if err != nil || t.IsZero() {
			return ""
		}
		loc, err := time.LoadLocation(tz)
		if err != nil {
			loc = time.UTC
		}
		return t.In(loc).Format("Jan 2, 2006 3:04 PM")
	},
	"roleLabel": func(r store.Role) string { return r.Label() },
}

func parsePages(fsys fs.FS) (map[string]*template.Template, error) {
	pages := make(map[string]*template.Template, len(pageLayouts))
	for name, layout := range pageLayouts {
		t, err := template.New(layout).Funcs(funcs).ParseFS(fsys,
			"templates/layouts/"+layout+".html",
			"templates/partials/*.html",
			"templates/pages/"+name+".html")
		if err != nil {
			return nil, fmt.Errorf("parsing page %s: %w", name, err)
		}
		pages[name] = t
	}
	return pages, nil
}

// render executes a page into a buffer first so a template error never
// produces half a page.
func (a *App) render(w http.ResponseWriter, r *http.Request, status int, name string, p Page) {
	t, ok := a.pages[name]
	if !ok {
		a.serverError(w, r, fmt.Errorf("unknown page %q", name))
		return
	}
	if p.User == nil {
		p.User = currentUser(r)
	}
	if p.Org.Name == "" {
		org, err := a.store.Org(r.Context())
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		p.Org = org
	}
	p.Nav = navFor(p.User)
	if p.Flash == "" {
		p.Flash = a.takeFlash(w, r)
	}
	if p.Errors == nil {
		p.Errors = map[string]string{}
	}
	if p.Form == nil {
		p.Form = map[string]string{}
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, pageLayouts[name], p); err != nil {
		a.serverError(w, r, fmt.Errorf("rendering %s: %w", name, err))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	buf.WriteTo(w)
}

type errorData struct {
	Heading, Detail string
}

func (a *App) renderError(w http.ResponseWriter, r *http.Request, status int, heading, detail string) {
	a.render(w, r, status, "error", Page{Title: heading, Data: errorData{heading, detail}})
}

func (a *App) serverError(w http.ResponseWriter, r *http.Request, err error) {
	a.log.Error("server error", "method", r.Method, "path", r.URL.Path, "err", err)
	http.Error(w, "Something went wrong on our side. Please try again.", http.StatusInternalServerError)
}

func (a *App) notFound(w http.ResponseWriter, r *http.Request) {
	a.renderError(w, r, http.StatusNotFound, "Page not found", "That page doesn't exist or has moved.")
}
