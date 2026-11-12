package app

import (
	"context"
	"encoding/csv"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leethobbit/open-rescue/internal/demo"
	"github.com/leethobbit/open-rescue/internal/store"
)

// The M9 exit check: every report renders against demo data, with a chart
// and a CSV download for each section.
func TestReportsRenderAgainstDemoData(t *testing.T) {
	h := newHarness(t)
	admin := h.setupRescue()
	ctx := context.Background()
	if err := demo.Seed(ctx, h.app.store, time.Now(), 1); err != nil {
		t.Fatal(err)
	}
	expect(t, h.get(admin, "/reports"), http.StatusSeeOther, "/reports/animals")

	sectionIDs := map[string][]string{
		"animals":    {"intakes", "outcomes", "in-care", "length-of-stay"},
		"adoptions":  {"adoptions"},
		"donations":  {"donations", "top-donors", "lapsed-donors"},
		"expenses":   {"by-category", "per-animal"},
		"volunteers": {"hours-by-month", "hours-by-person"},
	}
	for page, ids := range sectionIDs {
		for _, q := range []string{"", "?range=year", "?range=lastyear", "?range=3y", "?from=2020-01-01&to=2020-01-31"} {
			r := h.get(admin, "/reports/"+page+q)
			expect(t, r, http.StatusOK, "")
			if q == "" && !strings.Contains(r.body, `<svg class="chart`) && !strings.Contains(r.body, `class="hbars"`) {
				t.Errorf("%s: no chart", page)
			}
			if strings.Contains(r.body, "style=") {
				t.Errorf("%s: inline style breaks the CSP", page)
			}
		}
		for _, sid := range ids {
			res, err := admin.Get(h.srv.URL + "/reports/" + page + "/csv/" + sid)
			if err != nil || res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/csv") {
				t.Fatalf("%s/%s csv: %v %v", page, sid, res.StatusCode, err)
			}
			rows, err := csv.NewReader(res.Body).ReadAll()
			res.Body.Close()
			if err != nil || len(rows) < 2 {
				t.Errorf("%s/%s csv has %d rows (%v)", page, sid, len(rows), err)
			}
		}
	}
	expect(t, h.get(admin, "/reports/nope"), http.StatusNotFound, "")
	expect(t, h.get(admin, "/reports/animals/csv/nope"), http.StatusNotFound, "")

	// The donations CSV adds up to the ledger.
	org, _ := h.app.store.Org(ctx)
	today := todayIn(time.Now(), org)
	res, _ := admin.Get(h.srv.URL + "/reports/donations/csv/donations?range=3y")
	rows, _ := csv.NewReader(res.Body).ReadAll()
	res.Body.Close()
	var sum float64
	for _, row := range rows[1:] {
		v, _ := strconv.ParseFloat(row[3], 64)
		sum += v
	}
	rg, _ := reportRange(map[string][]string{"range": {"3y"}}, today)
	entries, _ := h.app.store.LedgerBetween(ctx, rg.From, rg.To)
	var want int64
	for _, e := range entries {
		if e.Kind == "donation" {
			want += e.AmountCents
		}
	}
	if int64(sum*100+0.5) != want {
		t.Errorf("donations CSV totals %.2f, ledger has %d cents", sum, want)
	}

	// Admin only, and in the sidebar rather than the phone tab bar.
	staff := h.inviteAs(admin, "staff@example.org", store.RoleStaff)
	expect(t, h.get(staff, "/reports/animals"), http.StatusForbidden, "")
	home := h.get(admin, "/").body
	tabbar := home[strings.Index(home, `class="tabbar"`):]
	if strings.Contains(tabbar, `href="/reports"`) || !strings.Contains(home, `aria-label="Reports"`) {
		t.Error("Reports should be in the sidebar and top bar, not the tab bar")
	}
}

func TestReportRangeParsing(t *testing.T) {
	cases := []struct {
		q          string
		from, to   string
		wantPreset string
	}{
		{"", "2025-12-01", "2026-11-11", "12m"},
		{"range=year", "2026-01-01", "2026-11-11", "year"},
		{"range=lastyear", "2025-01-01", "2025-12-31", "lastyear"},
		{"range=3y", "2023-12-01", "2026-11-11", "3y"},
		{"from=2026-03-01&to=2026-03-31", "2026-03-01", "2026-03-31", ""},
		{"from=2026-03-31&to=2026-03-01", "2025-12-01", "2026-11-11", "12m"}, // backwards: default
		{"from=1990-01-01&to=2026-03-01", "2025-12-01", "2026-11-11", "12m"}, // too long: default
	}
	for _, c := range cases {
		q, _ := url.ParseQuery(c.q)
		rg, preset := reportRange(q, "2026-11-11")
		if rg.From != c.from || rg.To != c.to || preset != c.wantPreset {
			t.Errorf("%q → %+v %q, want %s..%s %q", c.q, rg, preset, c.from, c.to, c.wantPreset)
		}
	}
}
