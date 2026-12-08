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
}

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
		Max        []float64 `json:"temperature_2m_max"`
		Min        []float64 `json:"temperature_2m_min"`
		RainChance []*int    `json:"precipitation_probability_max"`
	} `json:"daily"`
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
	q.Set("daily", "temperature_2m_max,temperature_2m_min,precipitation_probability_max")
	q.Set("temperature_unit", units)
	q.Set("wind_speed_unit", "mph")
	q.Set("timezone", "auto")
	q.Set("forecast_days", "1")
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
		if len(l.Daily.Max) > 0 {
			w.High = l.Daily.Max[0]
		}
		if len(l.Daily.Min) > 0 {
			w.Low = l.Daily.Min[0]
		}
		if len(l.Daily.RainChance) > 0 && l.Daily.RainChance[0] != nil {
			w.RainChance = *l.Daily.RainChance[0]
		}
		out[i] = w
	}
	return out, nil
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
