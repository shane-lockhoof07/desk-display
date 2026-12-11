package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// City is one tile on the weather card.
type City struct {
	Name string  `json:"name"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
}

// CityWeather is what the card needs for one city.
type CityWeather struct {
	City          City
	TempNow       float64
	FeelsLike     float64
	Code          int
	IsDay         bool
	WindSpeed     float64
	High, Low     float64
	RainChance    int
	UTCOffsetSecs int
	Days          []DayForecast  // the days after today, up to forecastDays
	Hours         []HourForecast // hour by hour from midnight today, in local time
}

// HourForecast is one hour in the expanded city view.
type HourForecast struct {
	Time       string // YYYY-MM-DDTHH:MM in the city's own time zone
	Temp       float64
	RainChance int // -1 when unknown
	Code       int // -1 when unknown
	IsDay      bool
}

// DayForecast is one day in the 7-day strip.
type DayForecast struct {
	Date       string // YYYY-MM-DD in the city's own time zone
	Code       int
	High, Low  float64
	RainChance int // -1 when unknown
}

// forecastDays is how many days after today the strip shows.
const forecastDays = 7

// Snapshot is one successful fetch for every city.
type Snapshot struct {
	Cities    []CityWeather
	FetchedAt time.Time
	Units     string // "fahrenheit" or "celsius"
}

// openMeteoLocation mirrors the parts of one Open-Meteo forecast response we use.
type openMeteoLocation struct {
	UTCOffsetSeconds int `json:"utc_offset_seconds"`
	Current          struct {
		Temperature float64 `json:"temperature_2m"`
		Apparent    float64 `json:"apparent_temperature"`
		WeatherCode int     `json:"weather_code"`
		IsDay       int     `json:"is_day"`
		WindSpeed   float64 `json:"wind_speed_10m"`
	} `json:"current"`
	Daily struct {
		Time       []string  `json:"time"`
		Code       []*int    `json:"weather_code"`
		Max        []float64 `json:"temperature_2m_max"`
		Min        []float64 `json:"temperature_2m_min"`
		RainChance []*int    `json:"precipitation_probability_max"`
	} `json:"daily"`
	Hourly struct {
		Time       []string   `json:"time"`
		Temp       []*float64 `json:"temperature_2m"`
		RainChance []*int     `json:"precipitation_probability"`
		Code       []*int     `json:"weather_code"`
		IsDay      []*int     `json:"is_day"`
	} `json:"hourly"`
}

const openMeteoBase = "https://api.open-meteo.com/v1/forecast"

func buildForecastURL(base string, cities []City, units string) string {
	lats := make([]string, len(cities))
	lons := make([]string, len(cities))
	for i, c := range cities {
		lats[i] = strconv.FormatFloat(c.Lat, 'f', 4, 64)
		lons[i] = strconv.FormatFloat(c.Lon, 'f', 4, 64)
	}
	q := url.Values{}
	q.Set("latitude", strings.Join(lats, ","))
	q.Set("longitude", strings.Join(lons, ","))
	q.Set("current", "temperature_2m,apparent_temperature,weather_code,is_day,wind_speed_10m")
	q.Set("hourly", "temperature_2m,precipitation_probability,weather_code,is_day")
	q.Set("daily", "weather_code,temperature_2m_max,temperature_2m_min,precipitation_probability_max")
	q.Set("temperature_unit", units)
	q.Set("wind_speed_unit", "mph")
	q.Set("timezone", "auto")
	q.Set("forecast_days", strconv.Itoa(forecastDays+1)) // today + the strip
	return base + "?" + q.Encode()
}

// parseForecast turns the Open-Meteo body into one CityWeather per city, in order.
// A single location comes back as an object, several as an array.
func parseForecast(body []byte, cities []City) ([]CityWeather, error) {
	var locs []openMeteoLocation
	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "{") {
		var one openMeteoLocation
		if err := json.Unmarshal(body, &one); err != nil {
			return nil, err
		}
		locs = []openMeteoLocation{one}
	} else if err := json.Unmarshal(body, &locs); err != nil {
		return nil, err
	}
	if len(locs) != len(cities) {
		return nil, fmt.Errorf("open-meteo returned %d locations for %d cities", len(locs), len(cities))
	}
	out := make([]CityWeather, len(cities))
	for i, l := range locs {
		w := CityWeather{
			City:          cities[i],
			TempNow:       l.Current.Temperature,
			FeelsLike:     l.Current.Apparent,
			Code:          l.Current.WeatherCode,
			IsDay:         l.Current.IsDay == 1,
			WindSpeed:     l.Current.WindSpeed,
			UTCOffsetSecs: l.UTCOffsetSeconds,
			RainChance:    -1,
		}
		w.Hours = hourlyForecasts(l)
		days := dailyForecasts(l)
		if len(days) > 0 {
			w.High, w.Low, w.RainChance = days[0].High, days[0].Low, days[0].RainChance
			w.Days = days[1:]
			if len(w.Days) > forecastDays {
				w.Days = w.Days[:forecastDays]
			}
		}
		out[i] = w
	}
	return out, nil
}

// dailyForecasts zips Open-Meteo's parallel daily arrays into one entry per day,
// stopping at the shortest array so a partial response cannot index out of range.
func dailyForecasts(l openMeteoLocation) []DayForecast {
	d := l.Daily
	n := min(len(d.Time), len(d.Max), len(d.Min))
	out := make([]DayForecast, 0, n)
	for i := 0; i < n; i++ {
		day := DayForecast{Date: d.Time[i], High: d.Max[i], Low: d.Min[i], Code: -1, RainChance: -1}
		if i < len(d.Code) && d.Code[i] != nil {
			day.Code = *d.Code[i]
		}
		if i < len(d.RainChance) && d.RainChance[i] != nil {
			day.RainChance = *d.RainChance[i]
		}
		out = append(out, day)
	}
	return out
}

// hourlyForecasts zips the hourly arrays the same way. Hours without a
// temperature are dropped.
func hourlyForecasts(l openMeteoLocation) []HourForecast {
	h := l.Hourly
	n := min(len(h.Time), len(h.Temp))
	out := make([]HourForecast, 0, n)
	for i := 0; i < n; i++ {
		if h.Temp[i] == nil {
			continue
		}
		hr := HourForecast{Time: h.Time[i], Temp: *h.Temp[i], RainChance: -1, Code: -1, IsDay: true}
		if i < len(h.RainChance) && h.RainChance[i] != nil {
			hr.RainChance = *h.RainChance[i]
		}
		if i < len(h.Code) && h.Code[i] != nil {
			hr.Code = *h.Code[i]
		}
		if i < len(h.IsDay) && h.IsDay[i] != nil {
			hr.IsDay = *h.IsDay[i] == 1
		}
		out = append(out, hr)
	}
	return out
}

// WeatherStore keeps the latest snapshot and refreshes it in the background.
type WeatherStore struct {
	cities  []City
	units   string
	baseURL string
	client  *http.Client

	mu      sync.RWMutex
	snap    *Snapshot
	lastErr error
}

func NewWeatherStore(cities []City, units string) *WeatherStore {
	return &WeatherStore{
		cities:  cities,
		units:   units,
		baseURL: openMeteoBase,
		client:  &http.Client{Timeout: 15 * time.Second},
	}
}

func (s *WeatherStore) Latest() (*Snapshot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snap, s.lastErr
}

func (s *WeatherStore) fetch(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, buildForecastURL(s.baseURL, s.cities, s.units), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "desk-display/0.1")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("open-meteo status %d", resp.StatusCode)
	}
	var buf strings.Builder
	if _, err := ioCopyLimit(&buf, resp.Body, 1<<20); err != nil {
		return err
	}
	cw, err := parseForecast([]byte(buf.String()), s.cities)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.snap = &Snapshot{Cities: cw, FetchedAt: time.Now(), Units: s.units}
	s.lastErr = nil
	s.mu.Unlock()
	return nil
}

// Run refreshes every 10 minutes, retrying after 1 minute on failure.
func (s *WeatherStore) Run(ctx context.Context) {
	for {
		wait := 10 * time.Minute
		if err := s.fetch(ctx); err != nil {
			log.Printf("weather: %v", err)
			s.mu.Lock()
			s.lastErr = err
			s.mu.Unlock()
			wait = time.Minute
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
