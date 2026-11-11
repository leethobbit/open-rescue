package app

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/leethobbit/open-rescue/internal/store"
)

func TestBackupsPageDownloadsAndRoles(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()

	r := h.get(admin, "/settings/backups")
	expect(t, r, http.StatusOK, "")
	if !strings.Contains(r.body, "No backups yet") {
		t.Error("expected the no-backups state")
	}
	expect(t, h.post(admin, "/settings/backups", url.Values{}), http.StatusSeeOther, "/settings/backups")
	r = h.get(admin, "/settings/backups")
	name := regexp.MustCompile(`openrescue-\d{8}-\d{6}\.db`).FindString(r.body)
	if name == "" {
		t.Fatal("backup not listed")
	}

	get := func(path string) (*http.Response, []byte) {
		res, err := admin.Get(h.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, b
	}
	res, body := get("/settings/backups/download/" + name)
	if res.StatusCode != http.StatusOK || !bytes.HasPrefix(body, []byte("SQLite format 3")) {
		t.Errorf("download: %d, starts %q", res.StatusCode, body[:min(16, len(body))])
	}
	if res, _ := get("/settings/backups/download/..%2Fopenrescue.db"); res.StatusCode != http.StatusNotFound {
		t.Errorf("traversal attempt = %d, want 404", res.StatusCode)
	}

	res, body = get("/settings/backups/export")
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil || res.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("export is not a zip: %v", err)
	}
	if len(zr.File) < 2 || zr.File[0].Name != "openrescue.db" {
		t.Error("export should start with the database")
	}

	vol := h.inviteAs(admin, "vol@example.org", store.RoleVolunteer)
	expect(t, h.get(vol, "/settings/backups/export"), http.StatusForbidden, "")
	expect(t, h.get(vol, "/settings/backups/download/"+name), http.StatusForbidden, "")
}
