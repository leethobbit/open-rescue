// Package app wires HTTP routes, middleware and page handlers.
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/leethobbit/open-rescue/internal/auth"
	"github.com/leethobbit/open-rescue/internal/backup"
	"github.com/leethobbit/open-rescue/internal/library"
	"github.com/leethobbit/open-rescue/internal/store"
	"github.com/leethobbit/open-rescue/internal/version"
	"github.com/leethobbit/open-rescue/web"
)

// Config holds deployment options from flags/env.
type Config struct {
	// SetupCode must be entered to create the first admin. Empty after setup.
	SetupCode string
	// TrustProxy honors X-Forwarded-For / X-Forwarded-Proto from a reverse proxy.
	TrustProxy bool
	// SecureCookies forces the Secure cookie flag even without TLS detection.
	SecureCookies bool
	// DataDir holds uploaded files under DataDir/files.
	DataDir string
	// Backups manages database backups; nil disables the Backups page.
	Backups *backup.Manager
	// Demo runs against throwaway sample data: sign-in is a button per role
	// (DemoUsers), and uploads, invites and backups are switched off.
	Demo      bool
	DemoUsers map[store.Role]int64
}

const (
	sessionCookie   = "or_session"
	flashCookie     = "or_flash"
	sessionLifetime = 30 * 24 * time.Hour
	inviteLifetime  = 7 * 24 * time.Hour
	resetLifetime   = 48 * time.Hour
)

type App struct {
	store     *store.Store
	hasher    auth.Hasher
	log       *slog.Logger
	cfg       Config
	pages     map[string]*template.Template
	static    fs.FS
	limiter   *auth.Limiter
	now       func() time.Time
	setupDone atomic.Bool
	library   map[string]library.Species // by key, for "revert to library version"
	assetV    string                     // content hash appended to CSS/JS URLs to bust caches
}

// assetHash fingerprints the app's own static files so a new build's CSS/JS
// is fetched immediately even though browsers cache static files for a year.
func assetHash(static fs.FS) (string, error) {
	h := sha256.New()
	for _, name := range []string{"css/app.css", "js/app.js"} {
		b, err := fs.ReadFile(static, name)
		if err != nil {
			return "", fmt.Errorf("hashing %s: %w", name, err)
		}
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))[:10], nil
}

// New builds the app, parses templates and reads the setup state.
func New(ctx context.Context, st *store.Store, hasher auth.Hasher, log *slog.Logger, cfg Config, lib []library.Species) (*App, error) {
	static, err := fs.Sub(web.FS, "static")
	if err != nil {
		return nil, fmt.Errorf("static fs: %w", err)
	}
	pages, err := parsePages(web.FS)
	if err != nil {
		return nil, err
	}
	assetV, err := assetHash(static)
	if err != nil {
		return nil, err
	}
	a := &App{
		store:   st,
		hasher:  hasher,
		log:     log,
		cfg:     cfg,
		pages:   pages,
		static:  static,
		limiter: auth.NewLimiter(10, 15*time.Minute),
		now:     time.Now,
		library: make(map[string]library.Species, len(lib)),
		assetV:  assetV,
	}
	for _, sp := range lib {
		a.library[sp.Key] = sp
	}
	org, err := st.Org(ctx)
	if err != nil {
		return nil, err
	}
	a.setupDone.Store(org.SetupDone())
	return a, nil
}

// Handler returns the fully wrapped HTTP handler.
func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", a.healthz)
	mux.Handle("GET /static/", http.StripPrefix("/static/", cacheStatic(http.FileServerFS(a.static))))

	mux.HandleFunc("GET /setup", a.setupAdminForm)
	mux.HandleFunc("POST /setup", a.setupAdminSubmit)
	mux.Handle("GET /setup/rescue", a.require(store.RoleAdmin, a.setupRescueForm))
	mux.Handle("POST /setup/rescue", a.require(store.RoleAdmin, a.setupRescueSubmit))

	mux.HandleFunc("GET /login", a.loginForm)
	mux.HandleFunc("POST /login", a.loginSubmit)
	if a.cfg.Demo {
		mux.HandleFunc("POST /demo/login", a.demoLogin)
		mux.HandleFunc("GET /demo/photo-credits", a.demoPhotoCredits)
	}
	mux.HandleFunc("POST /logout", a.logout)
	mux.HandleFunc("GET /invite/{token}", a.inviteForm)
	mux.HandleFunc("POST /invite/{token}", a.inviteSubmit)

	mux.Handle("GET /{$}", a.require(store.RoleVolunteer, a.today))
	mux.Handle("GET /account", a.require(store.RoleVolunteer, a.accountForm))
	mux.Handle("POST /account", a.require(store.RoleVolunteer, a.accountSubmit))

	mux.Handle("GET /settings", a.require(store.RoleAdmin, a.settingsForm))
	mux.Handle("POST /settings", a.require(store.RoleAdmin, a.settingsSubmit))
	mux.Handle("GET /settings/team", a.require(store.RoleAdmin, a.teamPage))
	mux.Handle("POST /settings/team/invite", a.require(store.RoleAdmin, a.teamInvite))
	mux.Handle("POST /settings/team/invite/{id}/revoke", a.require(store.RoleAdmin, a.teamRevokeInvite))
	mux.Handle("POST /settings/team/{id}", a.require(store.RoleAdmin, a.teamUpdate))
	mux.Handle("POST /settings/team/{id}/reset", a.require(store.RoleAdmin, a.teamReset))
	mux.Handle("GET /settings/activity", a.require(store.RoleAdmin, a.activityPage))
	mux.Handle("GET /about", a.require(store.RoleVolunteer, a.aboutPage))
	mux.Handle("GET /help", a.require(store.RoleVolunteer, a.helpPage))
	mux.Handle("GET /settings/backups", a.require(store.RoleAdmin, a.backupsPage))
	mux.Handle("POST /settings/backups", a.require(store.RoleAdmin, a.backupNow))
	mux.Handle("GET /settings/backups/download/{name}", a.require(store.RoleAdmin, a.backupDownload))
	mux.Handle("GET /settings/backups/export", a.require(store.RoleAdmin, a.backupExport))

	// M2: species library, traits, locations, setup steps 3-4.
	mux.Handle("GET /setup/species", a.require(store.RoleAdmin, a.setupSpeciesForm))
	mux.Handle("POST /setup/species", a.require(store.RoleAdmin, a.setupSpeciesSubmit))
	mux.Handle("GET /setup/locations", a.require(store.RoleAdmin, a.setupLocationsForm))
	mux.Handle("POST /setup/locations", a.require(store.RoleAdmin, a.setupLocationsSubmit))
	mux.Handle("GET /setup/team", a.require(store.RoleAdmin, a.setupTeamForm))
	mux.Handle("POST /setup/team", a.require(store.RoleAdmin, a.setupTeamSubmit))
	mux.Handle("GET /species/{id}", a.require(store.RoleVolunteer, a.speciesPage))
	mux.Handle("GET /settings/species", a.require(store.RoleAdmin, a.speciesList))
	mux.Handle("GET /settings/species/library", a.require(store.RoleAdmin, a.speciesLibraryForm))
	mux.Handle("POST /settings/species/library", a.require(store.RoleAdmin, a.speciesLibrarySubmit))
	mux.Handle("GET /settings/species/new", a.require(store.RoleAdmin, a.speciesNewForm))
	mux.Handle("POST /settings/species/new", a.require(store.RoleAdmin, a.speciesNewSubmit))
	mux.Handle("GET /settings/species/{id}/edit", a.require(store.RoleAdmin, a.speciesEditForm))
	mux.Handle("POST /settings/species/{id}/edit", a.require(store.RoleAdmin, a.speciesEditSubmit))
	mux.Handle("POST /settings/species/{id}/revert", a.require(store.RoleAdmin, a.speciesRevert))
	mux.Handle("POST /settings/species/{id}/active", a.require(store.RoleAdmin, a.speciesToggleActive))
	mux.Handle("POST /settings/species/{id}/traits", a.require(store.RoleAdmin, a.traitCreate))
	mux.Handle("POST /settings/traits/{id}", a.require(store.RoleAdmin, a.traitUpdate))
	mux.Handle("GET /settings/locations", a.require(store.RoleAdmin, a.locationsPage))
	mux.Handle("POST /settings/locations", a.require(store.RoleAdmin, a.locationCreate))
	mux.Handle("POST /settings/locations/{id}", a.require(store.RoleAdmin, a.locationUpdate))

	// M3: animals, care log, photos.
	mux.Handle("GET /animals", a.require(store.RoleVolunteer, a.animalsList))
	mux.Handle("GET /animals/new", a.require(store.RoleStaff, a.animalNewForm))
	mux.Handle("POST /animals/new", a.require(store.RoleStaff, a.animalNewSubmit))
	mux.Handle("GET /animals/trait-fields", a.require(store.RoleStaff, a.traitFields))
	mux.Handle("GET /animals/{id}", a.require(store.RoleVolunteer, a.animalPage))
	mux.Handle("GET /animals/{id}/edit", a.require(store.RoleStaff, a.animalEditForm))
	mux.Handle("POST /animals/{id}/edit", a.require(store.RoleStaff, a.animalEditSubmit))
	mux.Handle("POST /animals/{id}/status", a.require(store.RoleStaff, a.animalStatus))
	mux.Handle("POST /animals/{id}/move", a.require(store.RoleStaff, a.animalMove))
	mux.Handle("POST /animals/{id}/brumation", a.require(store.RoleStaff, a.animalBrumation))
	mux.Handle("POST /animals/{id}/delete", a.require(store.RoleAdmin, a.animalDelete))
	mux.Handle("POST /animals/{id}/log", a.require(store.RoleVolunteer, a.careLogSubmit))
	mux.Handle("POST /carelogs/{id}/delete", a.require(store.RoleVolunteer, a.careLogDelete))
	mux.Handle("POST /animals/{id}/photos", a.require(store.RoleStaff, a.photoUpload))
	mux.Handle("POST /animals/{id}/photos/{fid}/primary", a.require(store.RoleStaff, a.photoPrimary))
	mux.Handle("POST /animals/{id}/photos/{fid}/delete", a.require(store.RoleStaff, a.photoDelete))
	mux.Handle("GET /files/{id}", a.require(store.RoleVolunteer, a.serveFile))

	// M6: people, onboarding, fosters, outcomes.
	mux.Handle("GET /people", a.require(store.RoleStaff, a.peopleList))
	mux.Handle("GET /people/new", a.require(store.RoleStaff, a.personNewForm))
	mux.Handle("POST /people/new", a.require(store.RoleStaff, a.personNewSubmit))
	mux.Handle("GET /people/pick", a.require(store.RoleStaff, a.personPick))
	mux.Handle("GET /people/{id}", a.require(store.RoleStaff, a.personPage))
	mux.Handle("GET /people/{id}/edit", a.require(store.RoleStaff, a.personEditForm))
	mux.Handle("POST /people/{id}/edit", a.require(store.RoleStaff, a.personEditSubmit))
	mux.Handle("POST /people/{id}/tags", a.require(store.RoleStaff, a.personTag))
	mux.Handle("POST /people/{id}/checklist/{tid}", a.require(store.RoleStaff, a.personChecklist))
	mux.Handle("GET /settings/checklists", a.require(store.RoleAdmin, a.checklistSettings))
	mux.Handle("POST /settings/checklists", a.require(store.RoleAdmin, a.checklistTemplateCreate))
	mux.Handle("POST /settings/checklists/{id}", a.require(store.RoleAdmin, a.checklistTemplateUpdate))
	mux.Handle("GET /animals/{id}/outcome", a.require(store.RoleStaff, a.outcomeForm))
	mux.Handle("POST /animals/{id}/outcome", a.require(store.RoleStaff, a.outcomeSubmit))
	mux.Handle("POST /animals/{id}/foster", a.require(store.RoleStaff, a.fosterStart))
	mux.Handle("POST /animals/{id}/foster/end", a.require(store.RoleStaff, a.fosterEnd))

	// M5: medical.
	mux.Handle("GET /medical", a.require(store.RoleStaff, a.medicalPage))
	mux.Handle("POST /animals/{id}/exams", a.require(store.RoleStaff, a.examCreate))
	mux.Handle("POST /animals/{id}/treatments", a.require(store.RoleStaff, a.treatmentCreate))
	mux.Handle("POST /treatments/{id}/stop", a.require(store.RoleStaff, a.treatmentStop))
	mux.Handle("POST /doses/{id}/give", a.require(store.RoleVolunteer, a.doseRecord(false)))
	mux.Handle("POST /doses/{id}/skip", a.require(store.RoleVolunteer, a.doseRecord(true)))
	mux.Handle("POST /doses/{id}/undo", a.require(store.RoleStaff, a.doseUndo))
	mux.Handle("POST /animals/{id}/recurring", a.require(store.RoleStaff, a.recurringCreate))
	mux.Handle("POST /recurring/{id}/done", a.require(store.RoleStaff, a.recurringDone))
	mux.Handle("POST /recurring/{id}", a.require(store.RoleStaff, a.recurringUpdate))

	// M7: calendar, assignments, volunteer hours.
	mux.Handle("GET /calendar", a.require(store.RoleVolunteer, a.calendarPage))
	mux.Handle("GET /calendar/new", a.require(store.RoleStaff, a.calendarNewForm))
	mux.Handle("POST /calendar/new", a.require(store.RoleStaff, a.calendarNewSubmit))
	mux.Handle("GET /calendar/hours", a.require(store.RoleStaff, a.calendarHours))
	mux.Handle("GET /calendar/{id}", a.require(store.RoleVolunteer, a.calendarItemPage))
	mux.Handle("GET /calendar/{id}/edit", a.require(store.RoleStaff, a.calendarEditForm))
	mux.Handle("POST /calendar/{id}/edit", a.require(store.RoleStaff, a.calendarEditSubmit))
	mux.Handle("POST /calendar/{id}/delete", a.require(store.RoleStaff, a.calendarDelete))
	mux.Handle("POST /calendar/{id}/assign", a.require(store.RoleStaff, a.calendarAssign))
	mux.Handle("POST /calendar/{id}/unassign", a.require(store.RoleStaff, a.calendarUnassign))
	mux.Handle("POST /calendar/{id}/attendance", a.require(store.RoleStaff, a.calendarAttendance))
	mux.Handle("POST /calendar/{id}/attendance/all", a.require(store.RoleStaff, a.calendarAttendanceAll))

	// M8: money.
	mux.Handle("GET /money", a.require(store.RoleStaff, a.moneyPage))
	mux.Handle("GET /money/new", a.require(store.RoleStaff, a.moneyNewForm))
	mux.Handle("POST /money/new", a.require(store.RoleStaff, a.moneyNewSubmit))
	mux.Handle("GET /money/{id}", a.require(store.RoleStaff, a.moneyEntryPage))
	mux.Handle("GET /money/{id}/edit", a.require(store.RoleStaff, a.moneyEditForm))
	mux.Handle("POST /money/{id}/edit", a.require(store.RoleStaff, a.moneyEditSubmit))
	mux.Handle("POST /money/{id}/delete", a.require(store.RoleStaff, a.moneyDelete))
	mux.Handle("GET /money/{id}/letter", a.require(store.RoleStaff, a.moneyLetter))
	mux.Handle("POST /money/{id}/acknowledge", a.require(store.RoleStaff, a.moneyAcknowledge))
	mux.Handle("GET /settings/money", a.require(store.RoleAdmin, a.moneySettings))
	mux.Handle("POST /settings/money", a.require(store.RoleAdmin, a.moneySettingsSubmit))
	mux.Handle("POST /settings/categories", a.require(store.RoleAdmin, a.categoryCreate))
	mux.Handle("POST /settings/categories/{id}", a.require(store.RoleAdmin, a.categoryUpdate))

	// M9: reports.
	mux.Handle("GET /reports", a.require(store.RoleAdmin, a.reportsHome))
	mux.Handle("GET /reports/{page}", a.require(store.RoleAdmin, a.reportsPage))
	mux.Handle("GET /reports/{page}/csv/{section}", a.require(store.RoleAdmin, a.reportCSV))

	// M10: printables, setup step 5, help.
	mux.Handle("GET /animals/{id}/care-sheet", a.require(store.RoleVolunteer, a.careSheet))
	mux.Handle("GET /animals/{id}/card", a.require(store.RoleVolunteer, a.enclosureCard))
	mux.Handle("GET /animals/cards", a.require(store.RoleVolunteer, a.enclosureCards))
	mux.Handle("GET /animals/{id}/adoption-record", a.require(store.RoleStaff, a.adoptionRecord))
	mux.Handle("GET /settings/paperwork", a.require(store.RoleAdmin, a.paperworkSettings))
	mux.Handle("POST /settings/paperwork", a.require(store.RoleAdmin, a.paperworkSettingsSubmit))

	mux.HandleFunc("/", a.notFound)

	var h http.Handler = mux
	if a.cfg.Demo {
		h = a.demoGuard(h)
	}
	h = a.setupGate(h)
	h = a.loadSession(h)
	h = http.NewCrossOriginProtection().Handler(h)
	h = securityHeaders(h)
	h = a.logRequests(h)
	h = a.recoverPanics(h)
	return h
}

func (a *App) healthz(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DB.PingContext(r.Context()); err != nil {
		http.Error(w, "db unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintln(w, "ok")
	fmt.Fprintln(w, "version:", version.Get().String())
}

type aboutData struct {
	Info version.Info
}

func (a *App) aboutPage(w http.ResponseWriter, r *http.Request) {
	a.render(w, r, http.StatusOK, "about", Page{Title: "About Open Rescue", Data: aboutData{version.Get()}})
}

// helpPage is the user guide, trimmed to what the reader's role can do.
func (a *App) helpPage(w http.ResponseWriter, r *http.Request) {
	a.render(w, r, http.StatusOK, "help", Page{Title: "Help", Active: "help"})
}

// PurgeSessionsLoop deletes expired sessions hourly until ctx is done.
func (a *App) PurgeSessionsLoop(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if n, err := a.store.PurgeExpiredSessions(ctx, a.now()); err != nil {
				a.log.Error("purging sessions", "err", err)
			} else if n > 0 {
				a.log.Info("purged expired sessions", "count", n)
			}
		}
	}
}
