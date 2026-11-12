// Package units converts between canonical stored values (°C, integer cents)
// and what the rescue sees and types (°F or °C; formatted money).
package units

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	US     = "us"
	Metric = "metric"
)

func CToF(c float64) float64 { return c*9/5 + 32 }
func FToC(f float64) float64 { return (f - 32) * 5 / 9 }

// TempUnit is the display suffix for a unit system.
func TempUnit(system string) string {
	if system == Metric {
		return "°C"
	}
	return "°F"
}

// TempValue converts a stored °C value to the display system, rounded to a whole degree.
func TempValue(c float64, system string) int {
	if system == Metric {
		return int(math.Round(c))
	}
	return int(math.Round(CToF(c)))
}

// FormatTemp renders "88°F" or "31°C"; nil renders "".
func FormatTemp(c *float64, system string) string {
	if c == nil {
		return ""
	}
	return strconv.Itoa(TempValue(*c, system)) + TempUnit(system)
}

// ParseTemp reads a typed temperature in the display system into °C.
// Blank input returns (nil, nil).
func ParseTemp(s, system string) (*float64, error) {
	s = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(s), "°FfCc"))
	if s == "" {
		return nil, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, errors.New("enter a number, like 88")
	}
	c := v
	if system != Metric {
		c = FToC(v)
	}
	if c < -20 || c > 60 {
		return nil, errors.New("that temperature looks out of range")
	}
	c = math.Round(c*10) / 10
	return &c, nil
}

var currencySymbols = map[string]string{
	"USD": "$", "CAD": "$", "AUD": "$", "NZD": "$", "GBP": "£", "EUR": "€",
}

// FormatMoney renders cents as "$12.50" (or "£12.50", "€12.50").
func FormatMoney(cents int64, currency string) string {
	sym, ok := currencySymbols[currency]
	if !ok {
		sym = currency + " "
	}
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	return fmt.Sprintf("%s%s%d.%02d", sign, sym, cents/100, cents%100)
}

// FormatMoneyWhole renders cents rounded to whole units with thousands
// separators, for totals and chart axes: "$1,235".
func FormatMoneyWhole(cents int64, currency string) string {
	sym, ok := currencySymbols[currency]
	if !ok {
		sym = currency + " "
	}
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	digits := strconv.FormatInt((cents+50)/100, 10)
	var b strings.Builder
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(d)
	}
	return sign + sym + b.String()
}

// ParseMoney reads "12", "12.5", "$12.50" or "1,200.00" into cents.
// Blank input returns (nil, nil). Negative amounts are rejected.
func ParseMoney(s string) (*int64, error) {
	s = strings.TrimSpace(s)
	for _, sym := range []string{"$", "£", "€"} {
		s = strings.TrimPrefix(s, sym)
	}
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	if s == "" {
		return nil, nil
	}
	whole, frac, hasFrac := strings.Cut(s, ".")
	if whole == "" {
		whole = "0"
	}
	if hasFrac && (len(frac) == 0 || len(frac) > 2) {
		return nil, errors.New("use at most two decimal places, like 12.50")
	}
	for len(frac) < 2 {
		frac += "0"
	}
	w, err1 := strconv.ParseInt(whole, 10, 64)
	f, err2 := strconv.ParseInt(frac, 10, 64)
	if err1 != nil || err2 != nil || w < 0 || w > 10_000_000 {
		return nil, errors.New("enter an amount, like 25 or 12.50")
	}
	cents := w*100 + f
	return &cents, nil
}

// MoneyInput renders cents for an <input> value ("12.50"); nil renders "".
func MoneyInput(cents *int64) string {
	if cents == nil {
		return ""
	}
	return fmt.Sprintf("%d.%02d", *cents/100, *cents%100)
}
