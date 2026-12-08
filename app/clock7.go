package main

import (
	"fmt"
	"html/template"
	"strings"
)

// ledClockSVG draws an old-school 7-segment LED clock face: HH:MM plus AM/PM.
// Every segment is drawn; display.js lights the right ones by setting the
// class to "on" or "off" (IE11 has no classList on SVG elements).
//
// Segment names follow the usual convention:
//
//	 aaa
//	f   b
//	 ggg
//	e   c
//	 ddd
func ledClockSVG() template.HTML {
	const (
		t     = 7.0  // segment thickness
		left  = 3.5  // x of the left verticals' centre line
		right = 32.5 // x of the right verticals
		top   = 3.5
		mid   = 33.0
		bot   = 62.5
		gap   = 1.5
		cellW = 44.0 // digit advance
	)
	hseg := func(x0, x1, y float64) string {
		h := t / 2
		return fmt.Sprintf("%.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f",
			x0, y, x0+h, y-h, x1-h, y-h, x1, y, x1-h, y+h, x0+h, y+h)
	}
	vseg := func(x, y0, y1 float64) string {
		h := t / 2
		return fmt.Sprintf("%.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f",
			x, y0, x+h, y0+h, x+h, y1-h, x, y1, x-h, y1-h, x-h, y0+h)
	}
	segs := []struct{ name, points string }{
		{"a", hseg(left+gap, right-gap, top)},
		{"b", vseg(right, top+gap, mid-gap)},
		{"c", vseg(right, mid+gap, bot-gap)},
		{"d", hseg(left+gap, right-gap, bot)},
		{"e", vseg(left, mid+gap, bot-gap)},
		{"f", vseg(left, top+gap, mid-gap)},
		{"g", hseg(left+gap, right-gap, mid)},
	}
	digit := func(pos int, x float64) string {
		var b strings.Builder
		fmt.Fprintf(&b, `<g transform="translate(%.1f,0)" data-pos="%d">`, x, pos)
		for _, s := range segs {
			fmt.Fprintf(&b, `<polygon data-s="%s" class="off" points="%s"/>`, s.name, s.points)
		}
		b.WriteString(`</g>`)
		return b.String()
	}

	var b strings.Builder
	// viewBox: 4 digits, a colon and the AM/PM column. The skew gives the
	// slight forward lean of a real LED clock.
	b.WriteString(`<svg class="ledsvg" viewBox="-4 -2 220 70" width="100%" height="100%" xmlns="http://www.w3.org/2000/svg">`)
	b.WriteString(`<defs><filter id="glow" x="-20%" y="-20%" width="140%" height="140%">` +
		`<feGaussianBlur stdDeviation="1.6" result="b"/><feMerge><feMergeNode in="b"/><feMergeNode in="SourceGraphic"/></feMerge></filter></defs>`)
	b.WriteString(`<g transform="skewX(-6) translate(7,0)" filter="url(#glow)">`)
	b.WriteString(digit(0, 0))
	b.WriteString(digit(1, cellW))
	// Colon between the hours and minutes; display.js blinks it.
	colonX := 2*cellW + 4
	fmt.Fprintf(&b, `<g data-colon="1" class="on"><rect x="%.1f" y="17" width="7" height="7"/><rect x="%.1f" y="42" width="7" height="7"/></g>`, colonX, colonX)
	b.WriteString(digit(2, 2*cellW+18))
	b.WriteString(digit(3, 3*cellW+18))
	b.WriteString(`</g>`)
	// AM/PM indicator lights, like the dots on an old alarm clock.
	b.WriteString(`<g class="ampm">` +
		`<circle data-ampm="am" class="off" cx="203" cy="20" r="3.5"/><text x="203" y="33" text-anchor="middle">AM</text>` +
		`<circle data-ampm="pm" class="off" cx="203" cy="44" r="3.5"/><text x="203" y="57" text-anchor="middle">PM</text></g>`)
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}
