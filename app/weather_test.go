package main

import (
	"strings"
	"testing"
	"time"
)

const fixtureTwo = `[
 {"utc_offset_seconds":3600,"current":{"temperature_2m":39.9,"apparent_temperature":35.7,"weather_code":2,"is_day":0,"wind_speed_10m":2.0},
  "daily":{"time":["2026-12-08","2026-12-09","2026-12-10"],"weather_code":[45,61,null],"temperature_2m_max":[51.6,48.2,50.0],"temperature_2m_min":[30.4,35.1,33.0],"precipitation_probability_max":[0,80,10]},
  "hourly":{"time":["2026-12-08T18:00","2026-12-08T19:00","2026-12-08T20:00","2026-12-08T21:00","2026-12-08T22:00","2026-12-08T23:00","2026-12-09T00:00","2026-12-09T01:00"],
   "temperature_2m":[41.2,40.1,39.0,37.6,null,36.4,35.9,35.0],"precipitation_probability":[0,5,null,20,30,45,70,90],
   "weather_code":[2,2,3,61,61,63,null,63],"is_day":[0,0,0,0,0,0,0,0]}},
 {"utc_offset_seconds":-25200,"current":{"temperature_2m":28.2,"apparent_temperature":20.1,"weather_code":73,"is_day":1,"wind_speed_10m":9.5},
  "daily":{"time":["2026-12-08"],"weather_code":[73],"temperature_2m_max":[33.0],"temperature_2m_min":[21.4],"precipitation_probability_max":[null]}}
]`

var twoCities = []City{{Name: "Rome", Lat: 41.89, Lon: 12.48}, {Name: "Salt Lake City", Lat: 40.76, Lon: -111.89}}

func TestParseForecast(t *testing.T) {
	got, err := parseForecast([]byte(fixtureTwo), twoCities)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].City.Name != "Rome" || got[0].Code != 2 || got[0].IsDay || got[0].High != 51.6 || got[0].RainChance != 0 {
		t.Errorf("rome parsed wrong: %+v", got[0])
	}
	if len(got[0].Days) != 2 || got[0].Days[0].Code != 61 || got[0].Days[0].RainChance != 80 || got[0].Days[1].Code != -1 {
		t.Errorf("rome days parsed wrong: %+v", got[0].Days)
	}
	if len(got[1].Days) != 0 {
		t.Errorf("slc should have no days after today: %+v", got[1].Days)
	}
	if got[1].UTCOffsetSecs != -25200 || !got[1].IsDay || got[1].RainChance != -1 {
		t.Errorf("slc parsed wrong: %+v", got[1])
	}
}

func TestParseForecastSingleObject(t *testing.T) {
	one := strings.TrimSpace(fixtureTwo)
	one = one[1 : strings.Index(one, "},\n {")+1] // first object only
	got, err := parseForecast([]byte(one), twoCities[:1])
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestParseForecastCountMismatch(t *testing.T) {
	if _, err := parseForecast([]byte(fixtureTwo), twoCities[:1]); err == nil {
		t.Fatal("expected an error when Open-Meteo returns a different number of locations")
	}
}

func TestBuildForecastURL(t *testing.T) {
	u := buildForecastURL("https://x/v1/forecast", twoCities, "celsius")
	for _, want := range []string{"latitude=41.8900%2C40.7600", "longitude=12.4800%2C-111.8900", "temperature_unit=celsius", "timezone=auto"} {
		if !strings.Contains(u, want) {
			t.Errorf("url %q missing %q", u, want)
		}
	}
}

func TestRenderWeather(t *testing.T) {
	cw, _ := parseForecast([]byte(fixtureTwo), twoCities)
	now := time.Date(2026, 12, 8, 19, 0, 0, 0, time.UTC)
	snap := &Snapshot{Cities: cw, FetchedAt: now.Add(-5 * time.Minute), Units: "fahrenheit"}
	html := renderWeather(snap, nil, -1, now)
	for _, want := range []string{"ROME", "SALT LAKE CITY", "20:00", "12:00", "40&deg;", "Partly cloudy", "Snow", "<svg", "Wed", "Thu", "48&deg;", "35&deg;", "title=\"Light rain\""} {
		if !strings.Contains(html, want) {
			t.Errorf("render missing %q", want)
		}
	}
	if strings.Contains(html, "STALE") {
		t.Error("fresh data marked stale")
	}
	// Unknown rain chance is left out rather than shown as -1%.
	if strings.Contains(html, "-1%") {
		t.Error("unknown rain chance rendered")
	}
	if !strings.Contains(renderWeather(snap, nil, -1, now.Add(time.Hour)), "STALE") {
		t.Error("old data not marked stale")
	}
}

func TestParseHourly(t *testing.T) {
	got, _ := parseForecast([]byte(fixtureTwo), twoCities)
	h := got[0].Hours
	// The hour with no temperature (22:00) is dropped.
	if len(h) != 7 || h[0].Time != "2026-12-08T18:00" || h[0].Temp != 41.2 || h[2].RainChance != -1 || h[4].Time != "2026-12-08T23:00" || h[5].Code != -1 || h[0].IsDay {
		t.Errorf("hours parsed wrong: %+v", h)
	}
	if len(got[1].Hours) != 0 {
		t.Errorf("slc has no hourly block: %+v", got[1].Hours)
	}
}

func TestRenderHourly(t *testing.T) {
	cw, _ := parseForecast([]byte(fixtureTwo), twoCities)
	now := time.Date(2026, 12, 8, 18, 30, 0, 0, time.UTC) // 19:30 in Rome (UTC+1)
	snap := &Snapshot{Cities: cw, FetchedAt: now.Add(-5 * time.Minute)}
	html := renderWeather(snap, nil, 0, now)
	for _, want := range []string{`class="hourly"`, `data-action="weather-close"`, "ROME", "19:30", "<polyline", "NOW", "WED", "90%", "40&#176;"} {
		if !strings.Contains(html, want) {
			t.Errorf("hourly render missing %q", want)
		}
	}
	// It starts at the current hour, so 18:00's 41 degrees is gone.
	if strings.Contains(html, "41&#176;") {
		t.Error("past hour shown")
	}
	if strings.Contains(html, "SALT LAKE") || strings.Contains(html, `class="tile"`) {
		t.Error("hourly view should show one city only")
	}
	// An out-of-range city falls back to the grid; tiles carry their tap action.
	grid := renderWeather(snap, nil, 7, now)
	if !strings.Contains(grid, `data-action="weather-open:1"`) {
		t.Error("grid tiles missing weather-open action")
	}
	if !strings.Contains(renderWeather(snap, nil, 1, now), "No hourly forecast") {
		t.Error("city without hours should say so")
	}
}

func TestRenderWeatherNoData(t *testing.T) {
	if !strings.Contains(renderWeather(nil, nil, -1, time.Now()), "Waiting") {
		t.Error("expected waiting message")
	}
}

func TestDescribeWMOCoversAllCodes(t *testing.T) {
	for _, c := range []int{0, 1, 2, 3, 45, 48, 51, 53, 55, 56, 57, 61, 63, 65, 66, 67, 71, 73, 75, 77, 80, 81, 82, 85, 86, 95, 96, 99} {
		if label, _ := describeWMO(c); label == "Unknown" {
			t.Errorf("code %d unmapped", c)
		}
	}
}
