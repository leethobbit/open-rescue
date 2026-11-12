// Package calendar holds the date rules behind the Calendar: weekly repeats,
// week and month layouts, and wall-clock times in the rescue's time zone.
// Dates are YYYY-MM-DD strings and are walked in UTC, so daylight-saving
// changes never skip or double a day. A 10:00 shift stays at 10:00 local time
// on both sides of a clock change, because each occurrence's time is built
// from its own date.
package calendar

import (
	"fmt"
	"strings"
	"time"
)

const (
	DateFormat = "2006-01-02"
	// MaxOccurrences caps how many items one weekly repeat may create.
	MaxOccurrences = 200
	// MaxSeriesDays caps how far ahead a weekly repeat may run.
	MaxSeriesDays = 366
)

// Weekdays is a set of days: bit 0 = Sunday ... bit 6 = Saturday (time.Weekday order).
type Weekdays uint8

const (
	AllDays  Weekdays = 0x7f
	WorkWeek Weekdays = 0x3e // Monday to Friday
	Weekend  Weekdays = 0x41 // Saturday and Sunday
)

func (w Weekdays) Has(d time.Weekday) bool { return w&(1<<uint(d)) != 0 }
func (w Weekdays) With(d time.Weekday) Weekdays {
	return w | (1 << uint(d))
}

// MondayFirst lists the days in the order the calendar shows them.
var MondayFirst = []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday, time.Sunday}

// Label describes the set in plain words: "every Saturday", "Mon, Wed and Fri".
func (w Weekdays) Label() string {
	switch w {
	case 0:
		return ""
	case AllDays:
		return "every day"
	case WorkWeek:
		return "every weekday"
	case Weekend:
		return "every weekend day"
	}
	var names []string
	for _, d := range MondayFirst {
		if w.Has(d) {
			names = append(names, d.String())
		}
	}
	if len(names) == 1 {
		return "every " + names[0]
	}
	for i, n := range names {
		names[i] = n[:3]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// ParseDate checks a YYYY-MM-DD date.
func ParseDate(s string) (time.Time, error) { return time.Parse(DateFormat, s) }

// Occurrences lists every date from start to until (inclusive) that falls on
// one of days. It returns an error when the repeat is empty, runs backwards,
// is too long, or would create too many items.
func Occurrences(start, until string, days Weekdays) ([]string, error) {
	from, err := ParseDate(start)
	if err != nil {
		return nil, fmt.Errorf("start date: %w", err)
	}
	to, err := ParseDate(until)
	if err != nil {
		return nil, fmt.Errorf("end date: %w", err)
	}
	switch {
	case days&AllDays == 0:
		return nil, fmt.Errorf("pick at least one day to repeat on")
	case to.Before(from):
		return nil, fmt.Errorf("the repeat has to end on or after the first date")
	case to.Sub(from) > MaxSeriesDays*24*time.Hour:
		return nil, fmt.Errorf("a repeat can run for up to a year; add another one after that")
	}
	var out []string
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		if days.Has(d.Weekday()) {
			out = append(out, d.Format(DateFormat))
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("none of the chosen days fall between those dates")
	}
	if len(out) > MaxOccurrences {
		return nil, fmt.Errorf("that repeat would create %d items; the most is %d", len(out), MaxOccurrences)
	}
	return out, nil
}

// At combines a date and a wall-clock time ("HH:MM", 24-hour) in loc.
func At(date, clock string, loc *time.Location) (time.Time, error) {
	t, err := time.ParseInLocation(DateFormat+" 15:04", date+" "+clock, loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("date or time: %w", err)
	}
	return t, nil
}

// Clock is the wall-clock "HH:MM" of t in loc, for form fields.
func Clock(t time.Time, loc *time.Location) string { return t.In(loc).Format("15:04") }

// Date is the YYYY-MM-DD date of t in loc.
func Date(t time.Time, loc *time.Location) string { return t.In(loc).Format(DateFormat) }

// Midnight is the start of date in loc.
func Midnight(date string, loc *time.Location) (time.Time, error) {
	return time.ParseInLocation(DateFormat, date, loc)
}

// WeekStart returns the Monday on or before date.
func WeekStart(date string) (string, error) {
	d, err := ParseDate(date)
	if err != nil {
		return "", err
	}
	back := (int(d.Weekday()) + 6) % 7 // Monday = 0
	return d.AddDate(0, 0, -back).Format(DateFormat), nil
}

// AddDays shifts a YYYY-MM-DD date.
func AddDays(date string, n int) string {
	d, err := ParseDate(date)
	if err != nil {
		return date
	}
	return d.AddDate(0, 0, n).Format(DateFormat)
}

// MonthGrid returns the Monday-first weeks that cover the month containing
// date, each a row of seven YYYY-MM-DD dates (spilling into the neighbouring
// months), plus the month's first day.
func MonthGrid(date string) ([][]string, string, error) {
	d, err := ParseDate(date)
	if err != nil {
		return nil, "", err
	}
	first := time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.UTC)
	start, _ := WeekStart(first.Format(DateFormat))
	next := first.AddDate(0, 1, 0)
	var weeks [][]string
	for day, _ := ParseDate(start); day.Before(next); {
		row := make([]string, 7)
		for i := range row {
			row[i] = day.Format(DateFormat)
			day = day.AddDate(0, 0, 1)
		}
		weeks = append(weeks, row)
	}
	return weeks, first.Format(DateFormat), nil
}
