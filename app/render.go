package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"html/template"
	"math"
	"strconv"
	"strings"
	"time"
)

func itoa(i int) string { return strconv.Itoa(i) }

func f1(f float64) string { return strconv.FormatFloat(f, 'f', 1, 64) }

func round(f float64) int { return int(math.Round(f)) }

type tileView struct {
	Name      string
	LocalTime string
	OffsetSec int
	Icon      template.HTML
	Temp      int
	Label     string
	FeelsLike int
	High, Low int
	Rain      int // -1 when unknown
	Wind      int
	Days      []dayView
}

type dayView struct {
	Name      string // "Wed"
	Label     string // "Rain", used as the icon's tooltip/accessible name
	Icon      template.HTML
	High, Low int
}

func dayViews(days []DayForecast) []dayView {
	out := make([]dayView, 0, len(days))
	for _, d := range days {
		name := "?"
		if t, err := time.Parse("2006-01-02", d.Date); err == nil {
			name = t.Weekday().String()[:3]
		}
		label, icon := describeWMO(d.Code)
		out = append(out, dayView{Name: name, Label: label, Icon: iconSVG(icon, true), High: round(d.High), Low: round(d.Low)})
	}
	return out
}

type weatherView struct {
	Tiles   []tileView
	Stale   bool
	Updated string
	Error   string
}

var weatherTmpl = template.Must(template.New("weather").Parse(`<div class="weather{{if .Stale}} stale{{end}}">
{{- range $i, $t := .Tiles}}
<div class="tile" data-action="weather-open:{{$i}}">
  <div class="top"><span class="city">{{.Name}}</span><span class="ltime" data-off="{{.OffsetSec}}">{{.LocalTime}}</span></div>
  <div class="now">
    <div class="icon">{{.Icon}}</div><div class="temp">{{.Temp}}&deg;</div>
    <div class="sum">
      <div class="cond">{{.Label}}</div>
      <div>feels {{.FeelsLike}}&deg;</div>
      <div>H {{.High}}&deg; L {{.Low}}&deg;{{if ge .Rain 0}} <span class="rain">{{.Rain}}%</span>{{end}}</div>
    </div>
  </div>
  <div class="days">
    {{- range .Days}}<div class="day" title="{{.Label}}"><div class="dn">{{.Name}}</div><div class="di">{{.Icon}}</div><div class="dh">{{.High}}&deg;</div><div class="dl">{{.Low}}&deg;</div></div>{{end -}}
  </div>
</div>
{{- end}}
{{- if .Error}}<div class="msg">{{.Error}}</div>{{end}}
<div class="updated">{{.Updated}}</div>
</div>`))

// renderWeather builds the card HTML: the 2x2 grid, or one city's hourly view
// when city is a valid index. now is passed in for testability.
func renderWeather(snap *Snapshot, fetchErr error, city int, now time.Time) string {
	if snap != nil && city >= 0 && city < len(snap.Cities) {
		return renderHourly(snap, snap.Cities[city], now)
	}
	v := weatherView{}
	if snap == nil {
		v.Error = "Waiting for weather data..."
		if fetchErr != nil {
			v.Error = "Weather unavailable: " + fetchErr.Error()
		}
	} else {
		age := now.Sub(snap.FetchedAt)
		v.Stale = age > 30*time.Minute
		v.Updated = "updated " + snap.FetchedAt.Format("15:04")
		if v.Stale {
			v.Updated = "STALE - " + v.Updated
		}
		for _, c := range snap.Cities {
			label, icon := describeWMO(c.Code)
			local := now.UTC().Add(time.Duration(c.UTCOffsetSecs) * time.Second)
			v.Tiles = append(v.Tiles, tileView{
				Name:      strings.ToUpper(c.City.Name),
				LocalTime: local.Format("15:04"),
				OffsetSec: c.UTCOffsetSecs,
				Icon:      iconSVG(icon, c.IsDay),
				Temp:      round(c.TempNow),
				Label:     label,
				FeelsLike: round(c.FeelsLike),
				High:      round(c.High),
				Low:       round(c.Low),
				Rain:      c.RainChance,
				Wind:      round(c.WindSpeed),
				Days:      dayViews(c.Days),
			})
		}
	}
	var buf bytes.Buffer
	if err := weatherTmpl.Execute(&buf, v); err != nil {
		return `<div class="msg">render error</div>`
	}
	return buf.String()
}

// ---------- one city, hour by hour ----------

// hourlyHours is how many hours the expanded view shows, starting at the current hour.
const hourlyHours = 24

type hourlyView struct {
	Name      string
	LocalTime string
	OffsetSec int
	Icon      template.HTML
	Temp      int
	Label     string
	FeelsLike int
	High, Low int
	Rain      int
	Chart     template.HTML
	Stale     bool
	Updated   string
}

var hourlyTmpl = template.Must(template.New("hourly").Parse(`<div class="hourly{{if .Stale}} stale{{end}}" data-action="weather-close">
<div class="hh">
  <div class="hh-icon">{{.Icon}}</div><div class="hh-temp">{{.Temp}}&deg;</div>
  <div class="hh-sum">
    <div class="cond">{{.Label}}</div>
    <div>feels {{.FeelsLike}}&deg; &middot; H {{.High}}&deg; L {{.Low}}&deg;{{if ge .Rain 0}} <span class="rain">{{.Rain}}%</span>{{end}}</div>
  </div>
  <div class="hh-right">
    <div><span class="city">{{.Name}}</span> <span class="ltime" data-off="{{.OffsetSec}}">{{.LocalTime}}</span></div>
    <div class="hh-close">&times; CLOSE</div>
  </div>
</div>
<div class="hchart">{{.Chart}}</div>
<div class="updated">{{.Updated}}</div>
</div>`))

// upcomingHours returns up to n hours starting with the one that contains local
// (the city's wall-clock time, read with UTC getters).
func upcomingHours(hours []HourForecast, local time.Time, n int) []HourForecast {
	cur := local.Truncate(time.Hour).Format("2006-01-02T15:04")
	for i, h := range hours {
		if h.Time >= cur { // same fixed-width format, so strings sort as times
			end := min(i+n, len(hours))
			return hours[i:end]
		}
	}
	return nil
}

func renderHourly(snap *Snapshot, c CityWeather, now time.Time) string {
	label, icon := describeWMO(c.Code)
	local := now.UTC().Add(time.Duration(c.UTCOffsetSecs) * time.Second)
	v := hourlyView{
		Name:      strings.ToUpper(c.City.Name),
		LocalTime: local.Format("15:04"),
		OffsetSec: c.UTCOffsetSecs,
		Icon:      iconSVG(icon, c.IsDay),
		Temp:      round(c.TempNow),
		Label:     label,
		FeelsLike: round(c.FeelsLike),
		High:      round(c.High),
		Low:       round(c.Low),
		Rain:      c.RainChance,
		Chart:     hourlyChart(upcomingHours(c.Hours, local, hourlyHours)),
		Stale:     now.Sub(snap.FetchedAt) > 30*time.Minute,
		Updated:   "updated " + snap.FetchedAt.Format("15:04"),
	}
	if v.Stale {
		v.Updated = "STALE - " + v.Updated
	}
	var buf bytes.Buffer
	if err := hourlyTmpl.Execute(&buf, v); err != nil {
		return `<div class="msg">render error</div>`
	}
	return buf.String()
}

// hourlyChart draws temperature as a line and rain chance as bars, one column
// per hour. The SVG is 159rem x 74rem with a viewBox ten times that, so one
// unit is 0.1rem and the layout scales with the rest of the page.
func hourlyChart(hours []HourForecast) template.HTML {
	const w, h = 1590.0, 740.0
	const (
		iconY, iconS     = 8.0, 52.0    // small condition icons
		lineTop, lineBot = 140.0, 340.0 // temperature line
		barBase, barMax  = 590.0, 190.0 // rain bars grow up from barBase
		rainY, hourY     = 632.0, 712.0 // label rows
	)
	if len(hours) == 0 {
		return template.HTML(`<div class="msg">No hourly forecast yet</div>`)
	}
	colW := w / float64(hourlyHours)
	x := func(i int) float64 { return (float64(i) + 0.5) * colW }
	lo, hi := hours[0].Temp, hours[0].Temp
	for _, hr := range hours {
		lo, hi = math.Min(lo, hr.Temp), math.Max(hi, hr.Temp)
	}
	if hi-lo < 4 { // a flat day should not look like a roller coaster
		mid := (hi + lo) / 2
		lo, hi = mid-2, mid+2
	}
	y := func(t float64) float64 { return lineBot - (t-lo)/(hi-lo)*(lineBot-lineTop) }

	var b strings.Builder
	fmt.Fprintf(&b, `<svg viewBox="0 0 %.0f %.0f" width="100%%" height="100%%" xmlns="http://www.w3.org/2000/svg">`, w, h)
	fmt.Fprintf(&b, `<line x1="0" y1="%.0f" x2="%.0f" y2="%.0f" stroke="#2a3038" stroke-width="2"/>`, barBase, w, barBase)
	for i, hr := range hours {
		cx := x(i)
		hour, day := "?", ""
		if t, err := time.Parse("2006-01-02T15:04", hr.Time); err == nil {
			hour = t.Format("15")
			if t.Hour() == 0 && i > 0 {
				day = strings.ToUpper(t.Weekday().String()[:3])
			}
		}
		if day != "" { // midnight: a divider and the new day's name
			fmt.Fprintf(&b, `<line x1="%.1f" y1="0" x2="%.1f" y2="%.0f" stroke="#3a414a" stroke-width="2" stroke-dasharray="8,8"/>`, cx-colW/2, cx-colW/2, h-50)
			hour = day
		}
		if i == 0 {
			hour = "NOW"
		}
		if hr.Code >= 0 {
			_, kind := describeWMO(hr.Code)
			fmt.Fprintf(&b, `<g transform="translate(%.1f,%.0f) scale(%.4f)">%s</g>`, cx-iconS/2, iconY, iconS/64, iconBody(kind, hr.IsDay))
		}
		if hr.RainChance > 0 {
			bh := float64(hr.RainChance) / 100 * barMax
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="5" fill="#5aa9ff" fill-opacity="%.2f"/>`,
				cx-colW*0.3, barBase-bh, colW*0.6, bh, 0.35+0.5*float64(hr.RainChance)/100)
		}
		rain, rainCol := "&#8211;", "#3d444e"
		if hr.RainChance >= 0 {
			rain = itoa(hr.RainChance) + "%"
			if hr.RainChance > 0 {
				rainCol = "#5aa9ff"
			}
		}
		fmt.Fprintf(&b, `<text x="%.1f" y="%.0f" font-size="27" text-anchor="middle" fill="%s">%s</text>`, cx, rainY, rainCol, rain)
		hourCol := "#8d98a4"
		if i == 0 || day != "" {
			hourCol = "#e9edf1"
		}
		fmt.Fprintf(&b, `<text x="%.1f" y="%.0f" font-size="30" text-anchor="middle" fill="%s">%s</text>`, cx, hourY, hourCol, hour)
	}
	// The temperature line goes over the dividers, its labels over the line.
	pts := make([]string, len(hours))
	for i, hr := range hours {
		pts[i] = fmt.Sprintf("%.1f,%.1f", x(i), y(hr.Temp))
	}
	fmt.Fprintf(&b, `<polyline points="%s" fill="none" stroke="#ffb35c" stroke-width="5" stroke-linejoin="round" stroke-linecap="round"/>`, strings.Join(pts, " "))
	for i, hr := range hours {
		cx, cy := x(i), y(hr.Temp)
		fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="7" fill="#ffb35c"/>`, cx, cy)
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" font-size="33" text-anchor="middle" fill="#e9edf1">%d&#176;</text>`, cx, cy-20, round(hr.Temp))
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

func shortHash(parts ...[]byte) string {
	h := sha1.New()
	for _, p := range parts {
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))[:10]
}
