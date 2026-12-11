package main

import "html/template"

// Hand-drawn 64x64 SVG weather icons. Plain shapes only, so IE11 Mobile renders them.
const (
	colSun   = "#f5c542"
	colMoon  = "#cfd8e3"
	colCloud = "#aeb8c4"
	colDark  = "#7d8894"
	colRain  = "#5aa9ff"
	colSnow  = "#e8f1ff"
	colBolt  = "#ffd23f"
)

func sunShape(cx, cy, r int) string {
	rays := ""
	// 8 rays, precomputed offsets for a ray from r+3 to r+8.
	dirs := [][2]float64{{1, 0}, {0.707, 0.707}, {0, 1}, {-0.707, 0.707}, {-1, 0}, {-0.707, -0.707}, {0, -1}, {0.707, -0.707}}
	for _, d := range dirs {
		x1 := float64(cx) + d[0]*float64(r+3)
		y1 := float64(cy) + d[1]*float64(r+3)
		x2 := float64(cx) + d[0]*float64(r+8)
		y2 := float64(cy) + d[1]*float64(r+8)
		rays += `<line x1="` + f1(x1) + `" y1="` + f1(y1) + `" x2="` + f1(x2) + `" y2="` + f1(y2) + `" stroke="` + colSun + `" stroke-width="3" stroke-linecap="round"/>`
	}
	return rays + `<circle cx="` + itoa(cx) + `" cy="` + itoa(cy) + `" r="` + itoa(r) + `" fill="` + colSun + `"/>`
}

func moonShape(cx, cy, r int) string {
	// A crescent: a full disc with a background-coloured disc offset over it.
	return `<circle cx="` + itoa(cx) + `" cy="` + itoa(cy) + `" r="` + itoa(r) + `" fill="` + colMoon + `"/>` +
		`<circle cx="` + itoa(cx+r/2+1) + `" cy="` + itoa(cy-r/2) + `" r="` + itoa(r-1) + `" fill="#15191e"/>`
}

func cloudShape(dx, dy int, fill string) string {
	return `<g transform="translate(` + itoa(dx) + `,` + itoa(dy) + `)" fill="` + fill + `">` +
		`<circle cx="22" cy="36" r="9"/><circle cx="33" cy="29" r="12"/><circle cx="44" cy="37" r="8"/>` +
		`<rect x="22" y="33" width="22" height="12"/></g>`
}

func iconSVG(kind string, isDay bool) template.HTML {
	return template.HTML(`<svg viewBox="0 0 64 64" width="100%" height="100%" xmlns="http://www.w3.org/2000/svg">` + iconBody(kind, isDay) + `</svg>`)
}

// iconBody is the icon's shapes on a 64x64 grid, for placing inside another SVG.
func iconBody(kind string, isDay bool) string {
	body := ""
	celestial := func(cx, cy, r int) string {
		if isDay {
			return sunShape(cx, cy, r)
		}
		return moonShape(cx, cy, r)
	}
	switch kind {
	case iconClear:
		body = celestial(32, 32, 13)
	case iconPartly:
		body = celestial(22, 22, 9) + cloudShape(4, 6, colCloud)
	case iconCloudy:
		body = cloudShape(-6, -4, colDark) + cloudShape(2, 4, colCloud)
	case iconFog:
		body = cloudShape(0, -6, colCloud)
		for _, y := range []string{"46", "52", "58"} {
			body += `<line x1="14" y1="` + y + `" x2="50" y2="` + y + `" stroke="` + colDark + `" stroke-width="3" stroke-linecap="round"/>`
		}
	case iconDrizzle:
		body = cloudShape(0, -6, colCloud)
		for _, x := range []string{"24", "33", "42"} {
			body += `<circle cx="` + x + `" cy="50" r="2" fill="` + colRain + `"/><circle cx="` + x + `" cy="57" r="2" fill="` + colRain + `"/>`
		}
	case iconRain:
		body = cloudShape(0, -6, colDark)
		for _, x := range []int{24, 33, 42} {
			body += `<line x1="` + itoa(x) + `" y1="46" x2="` + itoa(x-4) + `" y2="58" stroke="` + colRain + `" stroke-width="3" stroke-linecap="round"/>`
		}
	case iconSnow:
		body = cloudShape(0, -6, colCloud)
		for _, x := range []int{24, 33, 42} {
			body += `<circle cx="` + itoa(x) + `" cy="50" r="2.5" fill="` + colSnow + `"/><circle cx="` + itoa(x-4) + `" cy="57" r="2.5" fill="` + colSnow + `"/>`
		}
	case iconStorm:
		body = cloudShape(0, -6, colDark) +
			`<polygon points="34,42 26,54 32,54 28,63 40,49 34,49 38,42" fill="` + colBolt + `"/>`
	default:
		body = cloudShape(0, 0, colCloud)
	}
	return body
}
