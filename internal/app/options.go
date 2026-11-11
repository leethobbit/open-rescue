package app

// Option is a value/label pair for <select> elements.
type Option struct {
	Value, Label string
}

// timeZones is a short, friendly list. Rescues outside it pick "Other" and
// type an IANA name, which is validated with time.LoadLocation.
var timeZones = []Option{
	{"America/New_York", "Eastern Time (US & Canada)"},
	{"America/Chicago", "Central Time (US & Canada)"},
	{"America/Denver", "Mountain Time (US & Canada)"},
	{"America/Phoenix", "Arizona"},
	{"America/Los_Angeles", "Pacific Time (US & Canada)"},
	{"America/Anchorage", "Alaska"},
	{"Pacific/Honolulu", "Hawaii"},
	{"America/Halifax", "Atlantic Time (Canada)"},
	{"America/St_Johns", "Newfoundland"},
	{"Europe/London", "London, Dublin, Lisbon"},
	{"Europe/Berlin", "Central Europe"},
	{"Australia/Sydney", "Sydney, Melbourne"},
	{"Australia/Brisbane", "Brisbane"},
	{"Australia/Perth", "Perth"},
	{"Pacific/Auckland", "New Zealand"},
	{"UTC", "UTC"},
}

var unitSystems = []Option{
	{"us", "US: pounds/ounces, inches, °F"},
	{"metric", "Metric: grams/kilograms, centimeters, °C"},
}

var currencies = []Option{
	{"USD", "US dollar ($)"},
	{"CAD", "Canadian dollar ($)"},
	{"GBP", "British pound (£)"},
	{"EUR", "Euro (€)"},
	{"AUD", "Australian dollar ($)"},
	{"NZD", "New Zealand dollar ($)"},
}

var roleOptions = []Option{
	{"volunteer", "Volunteer: logs care, sees the calendar"},
	{"staff", "Staff: animals, medical, people, calendar, money"},
	{"admin", "Admin: everything, including settings and reports"},
}

// Labels for species/trait enums. Values come from internal/library.
var (
	groupLabels = map[string]string{
		"reptile": "Reptiles", "amphibian": "Amphibians", "mammal": "Mammals",
		"bird": "Birds", "fish": "Fish", "invertebrate": "Invertebrates",
	}
	variantLabels = map[string]string{
		"morph": "Morphs (genes)", "locality": "Localities", "breed": "Breeds", "none": "No variants",
	}
	traitHeadings = map[string]string{"morph": "Morph genes", "locality": "Localities", "breed": "Breeds"}
	inheritLabels = map[string]string{
		"recessive": "Recessive", "codominant": "Incomplete dominant (co-dom)",
		"dominant": "Dominant", "polygenic": "Line-bred",
	}
	skillLabels = map[string]string{"1": "Beginner", "2": "Intermediate", "3": "Experienced only"}
	uvbLabels   = map[string]string{"none": "Not needed", "low": "Low", "medium": "Medium", "high": "High"}
	dietLabels  = map[string]string{
		"insectivore": "Insectivore", "carnivore": "Carnivore", "herbivore": "Herbivore",
		"omnivore": "Omnivore", "frugivore": "Frugivore", "piscivore": "Fish eater",
	}
	locationKinds = []Option{
		{"room", "Room or area"}, {"enclosure", "Enclosure (tank, tub, cage, pen)"}, {"offsite", "Offsite (vet, store, event)"},
	}
)

func labelOr(m map[string]string, k string) string {
	if v, ok := m[k]; ok {
		return v
	}
	return k
}

// optionsFrom builds select options from enum values and a label map.
func optionsFrom(values []string, labels map[string]string) []Option {
	out := make([]Option, 0, len(values))
	for _, v := range values {
		out = append(out, Option{v, labelOr(labels, v)})
	}
	return out
}

func validOption(opts []Option, v string) bool {
	for _, o := range opts {
		if o.Value == v {
			return true
		}
	}
	return false
}

// orgFormData is shared by the setup step and the settings page.
type orgFormData struct {
	TimeZones   []Option
	UnitSystems []Option
	Currencies  []Option
	OtherZone   bool
}

func newOrgFormData(tz string) orgFormData {
	return orgFormData{
		TimeZones:   timeZones,
		UnitSystems: unitSystems,
		Currencies:  currencies,
		OtherZone:   tz != "" && !validOption(timeZones, tz),
	}
}
