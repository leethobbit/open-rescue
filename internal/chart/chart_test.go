package chart

import (
	"strings"
	"testing"
)

func TestBarsSVG(t *testing.T) {
	svg := string(Bars{Title: "Intakes <by month>", Labels: []string{"Jan", "Feb"},
		Series:  []Series{{Name: "Reptiles", Slot: 1, Values: []float64{3, 0}}, {Name: "Mammals & co", Slot: 3, Values: []float64{2, 1}}},
		Compare: &Series{Name: "Last year", Slot: 7, Values: []float64{4, 2}}}.SVG())
	for _, want := range []string{`aria-label="Intakes &lt;by month&gt;"`, `class="bar s1"`, `class="bar s3"`,
		"Jan · Mammals &amp; co: 2", `class="line compare s7"`, "Feb · Reptiles: 0"} {
		if want == "Feb · Reptiles: 0" {
			if strings.Contains(svg, want) {
				t.Error("an empty segment should not be drawn")
			}
			continue
		}
		if !strings.Contains(svg, want) {
			t.Errorf("SVG missing %q", want)
		}
	}
	if strings.Contains(svg, "style=") {
		t.Error("inline styles break the CSP")
	}
	if strings.Count(svg, "<svg") != 2 || !strings.Contains(svg, "chart-wide") || !strings.Contains(svg, "chart-narrow") {
		t.Error("bar charts render a wide and a narrow canvas")
	}
}

func TestHBars(t *testing.T) {
	h := string(HBars("Top <donors>", []HBar{{"Riley & co", 200}, {"Sam", 50}, {"Zero", 0}}, nil))
	for _, want := range []string{`aria-label="Top &lt;donors&gt;"`, `title="Riley &amp; co: 200"`, `width="100.00%"`, `width="25.00%"`} {
		if !strings.Contains(h, want) {
			t.Errorf("HBars missing %q", want)
		}
	}
	if strings.Contains(h, "style=") {
		t.Error("inline styles break the CSP")
	}
}

func TestNiceScale(t *testing.T) {
	cases := []struct{ max, top, step float64 }{
		{0, 1, 1}, {3, 3, 1}, {9, 10, 5}, {10, 10, 5}, {14, 15, 5}, {47, 60, 20}, {240, 300, 100}, {0.4, 1, 1}, {125000, 150000, 50000},
	}
	for _, c := range cases {
		if top, step := niceScale(c.max); top != c.top || step != c.step {
			t.Errorf("niceScale(%v) = %v/%v, want %v/%v", c.max, top, step, c.top, c.step)
		}
	}
}
