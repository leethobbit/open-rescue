package app

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/leethobbit/open-rescue/internal/demo"
	"github.com/leethobbit/open-rescue/internal/store"
)

func newDemoHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, func(st *store.Store, cfg *Config) {
		ids, err := demo.Start(context.Background(), st, filepath.Join(cfg.DataDir, "files"), time.Now(), 5, "no-password")
		if err != nil {
			t.Fatal(err)
		}
		cfg.SetupCode, cfg.Demo, cfg.DemoUsers = "", true, ids
	})
}

func TestDemoModeSignInByRole(t *testing.T) {
	h := newDemoHarness(t)
	c := h.client()
	expect(t, h.get(c, "/"), http.StatusSeeOther, "/login")
	login := h.get(c, "/login").body
	if !strings.Contains(login, "Try Open Rescue") || strings.Count(login, `action="/demo/login"`) != 3 ||
		strings.Contains(login, `type="password"`) {
		t.Fatalf("demo sign-in page should offer one button per role and no password:\n%.600s", login)
	}

	expect(t, h.post(c, "/demo/login", url.Values{"role": {"volunteer"}}), http.StatusSeeOther, "/")
	home := h.get(c, "/")
	expect(t, home, http.StatusOK, "")
	if !strings.Contains(home.body, "demo-banner") || !strings.Contains(home.body, "Wednesday feeding") &&
		!strings.Contains(home.body, "Saturday cleaning") {
		t.Errorf("volunteer home should show the demo banner and their shifts")
	}
	expect(t, h.get(c, "/money"), http.StatusForbidden, "")

	// Switching roles replaces the session.
	expect(t, h.post(c, "/demo/login", url.Values{"role": {"admin"}}), http.StatusSeeOther, "/")
	expect(t, h.get(c, "/reports/animals"), http.StatusOK, "")

	// Demo animals show their species photo, and the photos are credited.
	list := h.get(c, "/animals").body
	m := regexp.MustCompile(`src="(/files/\d+)\?size=thumb"`).FindStringSubmatch(list)
	if m == nil {
		t.Fatal("demo animals should have photos on the Animals list")
	}
	// Photos revalidate by ETag rather than being cached by URL: file IDs get
	// reused (every demo start, a deleted last photo, a restored backup).
	res, err := c.Get(h.srv.URL + m[1] + "?size=thumb")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	etag, cc := res.Header.Get("ETag"), res.Header.Get("Cache-Control")
	if res.StatusCode != http.StatusOK || etag == "" || strings.Contains(cc, "immutable") || !strings.Contains(cc, "no-cache") {
		t.Fatalf("thumb: status %d, ETag %q, Cache-Control %q", res.StatusCode, etag, cc)
	}
	req, _ := http.NewRequest(http.MethodGet, h.srv.URL+m[1]+"?size=thumb", nil)
	req.Header.Set("If-None-Match", etag)
	if res, err = c.Do(req); err != nil || res.StatusCode != http.StatusNotModified {
		t.Fatalf("revalidating an unchanged photo should give 304, got %v %v", res.StatusCode, err)
	}
	res.Body.Close()
	res2, _ := c.Get(h.srv.URL + m[1])
	res2.Body.Close()
	if res2.Header.Get("ETag") == etag {
		t.Error("the full-size photo and its thumbnail need different ETags")
	}
	credits := h.get(h.client(), "/demo/photo-credits")
	expect(t, credits, http.StatusOK, "")
	if !strings.Contains(credits.body, "commons.wikimedia.org") || !strings.Contains(login, "/demo/photo-credits") {
		t.Error("photo credits should be served and linked from the demo sign-in page")
	}
	expect(t, h.post(c, "/demo/login", url.Values{"role": {"owner"}}), http.StatusSeeOther, "/login")

	// Off in the demo: invites, account changes, backups, uploads.
	for _, p := range []string{"/settings/team/invite", "/account", "/settings/backups"} {
		r := h.post(c, p, url.Values{"email": {"x@example.org"}, "role": {"staff"}})
		if r.status != http.StatusForbidden || !strings.Contains(r.body, "switched off in the demo") {
			t.Errorf("POST %s = %d, want the demo refusal", p, r.status)
		}
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("photo", "snake.jpg")
	fw.Write([]byte("not really a jpeg"))
	mw.Close()
	req, _ = http.NewRequest(http.MethodPost, h.srv.URL+"/animals/1/photos", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	res, err = c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("photo upload in the demo = %d, want 403", res.StatusCode)
	}
}

func TestDemoGuardLetsFilelessMultipartThrough(t *testing.T) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("done", "1")
	mw.CreateFormFile("file", "") // an empty file input, as browsers send it
	mw.Close()
	r := httptest.NewRequest(http.MethodPost, "/people/1/checklist/2", &buf)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	if demoBlocked(httptest.NewRecorder(), r) {
		t.Error("ticking an onboarding item without a file should work in the demo")
	}
	if r.FormValue("done") != "1" {
		t.Error("the parsed form should still reach the handler")
	}
}

func TestDemoLoginIsOffOutsideDemoMode(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	expect(t, h.post(admin, "/demo/login", url.Values{"role": {"admin"}}), http.StatusNotFound, "")
	if strings.Contains(h.get(admin, "/").body, "demo-banner") {
		t.Error("no demo banner on a real rescue")
	}
}
