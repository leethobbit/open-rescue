package app

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/leethobbit/open-rescue/internal/morph"
	"github.com/leethobbit/open-rescue/internal/store"
)

var (
	sexOptions   = []Option{{"unknown", "Unknown"}, {"female", "Female"}, {"male", "Male"}}
	stageOptions = []Option{{"adult", "Adult"}, {"juvenile", "Young (hatchling, juvenile, kitten, puppy)"}}
	intakeTypes  = []Option{
		{"owner_surrender", "Owner surrender"}, {"stray", "Stray or found"}, {"transfer_in", "Transfer from another rescue"},
		{"seized", "Seized or confiscated"}, {"born_in_care", "Born in our care"}, {"returned", "Returned after adoption"},
		{"other", "Other"},
	}
	conditionOptions = []Option{
		{"unknown", "Not assessed yet"}, {"healthy", "Healthy"}, {"underweight", "Underweight"},
		{"sick", "Sick"}, {"injured", "Injured"},
	}
	statusLabels = map[string]string{
		"quarantine": "Quarantine", "medical_hold": "Medical hold", "available": "Available",
		"adoption_pending": "Adoption pending", "not_available": "Not available", "ambassador": "Ambassador",
		"adopted": "Adopted", "transferred_out": "Transferred out", "returned_to_owner": "Returned to owner",
		"released": "Released", "died": "Died", "euthanized": "Euthanized",
	}
	// statusTone maps a status to a badge style.
	statusTone = map[string]string{
		"quarantine": "warn", "medical_hold": "danger", "available": "ok", "adoption_pending": "info",
		"not_available": "", "ambassador": "info",
	}
	shedLabels = map[string]string{"complete": "Complete shed", "stuck": "Stuck shed", "partial": "Partial shed"}
	logLabels  = map[string]string{
		"fed": "Fed", "refused": "Refused food", "regurgitated": "Regurgitated", "shed": "Shed",
		"weight": "Weighed", "cleaned": "Cleaned", "note": "Note",
	}
	animalGroups = []Option{
		{"in_care", "In our care"}, {"available", "Available"}, {"medical", "Quarantine & medical"},
		{"left", "Left the rescue"}, {"all", "All"},
	}
)

func statusOptions(list []string) []Option {
	out := make([]Option, 0, len(list))
	for _, s := range list {
		out = append(out, Option{s, statusLabels[s]})
	}
	return out
}

func isLeftStatus(s string) bool {
	for _, l := range store.LeftStatuses {
		if l == s {
			return true
		}
	}
	return false
}

func validStatus(s string) bool { return statusLabels[s] != "" }

// morphName builds the variant display name from loaded traits.
func morphName(variantKind string, traits []store.AnimalTrait) string {
	mt := make([]morph.Trait, 0, len(traits))
	for _, t := range traits {
		mt = append(mt, morph.Trait{Kind: t.Kind, Name: t.Name, Inheritance: t.Inheritance, Zygosity: t.Zygosity, Pct: t.Pct})
	}
	return morph.Name(variantKind, mt)
}

// orgLocation returns the rescue's time zone, falling back to UTC.
func orgLocation(o store.Org) *time.Location {
	loc, err := time.LoadLocation(o.TimeZone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// todayIn returns today's date (YYYY-MM-DD) in the rescue's time zone.
func todayIn(now time.Time, o store.Org) string { return now.In(orgLocation(o)).Format("2006-01-02") }

// ago renders a stored UTC timestamp as "today", "yesterday", "5 days ago"...
func ago(stored string, now time.Time, tz string) string {
	t, err := store.ParseTime(stored)
	if err != nil || t.IsZero() {
		return ""
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	d0 := t.In(loc)
	n0 := now.In(loc)
	day := func(x time.Time) time.Time { return time.Date(x.Year(), x.Month(), x.Day(), 0, 0, 0, 0, loc) }
	days := int(math.Round(day(n0).Sub(day(d0)).Hours() / 24)) // a clock-change day is 23 or 25 hours
	switch {
	case days < 0:
		return d0.Format("Jan 2")
	case days == 0:
		return "today, " + d0.Format("3:04 PM")
	case days == 1:
		return "yesterday"
	case days < 60:
		return fmt.Sprintf("%d days ago", days)
	}
	return d0.Format("Jan 2, 2006")
}

// ageText describes age from a birth date: "about 3 years", "7 months".
func ageText(birth string, estimated bool, now time.Time) string {
	b, err := time.Parse("2006-01-02", birth)
	if err != nil {
		return ""
	}
	months := (now.Year()-b.Year())*12 + int(now.Month()) - int(b.Month())
	if now.Day() < b.Day() {
		months--
	}
	var s string
	switch {
	case months < 0:
		return ""
	case months < 1:
		s = "under a month"
	case months < 24:
		s = fmt.Sprintf("%d month%s", months, plural(months))
	default:
		y := months / 12
		s = fmt.Sprintf("%d year%s", y, plural(y))
	}
	if estimated {
		return "about " + s
	}
	return s
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func parseDate(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", true
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil || t.Year() < 1900 {
		return "", false
	}
	return t.Format("2006-01-02"), true
}

func atoi64(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

// feedInterval is the animal's days between feedings: override, else the
// species value for its life stage (adult falls back to juvenile and vice versa).
func feedInterval(a store.Animal, sp store.Species) int {
	if a.FeedOverride != nil {
		return *a.FeedOverride
	}
	if a.LifeStage == "juvenile" && sp.FeedJuvDays > 0 {
		return sp.FeedJuvDays
	}
	if sp.FeedAdultDays > 0 {
		return sp.FeedAdultDays
	}
	return sp.FeedJuvDays
}

// suggestedFee is the species base fee plus add-ons for visual genes,
// localities and breeds. Nil when nothing is set.
func suggestedFee(sp store.Species, traits []store.AnimalTrait, addons map[int64]int64) *int64 {
	if sp.BaseFeeCents == nil && len(addons) == 0 {
		return nil
	}
	var total int64
	if sp.BaseFeeCents != nil {
		total = *sp.BaseFeeCents
	}
	any := sp.BaseFeeCents != nil
	for _, t := range traits {
		if t.Zygosity == "het" || t.Zygosity == "possible_het" {
			continue
		}
		if v, ok := addons[t.TraitID]; ok {
			total += v
			any = true
		}
	}
	if !any {
		return nil
	}
	return &total
}
