package app

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leethobbit/open-rescue/internal/auth"
	"github.com/leethobbit/open-rescue/internal/backup"
	"github.com/leethobbit/open-rescue/internal/db"
	"github.com/leethobbit/open-rescue/internal/library"
	"github.com/leethobbit/open-rescue/internal/store"
)

const testSetupCode = "ABCD-EFGH"

type harness struct {
	t   *testing.T
	srv *httptest.Server
	app *App
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, nil)
}

// newHarnessWith lets a test prepare the store and config before the app
// starts (demo mode needs its data in place first).
func newHarnessWith(t *testing.T, prepare func(st *store.Store, cfg *Config)) *harness {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(ctx, d); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dataDir := t.TempDir()
	st := store.New(d)
	lib, hash, err := library.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SyncLibrary(ctx, lib, hash, time.Now()); err != nil {
		t.Fatal(err)
	}
	cfg := Config{SetupCode: testSetupCode, DataDir: dataDir,
		Backups: &backup.Manager{DB: d, Dir: filepath.Join(dataDir, "backups"), FilesDir: filepath.Join(dataDir, "files"),
			Keep: 14, Log: log, Now: time.Now}}
	if prepare != nil {
		prepare(st, &cfg)
	}
	a, err := New(ctx, st, auth.Hasher{Iterations: 1000}, log, cfg, lib)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(srv.Close)
	return &harness{t: t, srv: srv, app: a}
}

// client returns a browser-like client: cookie jar, no automatic redirects.
func (h *harness) client() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

type resp struct {
	status   int
	location string
	body     string
}

func (h *harness) do(c *http.Client, method, path string, form url.Values) resp {
	h.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, h.srv.URL+path, body)
	if err != nil {
		h.t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := c.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{status: res.StatusCode, location: res.Header.Get("Location"), body: string(b)}
}

func (h *harness) get(c *http.Client, path string) resp { return h.do(c, http.MethodGet, path, nil) }
func (h *harness) post(c *http.Client, path string, form url.Values) resp {
	return h.do(c, http.MethodPost, path, form)
}

func expect(t *testing.T, r resp, status int, location string) {
	t.Helper()
	if r.status != status {
		t.Fatalf("status = %d, want %d (location %q)\nbody: %.400s", r.status, status, r.location, r.body)
	}
	if location != "" && r.location != location {
		t.Fatalf("location = %q, want %q", r.location, location)
	}
}

// setupRescue runs the wizard and returns the logged-in admin client.
func (h *harness) setupRescue() *http.Client {
	h.t.Helper()
	c := h.client()
	expect(h.t, h.post(c, "/setup", url.Values{
		"setup_code": {"abcd efgh"}, "display_name": {"Dana Admin"}, "email": {"Dana@Example.org"},
		"password": {"turtles all the way"}, "password_confirm": {"turtles all the way"},
	}), http.StatusSeeOther, "/setup/rescue")
	expect(h.t, h.post(c, "/setup/rescue", url.Values{
		"org_name": {"Scales & Tails Rescue"}, "timezone": {"America/New_York"}, "units": {"us"}, "currency": {"USD"},
	}), http.StatusSeeOther, "/setup/species")
	return c
}

var linkRe = regexp.MustCompile(`/invite/[A-Za-z0-9_-]{20,}`)

func TestFreshInstallRedirectsToSetup(t *testing.T) {
	h := newHarness(t)
	c := h.client()
	expect(t, h.get(c, "/"), http.StatusSeeOther, "/setup")
	expect(t, h.get(c, "/settings"), http.StatusSeeOther, "/setup")
	expect(t, h.get(c, "/healthz"), http.StatusOK, "")
	r := h.get(c, "/setup")
	expect(t, r, http.StatusOK, "")
	if !strings.Contains(r.body, "Setup code") {
		t.Error("setup page missing setup code field")
	}
}

func TestSetupRejectsWrongCode(t *testing.T) {
	h := newHarness(t)
	c := h.client()
	r := h.post(c, "/setup", url.Values{
		"setup_code": {"WRONG-CODE"}, "display_name": {"Mallory"}, "email": {"m@example.org"},
		"password": {"password123"}, "password_confirm": {"password123"},
	})
	expect(t, r, http.StatusUnprocessableEntity, "")
	if n, _ := h.app.store.CountUsers(context.Background()); n != 0 {
		t.Fatalf("user created with wrong setup code")
	}
}

func TestSetupFlowAndLock(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()

	r := h.get(admin, "/")
	expect(t, r, http.StatusOK, "")
	for _, want := range []string{"Scales &amp; Tails Rescue", "Dana", "Getting started"} {
		if !strings.Contains(r.body, want) {
			t.Errorf("today page missing %q", want)
		}
	}

	// Setup can't be re-run once finished, even with the right code.
	stranger := h.client()
	expect(t, h.get(stranger, "/setup"), http.StatusSeeOther, "/")
	expect(t, h.post(stranger, "/setup", url.Values{
		"setup_code": {testSetupCode}, "display_name": {"Mallory"}, "email": {"m@example.org"},
		"password": {"password123"}, "password_confirm": {"password123"},
	}), http.StatusSeeOther, "/")
	if n, _ := h.app.store.CountUsers(context.Background()); n != 1 {
		t.Fatalf("users = %d after second setup attempt, want 1", n)
	}
}

func TestLoginLogout(t *testing.T) {
	h := newHarness(t)
	h.setupRescue()
	c := h.client()

	expect(t, h.get(c, "/"), http.StatusSeeOther, "/login")
	expect(t, h.post(c, "/login", url.Values{"email": {"dana@example.org"}, "password": {"nope nope nope"}}),
		http.StatusUnauthorized, "")
	expect(t, h.post(c, "/login", url.Values{"email": {"DANA@example.org "}, "password": {"turtles all the way"},
		"next": {"/settings"}}), http.StatusSeeOther, "/settings")
	expect(t, h.get(c, "/settings"), http.StatusOK, "")

	// Open-redirect attempts collapse to "/".
	c2 := h.client()
	expect(t, h.post(c2, "/login", url.Values{"email": {"dana@example.org"}, "password": {"turtles all the way"},
		"next": {"//evil.example"}}), http.StatusSeeOther, "/")

	expect(t, h.post(c, "/logout", url.Values{}), http.StatusSeeOther, "/login")
	expect(t, h.get(c, "/"), http.StatusSeeOther, "/login")
}

func TestInviteVolunteerAndRoleGuard(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()

	r := h.post(admin, "/settings/team/invite", url.Values{"email": {"vic@example.org"}, "role": {"volunteer"}})
	expect(t, r, http.StatusOK, "")
	link := linkRe.FindString(r.body)
	if link == "" {
		t.Fatalf("no invite link in response")
	}

	vol := h.client()
	expect(t, h.get(vol, link), http.StatusOK, "")
	expect(t, h.post(vol, link, url.Values{"display_name": {"Vic"}, "password": {"short"}, "password_confirm": {"short"}}),
		http.StatusUnprocessableEntity, "")
	expect(t, h.post(vol, link, url.Values{"display_name": {"Vic Volunteer"},
		"password": {"geckos are great"}, "password_confirm": {"geckos are great"}}), http.StatusSeeOther, "/")

	expect(t, h.get(vol, "/"), http.StatusOK, "")
	expect(t, h.get(vol, "/settings"), http.StatusForbidden, "")
	expect(t, h.post(vol, "/settings/team/invite", url.Values{"email": {"x@example.org"}, "role": {"admin"}}),
		http.StatusForbidden, "")

	// The link is single-use.
	expect(t, h.get(h.client(), link), http.StatusNotFound, "")
}

func TestCannotRemoveLastAdmin(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	u, err := h.app.store.UserByEmail(context.Background(), "dana@example.org")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, h.post(admin, "/settings/team/"+itoa(u.ID), url.Values{"role": {"volunteer"}, "active": {"1"}}),
		http.StatusSeeOther, "/settings/team")
	u, _ = h.app.store.UserByEmail(context.Background(), "dana@example.org")
	if u.Role != store.RoleAdmin || !u.Active {
		t.Fatalf("last admin was demoted: role=%s active=%v", u.Role, u.Active)
	}
}

func TestPasswordResetLink(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	r := h.post(admin, "/settings/team/invite", url.Values{"email": {"sam@example.org"}, "role": {"staff"}})
	staff := h.client()
	link := linkRe.FindString(r.body)
	expect(t, h.post(staff, link, url.Values{"display_name": {"Sam"},
		"password": {"first password"}, "password_confirm": {"first password"}}), http.StatusSeeOther, "/")

	sam, _ := h.app.store.UserByEmail(context.Background(), "sam@example.org")
	r = h.post(admin, "/settings/team/"+itoa(sam.ID)+"/reset", url.Values{})
	expect(t, r, http.StatusOK, "")
	reset := linkRe.FindString(r.body)
	expect(t, h.post(h.client(), reset, url.Values{"password": {"second password"},
		"password_confirm": {"second password"}}), http.StatusSeeOther, "/")

	// The old browser session was signed out by the reset.
	expect(t, h.get(staff, "/"), http.StatusSeeOther, "/login")
	expect(t, h.post(h.client(), "/login", url.Values{"email": {"sam@example.org"}, "password": {"second password"}}),
		http.StatusSeeOther, "/")
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
