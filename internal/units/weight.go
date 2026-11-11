package units

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

const gramsPerOunce = 28.349523125

// WeightUnits are the choices offered next to a weight input.
var WeightUnits = []string{"g", "kg", "oz", "lb"}

// DefaultWeightUnit is preselected in weight inputs for a unit system.
func DefaultWeightUnit(system string) string {
	if system == Metric {
		return "g"
	}
	return "oz"
}

func trimNum(f float64, decimals int) string {
	s := strconv.FormatFloat(f, 'f', decimals, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// FormatWeight renders grams in the rescue's units: "450 g", "1.25 kg",
// "15.9 oz", "2 lb 3.2 oz".
func FormatWeight(grams int, system string) string {
	if system == Metric {
		if grams < 1000 {
			return fmt.Sprintf("%d g", grams)
		}
		return trimNum(float64(grams)/1000, 2) + " kg"
	}
	oz := float64(grams) / gramsPerOunce
	if oz < 16 {
		return trimNum(oz, 1) + " oz"
	}
	lb := math.Floor(oz / 16)
	rem := oz - lb*16
	if rem < 0.05 {
		return trimNum(lb, 0) + " lb"
	}
	return trimNum(lb, 0) + " lb " + trimNum(rem, 1) + " oz"
}

var lbOzRe = regexp.MustCompile(`^(\d+(?:\.\d+)?)\s*(?:lb|lbs|pounds?)\s*(\d+(?:\.\d+)?)\s*(?:oz|ounces?)$`)
var numUnitRe = regexp.MustCompile(`^(\d+(?:\.\d+)?)\s*([a-z]*)$`)

// ParseWeight reads a weight typed in unit ("g", "kg", "oz", "lb"). The text
// may carry its own unit ("450g", "2 lb 3 oz"), which wins over unit.
func ParseWeight(text, unit string) (int, error) {
	s := strings.ToLower(strings.TrimSpace(text))
	if s == "" {
		return 0, errors.New("enter a weight")
	}
	var grams float64
	if m := lbOzRe.FindStringSubmatch(s); m != nil {
		lb, _ := strconv.ParseFloat(m[1], 64)
		oz, _ := strconv.ParseFloat(m[2], 64)
		grams = (lb*16 + oz) * gramsPerOunce
	} else if m := numUnitRe.FindStringSubmatch(s); m != nil {
		v, _ := strconv.ParseFloat(m[1], 64)
		u := m[2]
		if u == "" {
			u = unit
		}
		switch u {
		case "g", "gram", "grams":
			grams = v
		case "kg", "kgs", "kilo", "kilos":
			grams = v * 1000
		case "oz", "ounce", "ounces":
			grams = v * gramsPerOunce
		case "lb", "lbs", "pound", "pounds":
			grams = v * 16 * gramsPerOunce
		default:
			return 0, errors.New("use g, kg, oz or lb")
		}
	} else {
		return 0, errors.New("enter a number, like 450 or 2 lb 3 oz")
	}
	g := int(math.Round(grams))
	if g < 1 || g > 500000 {
		return 0, errors.New("that weight looks out of range")
	}
	return g, nil
}
