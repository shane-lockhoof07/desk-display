// desk-display: a smart desk display for an old phone (IE11 Mobile on Windows Phone 8.1).
//
// The phone opens /display, a plain ES5 page that polls /api/display. The server
// does the work: it fetches data and renders each card's HTML.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed web
var webFS embed.FS

type Config struct {
	Units  string `json:"units"` // "fahrenheit" or "celsius"
	Cities []City `json:"cities"`
}

var defaultConfig = Config{
	Units: "fahrenheit",
	Cities: []City{
		{Name: "Rome", Lat: 41.8933, Lon: 12.4829},
		{Name: "Paris", Lat: 48.8534, Lon: 2.3488},
		{Name: "Austin", Lat: 30.2672, Lon: -97.7431},
		{Name: "Salt Lake City", Lat: 40.7608, Lon: -111.8910},
	},
}

func loadConfig(path string) (Config, error) {
	if path == "" {
		return defaultConfig, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return Config{}, err
	}
	if c.Units == "" {
		c.Units = "fahrenheit"
	}
	if c.Units != "fahrenheit" && c.Units != "celsius" {
		return Config{}, fmt.Errorf("units must be fahrenheit or celsius")
	}
	if len(c.Cities) == 0 {
		return Config{}, fmt.Errorf("config has no cities")
	}
	return c, nil
}

// pollLog remembers when the display last polled, to spot sleeps or reloads.
type pollLog struct {
	mu            sync.Mutex
	times         []time.Time
	sessions      map[string]time.Time
	lastClient    map[string]string // what the page measured (viewport, vh, full screen)
	clientHistory []map[string]string
}

func (p *pollLog) add(session string, client map[string]string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// Keep the last 10 distinct measurements, so a full-screen state is still
	// visible after leaving full screen.
	key := client["vp"] + client["vh100"] + client["fs"] + client["rem"]
	if p.lastClient == nil || p.lastClient["vp"]+p.lastClient["vh100"]+p.lastClient["fs"]+p.lastClient["rem"] != key {
		p.clientHistory = append(p.clientHistory, client)
		if len(p.clientHistory) > 10 {
			p.clientHistory = p.clientHistory[1:]
		}
	}
	p.lastClient = client
	p.times = append(p.times, time.Now())
	if len(p.times) > 20000 {
		p.times = p.times[len(p.times)-20000:]
	}
	if p.sessions == nil {
		p.sessions = map[string]time.Time{}
	}
	if _, ok := p.sessions[session]; !ok && session != "" {
		p.sessions[session] = time.Now()
	}
}

type statusGap struct {
	From, To string
	Seconds  int
}

func (p *pollLog) status() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := map[string]any{"polls": len(p.times), "pageLoads": len(p.sessions), "clientSizes": p.clientHistory}
	if len(p.times) > 0 {
		last := p.times[len(p.times)-1]
		out["lastPoll"] = last.Format(time.RFC3339)
		out["secondsSinceLastPoll"] = int(time.Since(last).Seconds())
	}
	gaps := []statusGap{}
	for i := 1; i < len(p.times); i++ {
		if d := p.times[i].Sub(p.times[i-1]); d > 60*time.Second {
			gaps = append(gaps, statusGap{p.times[i-1].Format(time.RFC3339), p.times[i].Format(time.RFC3339), int(d.Seconds())})
		}
	}
	out["gapsOver60s"] = gaps
	return out
}

func noStore(w http.ResponseWriter) {
	// IE caches XHR GETs aggressively; forbid it everywhere.
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
}

func main() {
	addr := envOr("DESK_ADDR", ":8100")
	cfg, err := loadConfig(os.Getenv("DESK_CONFIG"))
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	web, _ := fs.Sub(webFS, "web")
	displayHTML, _ := fs.ReadFile(web, "display.html")
	displayJS, _ := fs.ReadFile(web, "display.js")
	displayCSS, _ := fs.ReadFile(web, "display.css")
	// When the page assets or the card markup change, open displays reload themselves.
	appVersion := shortHash(displayHTML, displayJS, displayCSS, []byte(focusTmpl.Tree.Root.String()), []byte(weatherTmpl.Tree.Root.String()), []byte(hourlyTmpl.Tree.Root.String()), []byte(robotSVG))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store := NewWeatherStore(cfg.Cities, cfg.Units)
	go store.Run(ctx)
	polls := &pollLog{}
	// The display stays on the screen you chose (swipe to change). Set
	// DESK_ROTATE_SECONDS (at least 5) to rotate through the screens instead.
	var period time.Duration
	if v := os.Getenv("DESK_ROTATE_SECONDS"); v != "" {
		if s, err := time.ParseDuration(v + "s"); err == nil && s >= 5*time.Second {
			period = s
		}
	}
	// Homelab screens read moon-base's status API (the api Service's fixed
	// ClusterIP, reachable from the node). DESK_MOONBASE=off hides them.
	var moon *MoonStore
	if src := envOr("DESK_MOONBASE", "http://10.43.77.77:8080/api/status"); src != "off" {
		moon = NewMoonStore(src)
		go moon.Run(ctx)
	}
	display := NewDisplay(store, moon, period, time.Now())
	// The to-do pane reads Vikunja (its NodePort on this host). It needs an API
	// token (DESK_VIKUNJA_TOKEN), which stays on this server; without one the
	// pane says Vikunja isn't connected. file:<path> reads a sample instead.
	if src := envOr("DESK_VIKUNJA", "http://127.0.0.1:30456"); src != "off" {
		token := os.Getenv("DESK_VIKUNJA_TOKEN")
		if strings.HasPrefix(src, "file:") || token != "" {
			todo := NewTodoStore(src, token)
			go todo.Run(ctx)
			display.AddTodo(todo)
		}
	}
	// The AI jobs screen reads model-hub's summary (its api Service's fixed
	// ClusterIP). DESK_MODELHUB=off hides it; file:<path> reads a sample.
	// The token stays on this server and never reaches the phone.
	if src := envOr("DESK_MODELHUB", "http://10.43.77.79:8080"); src != "off" {
		hub := NewHubStore(src, os.Getenv("DESK_MODELHUB_TOKEN"))
		go hub.Run(ctx)
		display.AddHub(hub)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/display", http.StatusFound)
	})
	mux.HandleFunc("GET /display", func(w http.ResponseWriter, r *http.Request) {
		noStore(w)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(displayHTML)
	})
	mux.Handle("GET /static/", http.StripPrefix("/static/", noStoreHandler(http.FileServerFS(web))))
	mux.HandleFunc("GET /api/display", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		client := map[string]string{"at": time.Now().Format(time.RFC3339)}
		for _, k := range []string{"vp", "vh100", "fs", "rem"} {
			if v := q.Get(k); len(v) <= 32 {
				client[k] = v
			}
		}
		polls.add(q.Get("session"), client)
		writeDisplay(w, display, appVersion)
	})
	// Taps and swipes from the phone. Unauthenticated: LAN/tailnet only for now.
	mux.HandleFunc("POST /api/action", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Action string `json:"action"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if err := display.Action(body.Action, time.Now()); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeDisplay(w, display, appVersion)
	})
	// Read-only: render one screen without touching the rotation.
	mux.HandleFunc("GET /api/preview", func(w http.ResponseWriter, r *http.Request) {
		c, ok := display.Preview(r.URL.Query().Get("screen"), time.Now())
		if !ok {
			http.Error(w, "unknown screen", http.StatusNotFound)
			return
		}
		noStore(w)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(c)
	})
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		snap, ferr := store.Latest()
		st := polls.status()
		st["app"] = appVersion
		if snap != nil {
			st["weatherFetchedAt"] = snap.FetchedAt.Format(time.RFC3339)
		}
		if ferr != nil {
			st["weatherError"] = ferr.Error()
		}
		noStore(w)
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.Encode(st)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })

	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()
	log.Printf("desk-display %s listening on %s (%d cities, %s)", appVersion, addr, len(cfg.Cities), cfg.Units)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func writeDisplay(w http.ResponseWriter, d *Display, appVersion string) {
	now := time.Now()
	_, offset := now.Zone()
	noStore(w)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"app":           appVersion,
		"serverEpochMs": now.UnixMilli(),
		"utcOffsetMin":  offset / 60,
		"card":          d.Card(now),
	})
}

func noStoreHandler(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		noStore(w)
		h.ServeHTTP(w, r)
	})
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
