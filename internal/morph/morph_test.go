package morph

import "testing"

func TestName(t *testing.T) {
	g := func(name, inh, zyg string, pct int) Trait {
		return Trait{Kind: "gene", Name: name, Inheritance: inh, Zygosity: zyg, Pct: pct}
	}
	cases := []struct {
		kind   string
		traits []Trait
		want   string
	}{
		{"morph", nil, "Normal"},
		{"morph", []Trait{g("Clown", "recessive", "visual", 0), g("Pastel", "codominant", "visual", 0)}, "Pastel Clown"},
		{"morph", []Trait{g("Pastel", "codominant", "super", 0), g("Enchi", "codominant", "visual", 0)}, "Super Pastel Enchi"},
		{"morph", []Trait{g("Piebald", "recessive", "het", 0)}, "Normal het Piebald"},
		{"morph", []Trait{
			g("Clown", "recessive", "visual", 0),
			g("Piebald", "recessive", "het", 0),
			g("Desert ghost", "recessive", "possible_het", 66),
			g("Albino", "recessive", "possible_het", 50),
			g("Axanthic", "recessive", "possible_het", 66),
		}, "Clown het Piebald 66% het Axanthic & Desert ghost 50% het Albino"},
		{"morph", []Trait{g("A", "recessive", "het", 0), g("B", "recessive", "het", 0), g("C", "recessive", "het", 0)}, "Normal het A, B & C"},
		{"locality", []Trait{{Kind: "locality", Name: "Merauke"}}, "Merauke"},
		{"breed", []Trait{{Kind: "breed", Name: "Labrador"}, {Kind: "breed", Name: "Poodle"}}, "Labrador / Poodle"},
		{"none", nil, ""},
	}
	for _, c := range cases {
		if got := Name(c.kind, c.traits); got != c.want {
			t.Errorf("Name(%s, %+v) = %q, want %q", c.kind, c.traits, got, c.want)
		}
	}
}
