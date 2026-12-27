package app

import (
	"testing"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
)

// Clock changes make one day 23 or 25 hours long; "10 days ago" must still say 10.
func TestAgoAcrossClockChanges(t *testing.T) {
	const tz = "America/New_York"
	ny, err := time.LoadLocation(tz)
	if err != nil {
		t.Fatal(err)
	}
	for _, now := range []time.Time{
		time.Date(2026, 3, 9, 9, 0, 0, 0, ny),  // clocks went forward on Mar 8
		time.Date(2026, 11, 2, 9, 0, 0, 0, ny), // clocks went back on Nov 1
		time.Date(2026, 7, 15, 9, 0, 0, 0, ny), // no change nearby
	} {
		for _, c := range []struct {
			days int
			want string
		}{{0, "today, 8:30 AM"}, {1, "yesterday"}, {2, "2 days ago"}, {10, "10 days ago"}, {59, "59 days ago"}} {
			at := time.Date(now.Year(), now.Month(), now.Day()-c.days, 8, 30, 0, 0, ny)
			if got := ago(store.FormatTime(at), now, tz); got != c.want {
				t.Errorf("on %s, %d days before: got %q, want %q", now.Format("Jan 2"), c.days, got, c.want)
			}
		}
	}
}
