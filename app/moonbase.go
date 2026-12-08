package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// The parts of moon-base's GET /api/status document that the desk display uses.
// See moon-base api/internal/status/status.go for the full contract.
type MBDoc struct {
	GeneratedAt string     `json:"generatedAt"`
	Host        MBHost     `json:"host"`
	Apps        []MBApp    `json:"apps"`
	Drives      []MBDrive  `json:"drives"`
	Volumes     []MBVolume `json:"volumes"`
	Demo        bool       `json:"demo"`
}

type MBHost struct {
	Name     string   `json:"name"`
	TempC    *float64 `json:"tempC"`
	MemPct   *float64 `json:"memPct"`
	DiskPct  *float64 `json:"diskPct"`
	Uptime   *string  `json:"uptime"`
	Level    string   `json:"level"` // OK, WARN, CRIT, ...
	Problems []string `json:"problems"`
}

type MBApp struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	State     string `json:"state"` // RUNNING, DEGRADED, DOWN, OFFLINE
	Color     int    `json:"color"`
	Detail    string `json:"detail"`
	Source    string `json:"source"`
	Restarts  int    `json:"restarts"`
}

type MBSmart struct {
	Passed bool   `json:"passed"`
	TempC  *int64 `json:"tempC"`
}

type MBDrive struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	State   string   `json:"state"` // OK, DEGRADED, CRIT, DOWN
	UsedPct *float64 `json:"usedPct"`
	FreeGB  *float64 `json:"freeGB"`
	TotalGB *float64 `json:"totalGB"`
	Detail  string   `json:"detail"`
	Smart   *MBSmart `json:"smart"`
}

type MBVolume struct {
	Name       string   `json:"name"`
	Namespace  string   `json:"namespace"`
	State      string   `json:"state"`
	Phase      string   `json:"phase"`
	CapacityGi *float64 `json:"capacityGi"`
}

// MoonStore polls moon-base and keeps the latest document.
// A source starting with "file:" reads a local JSON file (for development).
type MoonStore struct {
	source string
	client *http.Client

	mu      sync.RWMutex
	doc     *MBDoc
	fetched time.Time
	lastErr error
}

func NewMoonStore(source string) *MoonStore {
	return &MoonStore{source: source, client: &http.Client{Timeout: 8 * time.Second}}
}

func (s *MoonStore) Latest() (*MBDoc, time.Time, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.doc, s.fetched, s.lastErr
}

func (s *MoonStore) read(ctx context.Context) ([]byte, error) {
	if path, ok := strings.CutPrefix(s.source, "file:"); ok {
		return os.ReadFile(path)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.source, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("moon-base status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 2<<20))
}

func (s *MoonStore) fetch(ctx context.Context) error {
	body, err := s.read(ctx)
	if err != nil {
		return err
	}
	var d MBDoc
	if err := json.Unmarshal(body, &d); err != nil {
		return fmt.Errorf("moon-base: %w", err)
	}
	s.mu.Lock()
	s.doc, s.fetched, s.lastErr = &d, time.Now(), nil
	s.mu.Unlock()
	return nil
}

// Run refreshes every 15 seconds, the collector's own cadence.
func (s *MoonStore) Run(ctx context.Context) {
	for {
		if err := s.fetch(ctx); err != nil {
			log.Printf("moon-base: %v", err)
			s.mu.Lock()
			s.lastErr = err
			s.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(15 * time.Second):
		}
	}
}

// ---------- helpers shared by both homelab screens ----------

// nsGroup is one namespace: a habitat on the moon, a row on the info screen.
type nsGroup struct {
	Name    string
	Color   string // CSS hex
	Apps    []MBApp
	Volumes []MBVolume
	Worst   string // the group's most serious app state
	Running int
}

// stateRank orders app states by how much attention they need.
func stateRank(s string) int {
	switch s {
	case "DOWN":
		return 3
	case "DEGRADED":
		return 2
	case "RUNNING":
		return 1
	}
	return 0 // OFFLINE: scaled to zero on purpose
}

func groupApps(d *MBDoc) []nsGroup {
	idx := map[string]int{}
	var out []nsGroup
	for _, a := range d.Apps {
		i, ok := idx[a.Namespace]
		if !ok {
			i = len(out)
			idx[a.Namespace] = i
			out = append(out, nsGroup{Name: a.Namespace, Color: fmt.Sprintf("#%06x", a.Color&0xffffff), Worst: "OFFLINE"})
		}
		g := &out[i]
		g.Apps = append(g.Apps, a)
		if a.State == "RUNNING" {
			g.Running++
		}
		if stateRank(a.State) > stateRank(g.Worst) {
			g.Worst = a.State
		}
	}
	for _, v := range d.Volumes {
		if i, ok := idx[v.Namespace]; ok {
			out[i].Volumes = append(out[i].Volumes, v)
		}
	}
	return out
}

// issues lists what needs attention, most serious first: host problems,
// then apps that are DOWN or DEGRADED, then drives that are not OK.
func issues(d *MBDoc) []string {
	var crit, warn []string
	crit = append(crit, d.Host.Problems...)
	for _, a := range d.Apps {
		label := a.Namespace + "/" + a.Name
		if a.Namespace == a.Name {
			label = a.Name
		}
		switch a.State {
		case "DOWN":
			crit = append(crit, label+" is down"+suffix(a.Detail))
		case "DEGRADED":
			warn = append(warn, label+" degraded"+suffix(a.Detail))
		}
	}
	for _, dr := range d.Drives {
		switch dr.State {
		case "CRIT", "DOWN":
			crit = append(crit, dr.Name+" "+strings.ToLower(dr.State)+suffix(dr.Detail))
		case "DEGRADED":
			warn = append(warn, dr.Name+" needs attention"+suffix(dr.Detail))
		}
	}
	return append(crit, warn...)
}

func suffix(detail string) string {
	if detail == "" {
		return ""
	}
	return ": " + detail
}

func fmtPct(p *float64) string {
	if p == nil {
		return "--"
	}
	return fmt.Sprintf("%.0f%%", *p)
}

func fmtTemp(t *float64) string {
	if t == nil {
		return "--"
	}
	return fmt.Sprintf("%.0f°C", *t)
}

func fmtGB(gb *float64) string {
	if gb == nil {
		return "--"
	}
	if *gb >= 1000 {
		return fmt.Sprintf("%.2f TB", *gb/1000)
	}
	return fmt.Sprintf("%.0f GB", *gb)
}

func pctWidth(p *float64) string {
	if p == nil {
		return "0"
	}
	return fmt.Sprintf("%.1f", min(max(*p, 0), 100))
}

// level for a host reading against moon-base's default thresholds.
func readingLevel(v *float64, warn, crit float64) string {
	switch {
	case v == nil:
		return "unk"
	case *v >= crit:
		return "crit"
	case *v >= warn:
		return "warn"
	}
	return "ok"
}
