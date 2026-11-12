package calendar

import (
	"strings"
	"testing"
	"time"
)

func TestOccurrencesEverySaturday(t *testing.T) {
	sat := Weekdays(0).With(time.Saturday)
	got, err := Occurrences("2026-11-11", "2026-12-05", sat)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"2026-11-14", "2026-11-21", "2026-11-28", "2026-12-05"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestOccurrencesErrors(t *testing.T) {
	sat := Weekdays(0).With(time.Saturday)
	cases := []struct {
		start, until string
		days         Weekdays
		want         string
	}{
		{"2026-11-11", "2026-12-05", 0, "at least one day"},
		{"2026-12-05", "2026-11-11", sat, "on or after"},
		{"2026-11-11", "2028-01-01", sat, "up to a year"},
		{"2026-11-09", "2026-11-11", sat, "none of the chosen days"},
		{"2026-01-01", "2026-12-31", AllDays, "most is 200"},
		{"nope", "2026-12-31", sat, "start date"},
	}
	for _, c := range cases {
		if _, err := Occurrences(c.start, c.until, c.days); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Occurrences(%s, %s, %b) = %v, want error containing %q", c.start, c.until, c.days, err, c.want)
		}
	}
}

func TestAtKeepsWallClockAcrossDST(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tzdata")
	}
	// US clocks fall back on 2026-11-01.
	before, _ := At("2026-10-31", "10:00", ny)
	after, _ := At("2026-11-07", "10:00", ny)
	if Clock(before, ny) != "10:00" || Clock(after, ny) != "10:00" {
		t.Errorf("clock drifted: %s / %s", Clock(before, ny), Clock(after, ny))
	}
	if before.UTC().Hour() == after.UTC().Hour() {
		t.Error("UTC hour should differ across the DST change")
	}
}

func TestWeekStartAndMonthGrid(t *testing.T) {
	cases := map[string]string{"2026-11-11": "2026-11-09", "2026-11-09": "2026-11-09", "2026-11-15": "2026-11-09"}
	for in, want := range cases {
		if got, _ := WeekStart(in); got != want {
			t.Errorf("WeekStart(%s) = %s, want %s", in, got, want)
		}
	}
	weeks, first, err := MonthGrid("2026-11-20")
	if err != nil {
		t.Fatal(err)
	}
	// November 2026 starts on a Sunday, so the grid starts Monday Oct 26 and ends Sunday Dec 6.
	if first != "2026-11-01" || weeks[0][0] != "2026-10-26" || weeks[len(weeks)-1][6] != "2026-12-06" || len(weeks) != 6 {
		t.Errorf("grid = %d weeks %s..%s, first %s", len(weeks), weeks[0][0], weeks[len(weeks)-1][6], first)
	}
}

func TestWeekdaysLabel(t *testing.T) {
	mwf := Weekdays(0).With(time.Monday).With(time.Wednesday).With(time.Friday)
	cases := map[Weekdays]string{
		Weekdays(0).With(time.Saturday): "every Saturday",
		mwf:                             "Mon, Wed and Fri",
		WorkWeek:                        "every weekday",
		AllDays:                         "every day",
	}
	for w, want := range cases {
		if got := w.Label(); got != want {
			t.Errorf("Label(%b) = %q, want %q", w, got, want)
		}
	}
}
