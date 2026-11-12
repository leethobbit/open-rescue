// Package chart draws small, accessible charts on the server: stacked bars
// with an optional comparison line, a single line, and ranked horizontal bars.
// Colors come from CSS classes (.s1 … .s8, the validated categorical slots in
// app.css), never inline styles, so the strict CSP holds. Every mark has a
// <title> (or title attribute), which browsers show on hover; each chart's
// page also shows the same numbers as a table.
//
// Bar and line charts render twice, a wide and a narrow canvas, and CSS shows
// the one that fits: a single scaled SVG is either tiny on a phone or huge on
// a desktop.
package chart

import (
	"fmt"
	"html"
	"html/template"
	"math"
	"strings"
)

// Series is one named set of values. Slot (1–8) is its fixed color, chosen by
// the caller from the entity (reptiles are always slot 1), never by rank.
type Series struct {
	Name   string
	Slot   int
	Values []float64
}

// Format renders a value for axis ticks and hover text.
type Format func(float64) string

// Count formats whole numbers.
func Count(v float64) string { return fmt.Sprintf("%.0f", v) }

const (
	gap     = 2.0 // surface gap between stacked segments
	radius  = 4.0 // rounded data end
	markerR = 4.0
)

// canvas is one rendering size: wide for desktops, narrow for phones.
type canvas struct {
	class               string
	w, h                float64
	padL, padR, padT, b float64
	maxLabels           int
}

var (
	wide   = canvas{class: "chart-wide", w: 720, h: 260, padL: 56, padR: 12, padT: 14, b: 30, maxLabels: 12}
	narrow = canvas{class: "chart-narrow", w: 360, h: 220, padL: 46, padR: 6, padT: 12, b: 28, maxLabels: 6}
)

func esc(s string) string { return html.EscapeString(s) }

// niceScale picks a round tick step (1, 2 or 5 × a power of ten, at least 1
// so counts never get fractional ticks) giving at most four steps, and the
// top of the axis as a whole number of steps.
func niceScale(max float64) (top, step float64) {
	if max <= 0 {
		return 1, 1
	}
	raw := max / 4
	exp := math.Pow(10, math.Floor(math.Log10(raw)))
	step = 10 * exp
	for _, m := range []float64{1, 2, 5} {
		if m*exp >= raw {
			step = m * exp
			break
		}
	}
	step = math.Max(step, 1)
	return math.Ceil(max/step) * step, step
}

type frame struct {
	canvas
	b         strings.Builder
	n         int
	top, step float64
	format    Format
}

func newFrame(c canvas, n int, max float64, format Format) *frame {
	if format == nil {
		format = Count
	}
	f := &frame{canvas: c, n: n, format: format}
	f.top, f.step = niceScale(max)
	return f
}

func (f *frame) plotW() float64      { return f.w - f.padL - f.padR }
func (f *frame) plotH() float64      { return f.h - f.padT - f.canvas.b }
func (f *frame) y(v float64) float64 { return f.padT + f.plotH() - v/f.top*f.plotH() }
func (f *frame) bandX(i int) float64 { return f.padL + f.plotW()*float64(i)/float64(f.n) }
func (f *frame) band() float64       { return f.plotW() / float64(f.n) }
func (f *frame) mid(i int) float64   { return f.bandX(i) + f.band()/2 }

func (f *frame) open(title string) {
	fmt.Fprintf(&f.b, `<svg class="chart %s" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`, f.class, f.w, f.h, esc(title))
}

// axes draws recessive gridlines, y ticks and x labels (thinned to fit).
func (f *frame) axes(labels []string) {
	f.b.WriteString(`<g class="chart-grid">`)
	for v := 0.0; v <= f.top+f.step/2; v += f.step {
		y := f.y(v)
		fmt.Fprintf(&f.b, `<line x1="%.1f" x2="%.1f" y1="%.1f" y2="%.1f"/>`, f.padL, f.w-f.padR, y, y)
		fmt.Fprintf(&f.b, `<text class="chart-tick" x="%.1f" y="%.1f" text-anchor="end">%s</text>`, f.padL-6, y+4, esc(f.format(v)))
	}
	f.b.WriteString(`</g>`)
	step := int(math.Ceil(float64(len(labels)) / float64(f.maxLabels)))
	for i, l := range labels {
		// Keep the last label (the current month) and every step-th before it.
		if (len(labels)-1-i)%step != 0 {
			continue
		}
		fmt.Fprintf(&f.b, `<text class="chart-tick" x="%.1f" y="%.1f" text-anchor="middle">%s</text>`, f.mid(i), f.h-9, esc(l))
	}
}

// barPath is a bar rounded at its top (the data end) and square at the bottom.
func barPath(x, y, w, h float64, rounded bool) string {
	if h <= 0 {
		return ""
	}
	if !rounded {
		return fmt.Sprintf(`M%.1f %.1fH%.1fV%.1fH%.1fZ`, x, y+h, x+w, y, x)
	}
	r := math.Min(radius, math.Min(w/2, h))
	return fmt.Sprintf(`M%.1f %.1fV%.1fQ%.1f %.1f %.1f %.1fH%.1fQ%.1f %.1f %.1f %.1fV%.1fZ`,
		x, y+h, y+r, x, y, x+r, y, x+w-r, x+w, y, x+w, y+r, y+h)
}

func at(v []float64, i int) float64 {
	if i < len(v) {
		return v[i]
	}
	return 0
}

func (f *frame) line(s Series, hover []string, class string) {
	pts := make([]string, f.n)
	for i := range pts {
		pts[i] = fmt.Sprintf("%.1f,%.1f", f.mid(i), f.y(at(s.Values, i)))
	}
	fmt.Fprintf(&f.b, `<polyline class="line %s s%d" points="%s"/>`, class, s.Slot, strings.Join(pts, " "))
	for i := 0; i < f.n; i++ {
		fmt.Fprintf(&f.b, `<circle class="marker %s s%d" cx="%.1f" cy="%.1f" r="%.0f"><title>%s · %s: %s</title></circle>`,
			class, s.Slot, f.mid(i), f.y(at(s.Values, i)), markerR, esc(hover[i]), esc(s.Name), esc(f.format(at(s.Values, i))))
	}
}

// Bars is a stacked bar chart over categories (usually months), with an
// optional comparison line (for example the same months last year).
type Bars struct {
	Title   string
	Labels  []string // short x labels
	Hover   []string // full x labels for hover text; defaults to Labels
	Series  []Series // stacked bottom to top
	Compare *Series  // drawn as a line with markers, not stacked
	Format  Format
}

func (c Bars) SVG() template.HTML {
	if len(c.Labels) == 0 {
		return ""
	}
	return template.HTML(c.render(wide) + c.render(narrow))
}

func (c Bars) render(cv canvas) string {
	hover := c.Hover
	if len(hover) != len(c.Labels) {
		hover = c.Labels
	}
	max := 0.0
	for i := range c.Labels {
		sum := 0.0
		for _, s := range c.Series {
			sum += at(s.Values, i)
		}
		max = math.Max(max, sum)
		if c.Compare != nil {
			max = math.Max(max, at(c.Compare.Values, i))
		}
	}
	f := newFrame(cv, len(c.Labels), max, c.Format)
	f.open(c.Title)
	f.axes(c.Labels)
	bw := math.Min(f.band()*0.62, 40)
	for i := range c.Labels {
		x := f.bandX(i) + (f.band()-bw)/2
		top := -1 // the highest non-empty segment gets the rounded end
		for si, s := range c.Series {
			if at(s.Values, i) > 0 {
				top = si
			}
		}
		f.b.WriteString(`<g class="chart-col">`)
		base := 0.0
		var tip []string
		for si, s := range c.Series {
			v := at(s.Values, i)
			if v <= 0 {
				continue
			}
			y1, h := f.y(base+v), f.y(base)-f.y(base+v)
			if si != top { // a surface gap between stacked segments
				h -= gap
				y1 += gap
			}
			if p := barPath(x, y1, bw, h, si == top); p != "" {
				fmt.Fprintf(&f.b, `<path class="bar s%d" d="%s"><title>%s · %s: %s</title></path>`,
					s.Slot, p, esc(hover[i]), esc(s.Name), esc(f.format(v)))
			}
			tip = append(tip, s.Name+": "+f.format(v))
			base += v
		}
		// A full-height hit target so thin or empty columns still show their numbers.
		label := hover[i] + " · none"
		if len(tip) > 0 {
			label = hover[i] + " · " + strings.Join(tip, ", ")
		}
		if c.Compare != nil {
			label += " · " + c.Compare.Name + ": " + f.format(at(c.Compare.Values, i))
		}
		fmt.Fprintf(&f.b, `<rect class="chart-hit" x="%.1f" y="%.1f" width="%.1f" height="%.1f"><title>%s</title></rect></g>`,
			f.bandX(i), f.padT, f.band(), f.plotH(), esc(label))
	}
	if c.Compare != nil {
		f.line(*c.Compare, hover, "compare")
	}
	f.b.WriteString(`</svg>`)
	return f.b.String()
}

// Line is a single series over categories (animals in care each month).
type Line struct {
	Title  string
	Labels []string
	Hover  []string
	Series Series
	Format Format
}

func (c Line) SVG() template.HTML {
	if len(c.Labels) == 0 {
		return ""
	}
	return template.HTML(c.render(wide) + c.render(narrow))
}

func (c Line) render(cv canvas) string {
	hover := c.Hover
	if len(hover) != len(c.Labels) {
		hover = c.Labels
	}
	max := 0.0
	for _, v := range c.Series.Values {
		max = math.Max(max, v)
	}
	f := newFrame(cv, len(c.Labels), max, c.Format)
	f.open(c.Title)
	f.axes(c.Labels)
	// A faint area under the line, so the level reads at a glance.
	pts := make([]string, f.n)
	for i := range pts {
		pts[i] = fmt.Sprintf("%.1f,%.1f", f.mid(i), f.y(at(c.Series.Values, i)))
	}
	fmt.Fprintf(&f.b, `<polygon class="area s%d" points="%.1f,%.1f %s %.1f,%.1f"/>`,
		c.Series.Slot, f.mid(0), f.y(0), strings.Join(pts, " "), f.mid(f.n-1), f.y(0))
	f.line(c.Series, hover, "main")
	f.b.WriteString(`</svg>`)
	return f.b.String()
}

// HBar is one row of a horizontal bar chart.
type HBar struct {
	Label string
	Value float64
}

// HBars draws ranked horizontal bars (expenses by category, top donors) in one
// hue, as HTML rows: the label and value are real text that wraps and stays
// readable at any width; each bar is a tiny SVG whose width is a percentage
// attribute (not a style, so the CSP holds). The data end is rounded, the
// baseline end square: a rounded rect plus a square one covering its start.
func HBars(title string, rows []HBar, format Format) template.HTML {
	if len(rows) == 0 {
		return ""
	}
	if format == nil {
		format = Count
	}
	max := 0.0
	for _, r := range rows {
		max = math.Max(max, r.Value)
	}
	if max <= 0 {
		max = 1
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<div class="hbars" role="img" aria-label="%s">`, esc(title))
	for _, r := range rows {
		pct := r.Value / max * 100
		v := format(r.Value)
		fmt.Fprintf(&b, `<div class="hbar-row" title="%s: %s"><span class="hbar-label">%s</span>`, esc(r.Label), esc(v), esc(r.Label))
		b.WriteString(`<svg class="hbar" height="14" aria-hidden="true">`)
		if pct > 0 {
			fmt.Fprintf(&b, `<rect class="bar s1" width="%.2f%%" height="14" rx="%.0f"/>`, pct, radius)
			fmt.Fprintf(&b, `<rect class="bar s1" width="%.2f%%" height="14"/>`, pct/2)
		}
		fmt.Fprintf(&b, `</svg><span class="hbar-value">%s</span></div>`, esc(v))
	}
	b.WriteString(`</div>`)
	return template.HTML(b.String())
}
