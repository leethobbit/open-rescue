package units

import "testing"

func TestTempRoundTrip(t *testing.T) {
	c, err := ParseTemp("90", US)
	if err != nil || c == nil {
		t.Fatal(err)
	}
	if *c != 32.2 {
		t.Errorf("90°F = %v°C, want 32.2", *c)
	}
	if got := FormatTemp(c, US); got != "90°F" {
		t.Errorf("FormatTemp = %q", got)
	}
	if got := FormatTemp(c, Metric); got != "32°C" {
		t.Errorf("FormatTemp metric = %q", got)
	}
	if c, err := ParseTemp("  ", US); c != nil || err != nil {
		t.Errorf("blank: %v %v", c, err)
	}
	if _, err := ParseTemp("hot", US); err == nil {
		t.Error("non-number accepted")
	}
	if _, err := ParseTemp("400", US); err == nil {
		t.Error("absurd temperature accepted")
	}
	if c, err := ParseTemp("88°F", US); err != nil || c == nil {
		t.Errorf("suffix not accepted: %v", err)
	}
	if FormatTemp(nil, US) != "" {
		t.Error("nil should format empty")
	}
}

func TestMoney(t *testing.T) {
	cases := map[string]int64{"12": 1200, "12.5": 1250, "$12.50": 1250, "1,200.00": 120000, ".75": 75, "0": 0}
	for in, want := range cases {
		got, err := ParseMoney(in)
		if err != nil || got == nil || *got != want {
			t.Errorf("ParseMoney(%q) = %v, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"12.505", "abc", "-5", "12."} {
		if _, err := ParseMoney(bad); err == nil {
			t.Errorf("ParseMoney(%q) accepted", bad)
		}
	}
	if v, err := ParseMoney(""); v != nil || err != nil {
		t.Error("blank should be nil, nil")
	}
	if got := FormatMoney(1250, "USD"); got != "$12.50" {
		t.Errorf("FormatMoney = %q", got)
	}
	if got := FormatMoney(5, "GBP"); got != "£0.05" {
		t.Errorf("FormatMoney GBP = %q", got)
	}
	v := int64(1205)
	if MoneyInput(&v) != "12.05" || MoneyInput(nil) != "" {
		t.Error("MoneyInput")
	}
}

func TestFormatMoneyWhole(t *testing.T) {
	cases := map[int64]string{0: "$0", 49: "$0", 50: "$1", 123450: "$1,235", 100000000: "$1,000,000", -250000: "-$2,500"}
	for in, want := range cases {
		if got := FormatMoneyWhole(in, "USD"); got != want {
			t.Errorf("FormatMoneyWhole(%d) = %q, want %q", in, got, want)
		}
	}
}
