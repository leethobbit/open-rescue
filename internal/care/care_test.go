package care

import (
	"testing"
	"time"
)

func TestDue(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	// 9 PM in New York on Nov 15 is already Nov 16 in UTC: days must use the rescue's zone.
	now := time.Date(2026, 11, 15, 21, 0, 0, 0, ny)
	fed := func(month time.Month, day, hour int) time.Time { return time.Date(2026, month, day, hour, 0, 0, 0, ny) }

	cases := []struct {
		name      string
		lastFed   time.Time
		interval  int
		brumating bool
		want      FeedState
		overdue   int
	}{
		{"no interval", fed(11, 1, 9), 0, false, FeedNotTracked, 0},
		{"brumating", fed(10, 1, 9), 7, true, FeedNotTracked, 0},
		{"never fed", time.Time{}, 7, false, FeedNever, 0},
		{"due today", fed(11, 8, 23), 7, false, FeedDueToday, 0},
		{"fed late at night still counts that day", fed(11, 1, 23), 14, false, FeedDueToday, 0},
		{"overdue by 3", fed(11, 5, 8), 7, false, FeedOverdue, 3},
		{"not yet", fed(11, 14, 8), 7, false, FeedUpcoming, 0},
		{"across DST change", fed(10, 25, 12), 21, false, FeedDueToday, 0},
	}
	for _, c := range cases {
		got := Due(c.lastFed, c.interval, c.brumating, now, ny)
		if got.State != c.want || got.DaysOverdue != c.overdue {
			t.Errorf("%s: got %+v, want %s overdue %d", c.name, got, c.want, c.overdue)
		}
	}
}

func TestWeightDrop(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 11, d, 12, 0, 0, 0, time.UTC) }
	cases := []struct {
		name   string
		points []WeightPoint
		alert  bool
		from   int
	}{
		{"single weighing", []WeightPoint{{day(1), 1000}}, false, 0},
		{"gain", []WeightPoint{{day(1), 1000}, {day(10), 1050}}, false, 1000},
		{"small drop", []WeightPoint{{day(1), 1000}, {day(10), 950}}, false, 1000},
		{"10 percent drop", []WeightPoint{{day(10), 900}, {day(1), 1000}}, true, 1000},
		{"drop vs heaviest, not first", []WeightPoint{{day(1), 900}, {day(5), 1000}, {day(12), 880}}, true, 1000},
		{"old heavy weight outside window", []WeightPoint{{time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), 2000}, {day(1), 900}, {day(10), 880}}, false, 900},
	}
	for _, c := range cases {
		_, from, _, alert := WeightDrop(c.points)
		if alert != c.alert || from != c.from {
			t.Errorf("%s: alert=%v from=%d, want alert=%v from=%d", c.name, alert, from, c.alert, c.from)
		}
	}
}
