package library

import (
	"strings"
	"testing"
	"testing/fstest"
)

// TestEmbeddedLibraryIsValid guards every contribution: the shipped data must load.
func TestEmbeddedLibraryIsValid(t *testing.T) {
	list, hash, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 50 {
		t.Errorf("library has %d species, want at least 50", len(list))
	}
	if len(hash) != 64 {
		t.Errorf("hash %q", hash)
	}
	common := 0
	for _, s := range list {
		if s.CommonInRescue {
			common++
		}
	}
	if common == 0 {
		t.Error("no species marked common_in_rescue; the setup wizard would preselect nothing")
	}
}

func TestValidateRejects(t *testing.T) {
	good := Species{Key: "corn-snake", Group: "reptile", CommonName: "Corn snake", VariantKind: "morph",
		UVB: "low", Skill: 1, Traits: []Trait{{Key: "amel", Kind: "gene", Name: "Amel", Inheritance: "recessive"}}}
	if err := Validate([]Species{good}); err != nil {
		t.Fatalf("good species rejected: %v", err)
	}
	cases := map[string]func(s *Species){
		"key":         func(s *Species) { s.Key = "Corn Snake" },
		"group":       func(s *Species) { s.Group = "dragon" },
		"skill":       func(s *Species) { s.Skill = 4 },
		"trait kind":  func(s *Species) { s.Traits[0].Kind = "breed" },
		"inheritance": func(s *Species) { s.Traits[0].Inheritance = "" },
		"none+traits": func(s *Species) { s.VariantKind = "none" },
		"humidity":    func(s *Species) { s.HumidityMin, s.HumidityMax = 80, 60 },
	}
	for name, mutate := range cases {
		s := good
		s.Traits = append([]Trait(nil), good.Traits...)
		mutate(&s)
		if err := Validate([]Species{s}); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if err := Validate([]Species{good, good}); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("duplicate keys: got %v", err)
	}
}

func TestLoadRejectsUnknownFields(t *testing.T) {
	fsys := fstest.MapFS{"data/x.json": {Data: []byte(`{"species":[{"key":"a","colour":"red"}]}`)}}
	if _, _, err := load(fsys); err == nil {
		t.Error("unknown field accepted")
	}
}
