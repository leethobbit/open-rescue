// Package library loads the species library embedded in the binary
// (data/*.json; format in design/species-library.md) and validates it.
package library

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
)

//go:embed data/*.json
var dataFS embed.FS

type Trait struct {
	Key         string `json:"key"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Inheritance string `json:"inheritance"`
	Aliases     string `json:"aliases"`
}

type Recurring struct {
	Name         string `json:"name"`
	IntervalDays int    `json:"interval_days"`
}

type Species struct {
	Key            string      `json:"key"`
	Group          string      `json:"group"`
	CommonName     string      `json:"common_name"`
	ScientificName string      `json:"scientific_name"`
	VariantKind    string      `json:"variant_kind"`
	Diet           string      `json:"diet"`
	FoodItems      []string    `json:"food_items"`
	FeedJuvDays    int         `json:"feed_interval_juv_days"`
	FeedAdultDays  int         `json:"feed_interval_adult_days"`
	TempHotF       float64     `json:"temp_hot_f"`
	TempCoolF      float64     `json:"temp_cool_f"`
	HumidityMin    int         `json:"humidity_min"`
	HumidityMax    int         `json:"humidity_max"`
	UVB            string      `json:"uvb"`
	MinEnclosure   string      `json:"min_enclosure"`
	AdultSize      string      `json:"adult_size"`
	Lifespan       string      `json:"lifespan"`
	Skill          int         `json:"skill"`
	Venomous       bool        `json:"venomous"`
	PermitNote     string      `json:"permit_note"`
	Brumates       bool        `json:"brumates"`
	CommonInRescue bool        `json:"common_in_rescue"`
	Reviewed       bool        `json:"reviewed"`
	CareNotes      string      `json:"care_notes"`
	Recurring      []Recurring `json:"recurring"`
	Traits         []Trait     `json:"traits"`
}

type file struct {
	Species []Species `json:"species"`
}

// Allowed enum values, shared with the store and the edit forms.
var (
	Groups       = []string{"reptile", "amphibian", "mammal", "bird", "fish", "invertebrate"}
	VariantKinds = []string{"morph", "locality", "breed", "none"}
	Diets        = []string{"insectivore", "carnivore", "herbivore", "omnivore", "frugivore", "piscivore"}
	UVBLevels    = []string{"none", "low", "medium", "high"}
	Inheritances = []string{"recessive", "codominant", "dominant", "polygenic"}
	TraitKinds   = []string{"gene", "locality", "breed"}
)

// TraitKindFor maps a species variant kind to the kind its traits use.
func TraitKindFor(variantKind string) string {
	switch variantKind {
	case "morph":
		return "gene"
	case "locality":
		return "locality"
	case "breed":
		return "breed"
	}
	return ""
}

// In reports whether v is one of allowed.
func In(v string, allowed []string) bool {
	for _, a := range allowed {
		if a == v {
			return true
		}
	}
	return false
}

var keyRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Load parses and validates every embedded file. The hash covers all file
// contents so callers can skip syncing when nothing changed.
func Load() ([]Species, string, error) { return load(dataFS) }

func load(fsys fs.FS) ([]Species, string, error) {
	names, err := fs.Glob(fsys, "data/*.json")
	if err != nil {
		return nil, "", err
	}
	sort.Strings(names)
	h := sha256.New()
	var all []Species
	for _, name := range names {
		b, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, "", fmt.Errorf("reading %s: %w", name, err)
		}
		h.Write([]byte(name))
		h.Write(b)
		var f file
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&f); err != nil {
			return nil, "", fmt.Errorf("parsing %s: %w", name, err)
		}
		all = append(all, f.Species...)
	}
	if err := Validate(all); err != nil {
		return nil, "", err
	}
	return all, hex.EncodeToString(h.Sum(nil)), nil
}

// Validate checks every rule in design/species-library.md that code can check.
func Validate(list []Species) error {
	seen := map[string]bool{}
	for i, s := range list {
		where := fmt.Sprintf("species #%d (%q)", i+1, s.Key)
		switch {
		case !keyRe.MatchString(s.Key):
			return fmt.Errorf("%s: key must be kebab-case", where)
		case seen[s.Key]:
			return fmt.Errorf("%s: duplicate key", where)
		case s.CommonName == "":
			return fmt.Errorf("%s: common_name is required", where)
		case !In(s.Group, Groups):
			return fmt.Errorf("%s: bad group %q", where, s.Group)
		case !In(s.VariantKind, VariantKinds):
			return fmt.Errorf("%s: bad variant_kind %q", where, s.VariantKind)
		case s.Diet != "" && !In(s.Diet, Diets):
			return fmt.Errorf("%s: bad diet %q", where, s.Diet)
		case !In(s.UVB, UVBLevels):
			return fmt.Errorf("%s: bad uvb %q", where, s.UVB)
		case s.Skill < 1 || s.Skill > 3:
			return fmt.Errorf("%s: skill must be 1-3", where)
		case s.FeedJuvDays < 0 || s.FeedAdultDays < 0 || s.FeedJuvDays > 365 || s.FeedAdultDays > 365:
			return fmt.Errorf("%s: feed intervals must be 0-365 days", where)
		case s.HumidityMin < 0 || s.HumidityMax > 100 || (s.HumidityMax > 0 && s.HumidityMin > s.HumidityMax):
			return fmt.Errorf("%s: bad humidity range", where)
		case len(s.FoodItems) > 8:
			return fmt.Errorf("%s: at most 8 food_items", where)
		case s.VariantKind == "none" && len(s.Traits) > 0:
			return fmt.Errorf("%s: variant_kind none must have no traits", where)
		}
		seen[s.Key] = true
		for _, r := range s.Recurring {
			if r.Name == "" || r.IntervalDays <= 0 {
				return fmt.Errorf("%s: recurring items need a name and interval_days > 0", where)
			}
		}
		wantKind := TraitKindFor(s.VariantKind)
		traitSeen := map[string]bool{}
		for _, t := range s.Traits {
			tw := fmt.Sprintf("%s trait %q", where, t.Key)
			switch {
			case !keyRe.MatchString(t.Key):
				return fmt.Errorf("%s: key must be kebab-case", tw)
			case traitSeen[t.Key]:
				return fmt.Errorf("%s: duplicate trait key", tw)
			case t.Name == "":
				return fmt.Errorf("%s: name is required", tw)
			case t.Kind != wantKind:
				return fmt.Errorf("%s: kind %q, want %q for variant_kind %q", tw, t.Kind, wantKind, s.VariantKind)
			case t.Kind == "gene" && !In(t.Inheritance, Inheritances):
				return fmt.Errorf("%s: genes need inheritance, got %q", tw, t.Inheritance)
			case t.Kind != "gene" && t.Inheritance != "":
				return fmt.Errorf("%s: only genes have inheritance", tw)
			}
			traitSeen[t.Key] = true
		}
	}
	return nil
}
