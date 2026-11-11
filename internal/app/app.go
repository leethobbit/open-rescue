// Package app wires HTTP routes, middleware and page handlers.
package app

import (
	"context"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/leethobbit/open-rescue/internal/auth"
	"github.com/leethobbit/open-rescue/internal/store"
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
}

// New builds the app, parses templates and reads the setup state.
func New(ctx context.Context, st *store.Store, hasher auth.Hasher, log *slog.Logger, cfg Config) (*App, error) {
	static, err := fs.Sub(web.FS, "static")
	if err != nil {
		return nil, fmt.Errorf("static fs: %w", err)
	}
	pages, err := parsePages(web.FS)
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

	mux.HandleFunc("/", a.notFound)

	var h http.Handler = mux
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
