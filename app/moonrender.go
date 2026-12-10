package main

import (
	"fmt"
	"hash/fnv"
	"html"
	"strings"
	"time"
)

// Homelab screens. Their HTML changes only when a state changes; numbers that
// move all the time (temperature, memory) go in Values/Widths and the phone
// patches them in place, so the scene's animations never restart.

type liveValues struct {
	Values map[string]string // data-k="key" -> text
	Widths map[string]string // data-w="key" -> percent
}

func newLive() liveValues {
	return liveValues{Values: map[string]string{}, Widths: map[string]string{}}
}

func esc(s string) string { return html.EscapeString(s) }

// moonOffline is shown on both screens when moon-base cannot be read.
func moonOffline(title string, err error) string {
	msg := "Waiting for moon-base..."
	if err != nil {
		msg = "Moon-base unavailable: " + err.Error()
	}
	return `<div class="hl-off"><div class="hl-off-t">` + esc(title) + `</div><div class="msg">` + esc(msg) + `</div></div>`
}

// ---------- screen 3: the moon ----------

// Habitat slots on the surface: x, y (rem, centre of the dome's base), scale.
// Filled front-centre first so a small homelab still looks balanced.
var habitatSlots = [][3]float64{
	{84, 84, 1.05}, {56, 82, 1.0}, {112, 82, 1.0}, {28, 78, 0.95}, {140, 78, 0.95},
	{40, 67, 0.85}, {128, 67, 0.85}, {14, 66, 0.8}, {154, 66, 0.8},
	{56, 56, 0.72}, {112, 56, 0.72}, {30, 54, 0.68}, {138, 54, 0.68},
}

// Satellite slots in the sky for drives: x, y (rem).
var satelliteSlots = [][2]float64{{22, 14}, {145, 14}, {48, 8}, {119, 8}, {8, 30}, {159, 30}}

func botClass(state string) string {
	switch state {
	case "RUNNING":
		return "run"
	case "DEGRADED":
		return "deg"
	case "DOWN":
		return "down"
	}
	return "off"
}

// stars are fixed: the same sky on every render.
func starField() string {
	var b strings.Builder
	h := fnv.New32a()
	for i := 0; i < 46; i++ {
		h.Write([]byte{byte(i), 7})
		v := h.Sum32()
		x := float64(v%1670) / 10
		y := float64((v/1670)%420) / 10
		size := 0.5 + float64((v>>20)%3)*0.25
		cls := "star"
		if i%5 == 0 {
			cls += " tw"
		}
		fmt.Fprintf(&b, `<i class="%s" style="left:%.1frem;top:%.1frem;width:%.2frem;height:%.2frem;animation-delay:-%ds"></i>`,
			cls, x, y, size, size, i%7)
	}
	return b.String()
}

const robotSVG = `<svg viewBox="0 0 20 30" width="100%" height="100%"><rect x="9.3" y="1" width="1.4" height="6" fill="#8b929b"/>` +
	`<circle cx="10" cy="11" r="6.5" fill="#d6dbe2"/><rect x="5" y="9" width="10" height="4" rx="2" fill="#20252c"/>` +
	`<circle cx="7.8" cy="11" r="1.1" class="eye"/><circle cx="12.2" cy="11" r="1.1" class="eye"/>` +
	`<rect x="4" y="17" width="12" height="10" rx="3" fill="#c3c9d1"/><rect x="4" y="18.5" width="12" height="3" fill="currentColor"/>` +
	`<rect x="5" y="27" width="3" height="3" rx="1" fill="#8b929b"/><rect x="12" y="27" width="3" height="3" rx="1" fill="#8b929b"/></svg>`

func domeSVG(fill, ring string, lit bool) string {
	glass := "#1b222b"
	if lit {
		glass = fill
	}
	return `<svg viewBox="0 0 60 34" width="100%" height="100%">` +
		`<path d="M4 30 A26 26 0 0 1 56 30 Z" fill="` + glass + `" fill-opacity="` + map[bool]string{true: "0.55", false: "0.9"}[lit] + `"/>` +
		`<path d="M12 30 A18 18 0 0 1 24 13" stroke="#ffffff" stroke-opacity="0.25" stroke-width="2" fill="none"/>` +
		`<path d="M4 30 A26 26 0 0 1 56 30" stroke="` + ring + `" stroke-width="2" fill="none"/>` +
		`<rect x="0" y="29" width="60" height="5" rx="2" fill="#3a4049"/><rect x="0" y="29" width="60" height="1.6" fill="` + ring + `"/></svg>`
}

func renderMoon(d *MBDoc, err error, now time.Time) (string, string, liveValues) {
	live := newLive()
	if d == nil {
		return moonOffline("MOON BASE", err), "moon|none", live
	}
	groups := groupApps(d)
	probs := issues(d)

	var b, ver strings.Builder
	b.WriteString(`<div class="moon">`)
	b.WriteString(`<div class="sky">` + starField() + `</div>`)
	b.WriteString(`<div class="surface"><i class="crater" style="left:30rem;top:9rem;width:16rem;height:3.5rem"></i>` +
		`<i class="crater" style="left:180rem;top:14rem;width:22rem;height:5rem"></i>` +
		`<i class="crater" style="left:95rem;top:36rem;width:12rem;height:3rem"></i>` +
		`<i class="crater" style="left:150rem;top:40rem;width:9rem;height:2.4rem"></i></div>`)
	b.WriteString(`<div class="pad"></div>`)

	// Title chip.
	level := strings.ToLower(d.Host.Level)
	fmt.Fprintf(&b, `<div class="mtitle"><b>MOON BASE</b><span>%s</span></div>`, esc(d.Host.Name))
	fmt.Fprintf(&ver, "host:%s|", d.Host.Level)

	// Satellites: one per drive.
	for i, dr := range d.Drives {
		if i >= len(satelliteSlots) {
			break
		}
		s := satelliteSlots[i]
		st := strings.ToLower(dr.State)
		fmt.Fprintf(&b, `<div class="sat s-%s" style="left:%.1frem;top:%.1frem;animation-delay:-%ds">`, st, s[0], s[1], i*3)
		b.WriteString(`<div class="sat-body"><i class="panel l"></i><i class="core"></i><i class="panel r"></i></div>`)
		if dr.State == "DEGRADED" {
			b.WriteString(`<i class="spark"></i>`)
		}
		if dr.State == "CRIT" {
			b.WriteString(`<i class="flame"></i>`)
		}
		key := "sat-" + dr.ID
		fmt.Fprintf(&b, `<div class="sat-l">%s <b data-k="%s"></b></div></div>`, esc(dr.Name), key)
		live.Values[key] = fmtPct(dr.UsedPct)
		fmt.Fprintf(&ver, "d:%s:%s|", dr.ID, dr.State)
	}

	// Hub: the host itself, centre stage.
	hubLit := d.Host.Level == "OK"
	ring := map[string]string{"ok": "#5bd27a", "warn": "#f2b84b"}[level]
	if ring == "" {
		ring = "#ff5a4f"
	}
	fmt.Fprintf(&b, `<div class="hub h-%s"><div class="hub-glow"></div><div class="hub-dome">%s</div></div>`, level, domeSVG("#7fd1ff", ring, hubLit))
	b.WriteString(`<div class="hub-read"><span data-k="h-temp"></span> &middot; mem <span data-k="h-mem"></span> &middot; disk <span data-k="h-disk"></span></div>`)
	live.Values["h-temp"] = fmtTemp(d.Host.TempC)
	live.Values["h-mem"] = fmtPct(d.Host.MemPct)
	live.Values["h-disk"] = fmtPct(d.Host.DiskPct)

	// Habitats: back rows first so the front ones overlap them.
	n := min(len(groups), len(habitatSlots))
	for i := n - 1; i >= 0; i-- {
		g := groups[i]
		slot := habitatSlots[i]
		x, y, sc := slot[0], slot[1], slot[2]
		w := 15 * sc
		lit := g.Worst == "RUNNING" || g.Worst == "DEGRADED"
		fmt.Fprintf(&b, `<div class="hab hb-%s" style="left:%.1frem;top:%.1frem;width:%.1frem;margin-left:-%.1frem;z-index:%d">`,
			botClass(g.Worst), x, y-w*0.57, w, w/2, int(y))
		if lit {
			fmt.Fprintf(&b, `<div class="hab-glow" style="background:radial-gradient(ellipse at 50%% 80%%, %s 0%%, transparent 70%%)"></div>`, g.Color)
		}
		b.WriteString(`<div class="hab-dome">` + domeSVG(g.Color, g.Color, lit) + `</div>`)
		// Silos for volumes, beside the dome.
		for j, v := range g.Volumes {
			if j >= 3 {
				break
			}
			sh := (6 + float64(j%2)*2) * sc
			fmt.Fprintf(&b, `<i class="silo v-%s" style="left:%.1frem;top:%.1frem;height:%.1frem;width:%.1frem"></i>`,
				strings.ToLower(v.State), w+(0.4+float64(j)*2.8)*sc, w*0.567-sh+0.8*sc, sh, 2.2*sc)
		}
		// Keepers: one per app, walking in front of the dome.
		bw := 3.4 * sc
		count := min(len(g.Apps), 5)
		for j := 0; j < count; j++ {
			a := g.Apps[j]
			left := w/2 + (float64(j)-float64(count-1)/2)*bw*1.25 - bw/2
			fmt.Fprintf(&b, `<div class="bot b-%s" style="left:%.1frem;top:%.1frem;width:%.1frem;height:%.1frem;color:%s;animation-delay:-%d.%ds">`,
				botClass(a.State), left, w*0.567-bw*1.5*0.7, bw, bw*1.5, g.Color, j*2, j*3%10)
			fmt.Fprintf(&b, `<div class="bot-in">%s<i class="bulb" style="width:%.1frem;height:%.1frem;left:%.1frem"></i></div></div>`,
				robotSVG, bw*0.32, bw*0.32, bw*0.34)
			if j == 0 && a.State == "DOWN" {
				b.WriteString(`<i class="alert">!</i>`)
			}
			fmt.Fprintf(&ver, "a:%s/%s:%s|", a.Namespace, a.Name, a.State)
		}
		fmt.Fprintf(&b, `<div class="hab-l" style="font-size:%.1frem">%s</div></div>`, 2.9*sc, esc(g.Name))
		fmt.Fprintf(&ver, "g:%s:%d|", g.Name, len(g.Volumes))
	}

	// Ticker: what needs attention, or the all-clear.
	cls, text := "ok", fmt.Sprintf("All systems nominal &middot; %d apps &middot; %d volumes", len(d.Apps), len(d.Volumes))
	if len(probs) > 0 {
		cls, text = "bad", esc(strings.Join(probs, "  •  "))
	}
	fmt.Fprintf(&b, `<div class="ticker t-%s">%s</div>`, cls, text)
	fmt.Fprintf(&ver, "p:%s|", strings.Join(probs, ";"))
	b.WriteString(`</div>`)
	return b.String(), "moon|" + ver.String(), live
}

// ---------- screen 4: the information board ----------

func renderLabInfo(d *MBDoc, err error, fetched time.Time, now time.Time) (string, string, liveValues) {
	live := newLive()
	if d == nil {
		return moonOffline("HOMELAB", err), "lab|none", live
	}
	groups := groupApps(d)
	probs := issues(d)
	var b, ver strings.Builder

	running, bound := 0, 0
	var gi float64
	for _, a := range d.Apps {
		if a.State == "RUNNING" {
			running++
		}
	}
	for _, v := range d.Volumes {
		if v.Phase == "Bound" {
			bound++
		}
		if v.CapacityGi != nil {
			gi += *v.CapacityGi
		}
	}

	if len(probs) > 0 {
		b.WriteString(`<div class="lab has-ticker">`)
	} else {
		b.WriteString(`<div class="lab">`)
	}
	level := strings.ToLower(d.Host.Level)
	fmt.Fprintf(&b, `<div class="lab-h"><b>HOMELAB</b><span class="lab-host">%s</span><span class="pill p-%s">%s</span>`+
		`<span class="lab-age">as of <i data-k="l-age"></i></span></div>`, esc(d.Host.Name), level, esc(d.Host.Level))
	live.Values["l-age"] = fetched.Format("15:04:05")
	fmt.Fprintf(&ver, "host:%s|", d.Host.Level)

	// Left column: host and drives.
	b.WriteString(`<div class="lab-l">`)
	b.WriteString(`<div class="sec">HOST</div>`)
	meter := func(key, label string, v *float64, text string, warn, crit float64) {
		lv := readingLevel(v, warn, crit)
		fmt.Fprintf(&b, `<div class="meter"><span class="m-l">%s</span><span class="m-v" data-k="%s"></span>`+
			`<div class="m-bar"><div class="m-fill f-%s" data-w="%s"></div></div></div>`, label, key, lv, key)
		live.Values[key] = text
		live.Widths[key] = pctWidth(v)
		fmt.Fprintf(&ver, "%s:%s|", key, lv)
	}
	// Temperature bar: 0-90 C mapped to 0-100%.
	var tempPct *float64
	if d.Host.TempC != nil {
		p := *d.Host.TempC / 90 * 100
		tempPct = &p
	}
	lvT := readingLevel(d.Host.TempC, 70, 80)
	fmt.Fprintf(&b, `<div class="meter"><span class="m-l">CPU temp</span><span class="m-v" data-k="l-temp"></span>`+
		`<div class="m-bar"><div class="m-fill f-%s" data-w="l-temp"></div></div></div>`, lvT)
	live.Values["l-temp"] = fmtTemp(d.Host.TempC)
	live.Widths["l-temp"] = pctWidth(tempPct)
	fmt.Fprintf(&ver, "l-temp:%s|", lvT)
	meter("l-mem", "Memory", d.Host.MemPct, fmtPct(d.Host.MemPct), 80, 92)
	meter("l-disk", "Boot disk", d.Host.DiskPct, fmtPct(d.Host.DiskPct), 80, 90)
	uptime := "--"
	if d.Host.Uptime != nil {
		uptime = *d.Host.Uptime
	}
	b.WriteString(`<div class="kv"><span>Uptime</span><b data-k="l-up"></b></div>`)
	live.Values["l-up"] = uptime

	b.WriteString(`<div class="sec">DRIVES</div>`)
	for _, dr := range d.Drives {
		key := "dr-" + dr.ID
		lv := map[string]string{"OK": "ok", "DEGRADED": "warn"}[dr.State]
		if lv == "" {
			lv = "crit"
		}
		smart := ""
		if dr.Smart != nil {
			smart = map[bool]string{true: ` <span class="sm-ok">SMART ok</span>`, false: ` <span class="sm-bad">SMART FAILED</span>`}[dr.Smart.Passed]
		}
		fmt.Fprintf(&b, `<div class="meter"><span class="m-l">%s%s</span><span class="m-v"><i data-k="%s"></i> free &middot; <i data-k="%s-u"></i></span>`+
			`<div class="m-bar"><div class="m-fill f-%s" data-w="%s"></div></div></div>`, esc(dr.Name), smart, key, key, lv, key)
		live.Values[key] = fmtGB(dr.FreeGB)
		live.Values[key+"-u"] = fmtPct(dr.UsedPct)
		live.Widths[key] = pctWidth(dr.UsedPct)
		fmt.Fprintf(&ver, "%s:%s:%t|", key, dr.State, dr.Smart != nil && dr.Smart.Passed)
	}
	b.WriteString(`</div>`)

	// Right column: apps by namespace.
	b.WriteString(`<div class="lab-r">`)
	fmt.Fprintf(&b, `<div class="sec">APPS <span class="sec-n">%d/%d running</span></div>`, running, len(d.Apps))
	// The app rows scroll (drag up and down) when there are more than fit.
	b.WriteString(`<div class="arows" data-scroll="lab-apps">`)
	for _, g := range groups {
		fmt.Fprintf(&b, `<div class="arow r-%s"><i class="sw" style="background:%s"></i><span class="an">%s</span><span class="dots">`,
			botClass(g.Worst), g.Color, esc(g.Name))
		for _, a := range g.Apps {
			fmt.Fprintf(&b, `<i class="ad d-%s"></i>`, botClass(a.State))
			fmt.Fprintf(&ver, "a:%s/%s:%s|", a.Namespace, a.Name, a.State)
		}
		fmt.Fprintf(&b, `</span><span class="ac">%d/%d</span></div>`, g.Running, len(g.Apps))
	}
	b.WriteString(`</div>`)
	fmt.Fprintf(&b, `<div class="kv vol"><span>Volumes</span><b>%d/%d bound &middot; %.0f Gi</b></div>`, bound, len(d.Volumes), gi)
	fmt.Fprintf(&ver, "vol:%d/%d:%.0f|", bound, len(d.Volumes), gi)
	b.WriteString(`</div>`)

	if len(probs) > 0 {
		fmt.Fprintf(&b, `<div class="ticker t-bad">%s</div>`, esc(strings.Join(probs, "  •  ")))
	}
	fmt.Fprintf(&ver, "p:%s|", strings.Join(probs, ";"))
	b.WriteString(`</div>`)
	return b.String(), "lab|" + ver.String(), live
}
