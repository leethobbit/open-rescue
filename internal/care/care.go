// Package care holds the rules behind the Today page: when an animal is due to
// be fed, and which care-log patterns need a person's attention. Pure
// functions over plain values, so the rules are easy to test and change.
package care

import (
	"math"
	"time"
)

// Thresholds. Kept here so they are easy to find and tune.
const (
	RefusalStreakAlert = 3    // refusals in a row since the last feeding
	WeightLossPct      = 10.0 // drop vs. the heaviest weight in the window
	WeightWindowDays   = 30
	RecentIssueDays    = 7 // stuck sheds and regurgitations stay flagged this long
)

// FeedState describes where an animal is in its feeding cycle.
type FeedState string

const (
	FeedNotTracked FeedState = ""        // no interval set, or brumating
	FeedNever      FeedState = "never"   // no feeding logged since intake
	FeedOverdue    FeedState = "overdue" // past the due day
	FeedDueToday   FeedState = "due"     // due today
	FeedUpcoming   FeedState = "later"   // not due yet
)

// Feeding is the result of Due.
type Feeding struct {
	State       FeedState
	DueDate     time.Time // midnight in the rescue's time zone
	DaysOverdue int
}

func midnight(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// daysBetween counts whole days from midnight a to midnight b, negative when b
// is earlier. It rounds, so a 23- or 25-hour daylight-saving day still counts
// as one day. (Adding half a day and converting to int would not do: that
// rounds toward zero and turns -1 into 0.)
func daysBetween(a, b time.Time) int {
	return int(math.Round(b.Sub(a).Hours() / 24))
}

// Due works out feeding status by calendar day in loc. lastFed is zero when
// the animal hasn't been fed since intake. Brumating animals and those with
// no interval are not tracked.
func Due(lastFed time.Time, intervalDays int, brumating bool, now time.Time, loc *time.Location) Feeding {
	if intervalDays <= 0 || brumating {
		return Feeding{State: FeedNotTracked}
	}
	if lastFed.IsZero() {
		return Feeding{State: FeedNever}
	}
	today := midnight(now, loc)
	due := midnight(lastFed, loc).AddDate(0, 0, intervalDays)
	switch d := daysBetween(due, today); {
	case d > 0:
		return Feeding{State: FeedOverdue, DueDate: due, DaysOverdue: d}
	case d == 0:
		return Feeding{State: FeedDueToday, DueDate: due}
	default:
		return Feeding{State: FeedUpcoming, DueDate: due}
	}
}

// WeightPoint is one weighing.
type WeightPoint struct {
	At    time.Time
	Grams int
}

// WeightDrop compares the latest weighing with the heaviest one in the
// WeightWindowDays before it. It reports the drop percentage and the weights
// involved, and whether that crosses WeightLossPct. points may be in any order.
func WeightDrop(points []WeightPoint) (pct float64, from, to int, alert bool) {
	if len(points) < 2 {
		return 0, 0, 0, false
	}
	latest := points[0]
	for _, p := range points[1:] {
		if p.At.After(latest.At) {
			latest = p
		}
	}
	windowStart := latest.At.AddDate(0, 0, -WeightWindowDays)
	max := 0
	for _, p := range points {
		if p.At.Before(latest.At) && !p.At.Before(windowStart) && p.Grams > max {
			max = p.Grams
		}
	}
	if max == 0 || latest.Grams >= max {
		return 0, max, latest.Grams, false
	}
	pct = float64(max-latest.Grams) / float64(max) * 100
	return pct, max, latest.Grams, pct >= WeightLossPct
}

// MaxDoses caps a single treatment so a typo can't create thousands of doses.
const MaxDoses = 200

// DoseCount is how many doses fit in a course: every everyHours for days days.
// A course always has at least one dose.
func DoseCount(everyHours, days int) int {
	if everyHours <= 0 || days <= 0 {
		return 1
	}
	n := (days*24 + everyHours - 1) / everyHours // ceiling
	if n < 1 {
		n = 1
	}
	if n > MaxDoses {
		n = MaxDoses
	}
	return n
}

// DoseTimes lists when each dose of a course is due.
func DoseTimes(start time.Time, everyHours, total int) []time.Time {
	if total > MaxDoses {
		total = MaxDoses
	}
	out := make([]time.Time, 0, total)
	for i := 0; i < total; i++ {
		out = append(out, start.Add(time.Duration(i*everyHours)*time.Hour))
	}
	return out
}
