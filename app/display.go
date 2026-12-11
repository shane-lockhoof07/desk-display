package main

import (
	"bytes"
	"fmt"
	"html/template"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Screens in rotation order.
const (
	screenWeather = "weather"
	screenFocus   = "focus"
	screenMoon    = "moon"
	screenLab     = "lab"
	screenAI      = "ai"
)

// Left half of the focus screen.
const (
	leftClock = "clock"
	leftTimer = "timer"
)

// Display holds everything the phone shows: which screen is up, the timer and
// the clock/timer toggle. All state is in memory for now.
type Display struct {
	weather *WeatherStore
	moon    *MoonStore    // nil: no homelab screens
	hub     *HubStore     // nil: no AI screen
	todo    *TodoStore    // nil: Vikunja not connected
	period  time.Duration // how long each screen shows before rotating; 0 = never rotate

	mu         sync.Mutex
	screens    []string
	idx        int
	shownSince time.Time
	left       string
	pomo       *Pomodoro
	todoTab    int64 // Vikunja project shown in the to-do pane; 0 = All
	city       int   // weather city shown hour by hour; -1 = the 2x2 grid
}

func NewDisplay(weather *WeatherStore, moon *MoonStore, period time.Duration, now time.Time) *Display {
	screens := []string{screenWeather, screenFocus}
	if moon != nil {
		screens = append(screens, screenMoon, screenLab)
	}
	return &Display{
		weather:    weather,
		moon:       moon,
		period:     period,
		screens:    screens,
		shownSince: now,
		left:       leftClock,
		pomo:       NewPomodoro(),
		city:       -1,
	}
}

// AddHub adds the AI jobs screen, read from model-hub.
func (d *Display) AddHub(h *HubStore) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hub = h
	d.screens = append(d.screens, screenAI)
}

// AddTodo puts the Vikunja to-do list in the focus screen's right half.
func (d *Display) AddTodo(t *TodoStore) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.todo = t
}

// pinned: a running or paused timer keeps the focus screen up.
func (d *Display) pinned() bool {
	return d.screens[d.idx] == screenFocus && !d.pomo.Idle()
}

// rotate moves to the next screen when the current one has had its time.
func (d *Display) rotate(now time.Time) {
	d.pomo.Advance(now)
	if d.pinned() {
		d.shownSince = now // the full period starts again once unpinned
		return
	}
	if d.period > 0 && now.Sub(d.shownSince) >= d.period {
		d.idx = (d.idx + 1) % len(d.screens)
		d.shownSince = now
		d.city = -1
	}
}

func (d *Display) show(i int, now time.Time) {
	n := len(d.screens)
	d.idx = ((i % n) + n) % n
	d.shownSince = now
	d.city = -1 // leaving the weather screen folds an open city back into the grid
}

// Action applies a tap or swipe from the phone (or later, the control page).
func (d *Display) Action(action string, now time.Time) error {
	// AI screen taps call model-hub, so they run outside the display lock.
	if strings.HasPrefix(action, "ai-") {
		return d.aiAction(action, now)
	}
	if strings.HasPrefix(action, "todo-") {
		return d.todoAction(action, now)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pomo.Advance(now)
	switch action {
	case "next":
		d.show(d.idx+1, now)
	case "prev":
		d.show(d.idx-1, now)
	case "toggle-left":
		if d.left == leftClock {
			d.left = leftTimer
		} else {
			d.left = leftClock
		}
		d.shownSince = now
	case "pomo-start", "pomo-pause", "pomo-resume", "pomo-reset", "pomo-skip",
		"pomo-focus-up", "pomo-focus-down", "pomo-break-up", "pomo-break-down":
		d.left = leftTimer
		d.shownSince = now
		return d.pomo.Do(action[len("pomo-"):], now)
	case "weather-close":
		d.city = -1
		d.shownSince = now
	default:
		if idText, ok := strings.CutPrefix(action, "weather-open:"); ok {
			i, err := strconv.Atoi(idText)
			if err != nil || i < 0 || i >= len(d.weather.cities) {
				return fmt.Errorf("unknown action %q", action)
			}
			d.city = i
			d.shownSince = now
			return nil
		}
		return fmt.Errorf("unknown action %q", action)
	}
	return nil
}

// aiAction: ai-run-now, ai-rerun-local:<id> or ai-rerun-cloud:<id>.
func (d *Display) aiAction(action string, now time.Time) error {
	if d.hub == nil {
		return fmt.Errorf("no AI screen")
	}
	if action == "ai-run-now" {
		d.hub.RunNow(now)
		return nil
	}
	rest, ok := strings.CutPrefix(action, "ai-rerun-")
	where, idText, ok2 := strings.Cut(rest, ":")
	id, err := strconv.ParseInt(idText, 10, 64)
	if !ok || !ok2 || err != nil || id <= 0 || (where != "local" && where != "cloud") {
		return fmt.Errorf("unknown action %q", action)
	}
	d.hub.Rerun(id, where, now)
	return nil
}

// todoAction: todo-tab:<project id> (0 = All), todo-done:<task id> or
// todo-undo:<task id>. Ticks call Vikunja, so they run outside the lock.
func (d *Display) todoAction(action string, now time.Time) error {
	kind, idText, _ := strings.Cut(strings.TrimPrefix(action, "todo-"), ":")
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || id < 0 || d.todo == nil {
		return fmt.Errorf("unknown action %q", action)
	}
	switch {
	case kind == "tab":
		d.mu.Lock()
		d.todoTab = id
		d.mu.Unlock()
	case kind == "done" && id > 0:
		d.todo.SetDone(id, true, now)
	case kind == "undo" && id > 0:
		d.todo.SetDone(id, false, now)
	default:
		return fmt.Errorf("unknown action %q", action)
	}
	return nil
}

// Card is one screen's worth of HTML for the phone.
type Card struct {
	Type        string `json:"type"`
	Version     string `json:"version"`
	HTML        string `json:"html"`
	ScreenIndex int    `json:"screenIndex"`
	ScreenCount int    `json:"screenCount"`
	NextPollMs  int64  `json:"nextPollMs"`
	// Patched into the current HTML on every poll without a redraw.
	Values map[string]string `json:"values,omitempty"`
	Widths map[string]string `json:"widths,omitempty"`
}

const maxPoll = 15 * time.Second

func (d *Display) Card(now time.Time) Card {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.rotate(now)
	return d.card(d.idx, now)
}

// Preview renders a screen by name without changing what the phone shows.
func (d *Display) Preview(screen string, now time.Time) (Card, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pomo.Advance(now)
	for i, s := range d.screens {
		if s == screen {
			return d.card(i, now), true
		}
	}
	return Card{}, false
}

func (d *Display) card(idx int, now time.Time) Card {
	c := Card{Type: d.screens[idx], ScreenIndex: idx, ScreenCount: len(d.screens)}
	switch c.Type {
	case screenFocus:
		todoView := TodoView{}
		if d.todo != nil {
			todoView = d.todo.View(now)
		}
		todoHTML, todoVer, tab := renderTodo(todoView, d.todoTab, now)
		d.todoTab = tab
		c.HTML = renderFocus(d.left, d.pomo, todoHTML, now)
		c.Version = "focus|" + d.left + "|" + d.pomo.Version() + "|" + todoVer
	case screenMoon, screenLab:
		doc, fetched, err := d.moon.Latest()
		var live liveValues
		if c.Type == screenMoon {
			c.HTML, c.Version, live = renderMoon(doc, err, now)
		} else {
			c.HTML, c.Version, live = renderLabInfo(doc, err, fetched, now)
		}
		if doc == nil && err != nil {
			c.Version += err.Error()
		}
		c.Values, c.Widths = live.Values, live.Widths
	case screenAI:
		var live liveValues
		c.HTML, c.Version, live = renderAI(d.hub.View(now), now)
		c.Values, c.Widths = live.Values, live.Widths
	default:
		snap, ferr := d.weather.Latest()
		c.HTML = renderWeather(snap, ferr, d.city, now)
		c.Version = "weather|none"
		if snap != nil {
			c.Version = "weather|" + snap.FetchedAt.String() + fmt.Sprint(now.Sub(snap.FetchedAt) > 30*time.Minute)
			if d.city >= 0 {
				// The hourly view starts at the current hour; half-hour steps cover
				// cities with a :30 offset.
				c.Version += fmt.Sprintf("|city%d|%d", d.city, now.Unix()/1800)
			}
		} else if ferr != nil {
			c.Version = "weather|" + ferr.Error()
		}
	}
	c.Version = shortHash([]byte(c.Version))

	// Poll again when something is due: a rotation, or the timer's phase end.
	next := maxPoll
	if d.period > 0 && !d.pinned() {
		next = min(next, d.period-now.Sub(d.shownSince))
	}
	if c.Type == screenAI && d.hub.Active(now) {
		next = min(next, hubPollActive) // reruns move along quickly
	}
	if c.Type == screenFocus && d.todo != nil {
		if left, ok := d.todo.NextChange(now); ok {
			next = min(next, left+300*time.Millisecond) // a struck task drops off
		}
	}
	if d.pomo.Running {
		next = min(next, d.pomo.EndsAt.Sub(now)+300*time.Millisecond)
	}
	c.NextPollMs = max(next, time.Second).Milliseconds()
	return c
}

// ---------- focus screen rendering ----------

type focusView struct {
	Left      string
	Phase     string // label, e.g. "FOCUS 2 OF 4"
	PhaseKey  string // focus, short or long (CSS class)
	Running   bool
	Idle      bool
	EndsAtMs  int64         // when running
	TotalMs   int64         // length of the phase, for the progress bar
	LeftText  string        // mm:ss, server's view (paused or idle)
	ProgressP int           // percent done, server's view
	Mini      string        // one-line timer status shown under the clock
	Todo      template.HTML // the to-do pane, rendered by renderTodo
	FocusMin  int
	BreakMin  int
}

func mmss(d time.Duration) string {
	s := int((d + 999*time.Millisecond) / time.Second) // round up, so 0:00 means done
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

func renderFocus(left string, p *Pomodoro, todoHTML string, now time.Time) string {
	total := p.dur(p.Phase)
	remaining := p.TimeLeft(now)
	v := focusView{
		Todo:     template.HTML(todoHTML),
		Left:     left,
		Running:  p.Running,
		Idle:     p.Idle(),
		TotalMs:  total.Milliseconds(),
		LeftText: mmss(remaining),
		PhaseKey: p.Phase,
		FocusMin: int(p.FocusDur / time.Minute),
		BreakMin: int(p.ShortDur / time.Minute),
	}
	if total > 0 {
		v.ProgressP = int(100 * (total - remaining) / total)
	}
	if p.Running {
		v.EndsAtMs = p.EndsAt.UnixMilli()
	}
	switch p.Phase {
	case phaseFocus:
		n := 1
		if p.LongEvery > 0 {
			n = p.Completed%p.LongEvery + 1
		}
		v.Phase = fmt.Sprintf("FOCUS %d OF %d", n, p.LongEvery)
	case phaseShort:
		v.Phase = "SHORT BREAK"
	case phaseLong:
		v.Phase = "LONG BREAK"
	}
	if !v.Idle {
		state := "left"
		if !p.Running {
			state = "paused"
		}
		v.Mini = template.HTMLEscapeString(v.Phase) + " &middot; " + state
	}
	var buf bytes.Buffer
	if err := focusTmpl.Execute(&buf, v); err != nil {
		return `<div class="msg">render error</div>`
	}
	return buf.String()
}

var focusTmpl = template.Must(template.New("focus").Funcs(template.FuncMap{
	"safe": func(s string) template.HTML { return template.HTML(s) },
}).Parse(`<div class="focus">
<div class="pane left t-{{.PhaseKey}}">
{{- if eq .Left "clock"}}
  <div class="vcenter"><div class="vinner">
    <div class="flipclock" data-flipclock="1"><div class="flip" data-flip="h"><div class="h t"><span><b></b></span></div><div class="h b"><span><b></b></span></div><div class="h t flap ft"><span><b></b></span></div><div class="h b flap fb"><span><b></b></span></div><div class="line"></div><div class="pin l"></div><div class="pin r"></div></div><div class="flip" data-flip="m"><div class="h t"><span><b></b></span></div><div class="h b"><span><b></b></span></div><div class="h t flap ft"><span><b></b></span></div><div class="h b flap fb"><span><b></b></span></div><div class="line"></div><div class="pin l"></div><div class="pin r"></div></div></div>
    <div class="ldate" data-clock="date"></div>
    {{- if .Mini}}
    <div class="mini">{{safe .Mini}} <b {{if .Running}}data-end="{{.EndsAtMs}}"{{end}}>{{.LeftText}}</b></div>
    {{- end}}
  </div></div>
  <div class="toggle" data-action="toggle-left">POMODORO</div>
{{- else}}
  <div class="toggle" data-action="toggle-left">CLOCK</div>
  <div class="phase ph-{{.PhaseKey}}">{{.Phase}}</div>
  <div class="count{{if not .Running}}{{if not .Idle}} paused{{end}}{{end}}" {{if .Running}}data-end="{{.EndsAtMs}}"{{end}}>{{.LeftText}}</div>
  {{- if .Idle}}
  <div class="adj">
    <div class="adj-g"><div class="adj-l">FOCUS</div><span class="sb" data-action="pomo-focus-down">&minus;</span><span class="adj-v">{{.FocusMin}}</span><span class="sb" data-action="pomo-focus-up">+</span></div>
    <div class="adj-g"><div class="adj-l">BREAK</div><span class="sb" data-action="pomo-break-down">&minus;</span><span class="adj-v">{{.BreakMin}}</span><span class="sb" data-action="pomo-break-up">+</span></div>
  </div>
  {{- else}}
  <div class="bar"><div class="fill" style="width:{{.ProgressP}}%" {{if .Running}}data-bar-end="{{.EndsAtMs}}" data-bar-total="{{.TotalMs}}"{{end}}></div></div>
  {{- end}}
  <div class="btns">
    {{- if .Running}}<div class="btn primary" data-action="pomo-pause">Pause</div>
    {{- else if .Idle}}<div class="btn primary" data-action="pomo-start">Start</div>
    {{- else}}<div class="btn primary" data-action="pomo-resume">Resume</div>{{end}}
    <div class="btn" data-action="pomo-reset">Reset</div>
    <div class="btn" data-action="pomo-skip">Skip</div>
  </div>
{{- end}}
</div>
{{.Todo}}
</div>`))
