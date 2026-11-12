package app

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
	"github.com/leethobbit/open-rescue/internal/units"
	"github.com/leethobbit/open-rescue/internal/version"
)

// pageLayouts maps each page template (web/templates/pages/<name>.html) to
// its layout: "app" has the navigation shell, "bare" is for logged-out pages.
var pageLayouts = map[string]string{
	"login":              "bare",
	"setup_admin":        "bare",
	"setup_rescue":       "bare",
	"invite":             "bare",
	"error":              "bare",
	"setup_species":      "bare",
	"setup_locations":    "bare",
	"today":              "app",
	"account":            "app",
	"about":              "app",
	"settings":           "app",
	"team":               "app",
	"activity":           "app",
	"species_list":       "app",
	"species_library":    "app",
	"species_form":       "app",
	"species":            "app",
	"locations":          "app",
	"animals":            "app",
	"animal":             "app",
	"animal_form":        "app",
	"trait_fields":       "fragment",
	"backups":            "app",
	"medical":            "app",
	"people":             "app",
	"person":             "app",
	"person_form":        "app",
	"outcome":            "app",
	"checklists":         "app",
	"people_pick":        "fragment",
	"calendar":           "app",
	"calendar_form":      "app",
	"calendar_item":      "app",
	"calendar_hours":     "app",
	"money":              "app",
	"money_form":         "app",
	"money_entry":        "app",
	"money_letter":       "print",
	"money_settings":     "app",
	"reports":            "app",
	"care_sheet":         "print",
	"print_cards":        "print",
	"adoption_record":    "print",
	"paperwork_settings": "app",
	"setup_team":         "bare",
	"help":               "app",
}

// Page is the data every template receives.
type Page struct {
	Title   string
	User    *store.User
	Org     store.Org
	Nav     []NavItem
	Active  string // nav key to highlight
	Sub     string // sub-navigation key (settings tabs)
	Version string // running build, shown on every page for problem reports
	AssetV  string // cache-busting hash for app.css / app.js
	Flash   string
	// FlashInline renders the flash inside the page body (the animal care
	// panel) instead of the layout, so htmx partial swaps can show it.
	FlashInline bool
	Errors      map[string]string
	Form        map[string]string
	Data        any
	Demo        bool // running the throwaway demo: show the banner and role sign-in
}

// Row helpers let a partial see both its item and the page (for org units, options).
type traitRowData struct {
	Trait store.Trait
	Page  Page
}

type doseRowData struct {
	Dose       doseView
	Return     string // where to go after giving: today, medical, or "" for the animal page
	ShowAnimal bool
}

type locRowData struct {
	Loc  store.Location
	Page Page
}

// NavItem is one entry in the sidebar / bottom bar.
type NavItem struct {
	Key, Label, Href, Icon string
	SidebarOnly            bool // not in the phone tab bar (it fits six); reached from the top bar there
}

type navEntry struct {
	NavItem
	min store.Role
}

// navEntries lists shipped sections only; add rows as milestones land so
// nobody ever sees a menu item that leads nowhere.
var navEntries = []navEntry{
	{NavItem{"today", "Today", "/", "home", false}, store.RoleVolunteer},
	{NavItem{"animals", "Animals", "/animals", "paw", false}, store.RoleVolunteer},
	{NavItem{"calendar", "Calendar", "/calendar", "calendar", false}, store.RoleVolunteer},
	{NavItem{"medical", "Medical", "/medical", "cross", false}, store.RoleStaff},
	{NavItem{"people", "People", "/people", "people", false}, store.RoleStaff},
	{NavItem{"money", "Money", "/money", "money", false}, store.RoleStaff},
	{NavItem{"reports", "Reports", "/reports", "chart", true}, store.RoleAdmin},
}

// Settings isn't a tab (the phone tab bar fits six): admins reach it from the
// gear in the top bar, the sidebar footer and the account page.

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
	"temp":      units.FormatTemp,
	"tempUnit":  units.TempUnit,
	"money": func(cents *int64, currency string) string {
		if cents == nil {
			return ""
		}
		return units.FormatMoney(*cents, currency)
	},
	"groupLabel":    func(g string) string { return labelOr(groupLabels, g) },
	"variantLabel":  func(v string) string { return labelOr(variantLabels, v) },
	"traitsHeading": func(v string) string { return labelOr(traitHeadings, v) },
	"inheritLabel":  func(i string) string { return labelOr(inheritLabels, i) },
	"skillLabel":    func(s int) string { return labelOr(skillLabels, strconv.Itoa(s)) },
	"uvbLabel":      func(u string) string { return labelOr(uvbLabels, u) },
	"dietLabel":     func(d string) string { return labelOr(dietLabels, d) },
	"lines":         func(items []string) string { return strings.Join(items, "\n") },
	"lower":         strings.ToLower,
	"feeInput":      units.MoneyInput,
	"traitRow":      func(t store.Trait, p Page) traitRowData { return traitRowData{Trait: t, Page: p} },
	"locRow":        func(l store.Location, p Page) locRowData { return locRowData{Loc: l, Page: p} },
	"doseRow": func(d doseView, ret string, showAnimal bool) doseRowData {
		return doseRowData{Dose: d, Return: ret, ShowAnimal: showAnimal}
	},
	"statusLabel": func(s string) string { return labelOr(statusLabels, s) },
	"since":       func(stored, tz string) string { return ago(stored, time.Now(), tz) },
	"kb": func(b int64) string {
		if b >= 1<<20 {
			return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
		}
		return fmt.Sprintf("%d KB", (b+1023)/1024)
	},
	// stamp renders a stored UTC timestamp in the rescue's time zone.
	"stamp": func(stored, tz string) string {
		t, err := store.ParseTime(stored)
		if err != nil || t.IsZero() {
			return ""
		}
		loc, err := time.LoadLocation(tz)
		if err != nil {
			loc = time.UTC
		}
		return t.In(loc).Format("Mon Jan 2, 3:04 PM")
	},
	// inTZ renders a time in the rescue's time zone.
	"inTZ": func(t time.Time, tz string) string {
		loc, err := time.LoadLocation(tz)
		if err != nil {
			loc = time.UTC
		}
		return t.In(loc).Format("Jan 2, 2006 3:04 PM")
	},
	// day renders a YYYY-MM-DD date as "Nov 11, 2026".
	"day": func(d string) string {
		t, err := time.Parse("2006-01-02", d)
		if err != nil {
			return d
		}
		return t.Format("Jan 2, 2006")
	},
	"statusTone": func(s string) string { return statusTone[s] },
	"weight": func(g *int, system string) string {
		if g == nil {
			return ""
		}
		return units.FormatWeight(*g, system)
	},
	"optLabel":    func(opts []Option, v string) string { return labelOr(optionLabels(opts), v) },
	"intakeTypes": func() []Option { return intakeTypes },
	"conditions":  func() []Option { return conditionOptions },
	"sexes":       func() []Option { return sexOptions },
	"routes":      func() []Option { return routeOptions },
	"tagLabel":    func(t string) string { return labelOr(tagLabels, t) },
	"tagStatus":   func(s string) string { return labelOr(tagStatusLabels, s) },
	"picker": func(field, label, hint string, selected *store.Person, allowNew bool) personPickerData {
		return personPickerData{Field: field, Label: label, Hint: hint, Selected: selected, AllowNew: allowNew}
	},
	"kindLabel":   func(k string) string { return labelOr(kindLabels, k) },
	"hours":       hoursText,
	"newItemURL":  newItemURL,
	"weekURL":     weekURL,
	"itemMinutes": itemMinutes,
	"ledgerKind":  func(k string) string { return labelOr(ledgerKindLabels, k) },
	"methodLabel": func(m string) string { return labelOr(methodLabels, m) },
	"cents":       func(c int64, currency string) string { return units.FormatMoney(c, currency) },
	"isAdmin":     func(u *store.User) bool { return u != nil && u.Role.AtLeast(store.RoleAdmin) },
	"isStaff":     func(u *store.User) bool { return u != nil && u.Role.AtLeast(store.RoleStaff) },
	"deref1":      func(b *bool) bool { return b != nil && *b },
	"deref": func(p *int) int {
		if p == nil {
			return 0
		}
		return *p
	},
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
	p.Demo = a.cfg.Demo
	p.Version = version.Get().String()
	p.AssetV = a.assetV
	if p.Flash == "" && pageLayouts[name] != "fragment" {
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
	http.Error(w, "Something went wrong on our side. Please try again.\n\nIf it keeps happening, tell your admin "+
		"what you were doing and this version: Open Rescue "+version.Get().String(), http.StatusInternalServerError)
}

func (a *App) notFound(w http.ResponseWriter, r *http.Request) {
	a.renderError(w, r, http.StatusNotFound, "Page not found", "That page doesn't exist or has moved.")
}
