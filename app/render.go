package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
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
}

type weatherView struct {
	Tiles   []tileView
	Stale   bool
	Updated string
	Error   string
}

var weatherTmpl = template.Must(template.New("weather").Parse(`<div class="weather{{if .Stale}} stale{{end}}">
{{- range .Tiles}}
<div class="tile">
  <div class="top"><span class="city">{{.Name}}</span><span class="ltime" data-off="{{.OffsetSec}}">{{.LocalTime}}</span></div>
  <div class="mid"><div class="icon">{{.Icon}}</div><div class="temp">{{.Temp}}&deg;</div></div>
  <div class="cond">{{.Label}} &middot; feels {{.FeelsLike}}&deg;</div>
  <div class="hl">H {{.High}}&deg; &nbsp;L {{.Low}}&deg;{{if ge .Rain 0}} &nbsp;<span class="rain">{{.Rain}}% rain</span>{{end}}</div>
</div>
{{- end}}
{{- if .Error}}<div class="msg">{{.Error}}</div>{{end}}
<div class="updated">{{.Updated}}</div>
</div>`))

// renderWeather builds the card HTML. now is passed in for testability.
func renderWeather(snap *Snapshot, fetchErr error, now time.Time) string {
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
			})
		}
	}
	var buf bytes.Buffer
	if err := weatherTmpl.Execute(&buf, v); err != nil {
		return `<div class="msg">render error</div>`
	}
	return buf.String()
}

func shortHash(parts ...[]byte) string {
	h := sha1.New()
	for _, p := range parts {
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))[:10]
}
