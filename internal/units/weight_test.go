package units

import "testing"

func TestFormatWeight(t *testing.T) {
	cases := []struct {
		g      int
		system string
		want   string
	}{
		{450, Metric, "450 g"},
		{1250, Metric, "1.25 kg"},
		{2000, Metric, "2 kg"},
		{450, US, "15.9 oz"},
		{454, US, "1 lb"},
		{1000, US, "2 lb 3.3 oz"},
	}
	for _, c := range cases {
		if got := FormatWeight(c.g, c.system); got != c.want {
			t.Errorf("FormatWeight(%d, %s) = %q, want %q", c.g, c.system, got, c.want)
		}
	}
}

func TestParseWeight(t *testing.T) {
	cases := []struct {
		text, unit string
		want       int
	}{
		{"450", "g", 450},
		{"1.2", "kg", 1200},
		{"16", "oz", 454},
		{"2", "lb", 907},
		{"450g", "oz", 450},     // suffix wins over the unit menu
		{"2 lb 3 oz", "g", 992}, // pounds and ounces
		{" 12.5 OZ ", "g", 354},
	}
	for _, c := range cases {
		got, err := ParseWeight(c.text, c.unit)
		if err != nil || got != c.want {
			t.Errorf("ParseWeight(%q, %q) = %d, %v; want %d", c.text, c.unit, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "heavy", "0", "900 kg", "5 stone"} {
		if _, err := ParseWeight(bad, "g"); err == nil {
			t.Errorf("ParseWeight(%q) accepted", bad)
		}
	}
}
