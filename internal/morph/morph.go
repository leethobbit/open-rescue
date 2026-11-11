// Package morph builds the display name for an animal's genes, localities or
// breeds, following common hobby convention: visual genes first (dominant and
// co-dominant before recessive), then "het" genes, then possible hets.
//
//	Super Pastel Enchi Clown het Piebald 66% het Desert Ghost
package morph

import (
	"fmt"
	"sort"
	"strings"
)

// Trait is one gene, locality or breed on an animal.
type Trait struct {
	Kind        string // gene, locality, breed
	Name        string
	Inheritance string // recessive, codominant, dominant, polygenic (genes only)
	Zygosity    string // visual, het, possible_het, super (genes only)
	Pct         int    // possible_het percentage
}

// Name returns the display name. variantKind is the species' variant kind;
// for "morph" species with no visual genes the name starts with "Normal".
func Name(variantKind string, traits []Trait) string {
	if variantKind != "morph" {
		var names []string
		for _, t := range traits {
			names = append(names, t.Name)
		}
		return strings.Join(names, " / ")
	}

	var supers, dom, rec, hets []string
	pos := map[int][]string{}
	for _, t := range traits {
		if t.Kind != "gene" {
			continue
		}
		switch t.Zygosity {
		case "super":
			supers = append(supers, "Super "+t.Name)
		case "het":
			hets = append(hets, t.Name)
		case "possible_het":
			pos[t.Pct] = append(pos[t.Pct], t.Name)
		default: // visual
			if t.Inheritance == "recessive" {
				rec = append(rec, t.Name)
			} else {
				dom = append(dom, t.Name)
			}
		}
	}
	sort.Strings(supers)
	sort.Strings(dom)
	sort.Strings(rec)
	sort.Strings(hets)

	var parts []string
	parts = append(parts, supers...)
	parts = append(parts, dom...)
	parts = append(parts, rec...)
	if len(parts) == 0 {
		parts = append(parts, "Normal")
	}
	if len(hets) > 0 {
		parts = append(parts, "het "+andList(hets))
	}
	pcts := make([]int, 0, len(pos))
	for p := range pos {
		pcts = append(pcts, p)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(pcts)))
	for _, p := range pcts {
		names := pos[p]
		sort.Strings(names)
		parts = append(parts, fmt.Sprintf("%d%% het %s", p, andList(names)))
	}
	return strings.Join(parts, " ")
}

func andList(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " & " + names[len(names)-1]
}
