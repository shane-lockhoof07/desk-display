package main

import (
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)

func TestPomodoroCycle(t *testing.T) {
	p := NewPomodoro()
	if !p.Idle() {
		t.Fatal("new timer should be idle")
	}
	p.Do("start", t0)
	if p.TimeLeft(t0.Add(10*time.Minute)) != 15*time.Minute {
		t.Fatalf("time left wrong: %v", p.TimeLeft(t0.Add(10*time.Minute)))
	}
	// Focus ends -> short break starts on its own, timed from the focus end.
	p.Advance(t0.Add(26 * time.Minute))
	if p.Phase != phaseShort || !p.Running || p.Completed != 1 || !p.EndsAt.Equal(t0.Add(30*time.Minute)) {
		t.Fatalf("after focus: %+v", p)
	}
	// Break ends -> next focus waits for a tap.
	p.Advance(t0.Add(31 * time.Minute))
	if p.Phase != phaseFocus || p.Running || !p.Idle() || p.Completed != 1 {
		t.Fatalf("after break: %+v", p)
	}
}

func TestPomodoroLongBreakEveryFourth(t *testing.T) {
	p := NewPomodoro()
	now := t0
	for i := 1; i <= 4; i++ {
		p.Do("start", now)
		now = now.Add(25 * time.Minute)
		p.Advance(now)
		want := phaseShort
		if i == 4 {
			want = phaseLong
		}
		if p.Phase != want {
			t.Fatalf("after focus %d: phase %s, want %s", i, p.Phase, want)
		}
		now = now.Add(p.dur(p.Phase))
		p.Advance(now)
	}
}

func TestPomodoroPauseResume(t *testing.T) {
	p := NewPomodoro()
	p.Do("start", t0)
	p.Do("pause", t0.Add(10*time.Minute))
	// Time stands still while paused.
	if p.TimeLeft(t0.Add(time.Hour)) != 15*time.Minute || p.Idle() {
		t.Fatalf("paused wrong: %+v", p)
	}
	p.Do("resume", t0.Add(time.Hour))
	if !p.EndsAt.Equal(t0.Add(time.Hour + 15*time.Minute)) {
		t.Fatalf("resume end wrong: %v", p.EndsAt)
	}
}

func TestPomodoroSkipAndReset(t *testing.T) {
	p := NewPomodoro()
	p.Do("skip", t0) // skipping an unstarted focus starts its break
	if p.Phase != phaseShort || !p.Running || p.Completed != 1 {
		t.Fatalf("skip focus: %+v", p)
	}
	p.Do("skip", t0.Add(time.Minute)) // skipping the break waits for the next focus
	if !p.Idle() {
		t.Fatalf("skip break: %+v", p)
	}
	p.Do("start", t0.Add(2*time.Minute))
	p.Do("reset", t0.Add(3*time.Minute))
	if !p.Idle() || p.Completed != 0 {
		t.Fatalf("reset: %+v", p)
	}
	if err := p.Do("explode", t0); err == nil {
		t.Fatal("unknown action accepted")
	}
}

func newTestDisplay() *Display {
	return NewDisplay(NewWeatherStore(defaultConfig.Cities, "fahrenheit"), nil, time.Minute, t0)
}

func TestDisplayRotation(t *testing.T) {
	d := newTestDisplay()
	if c := d.Card(t0.Add(30 * time.Second)); c.Type != screenWeather || c.NextPollMs != 15000 {
		t.Fatalf("at 30s: %s next %d", c.Type, c.NextPollMs)
	}
	if c := d.Card(t0.Add(55 * time.Second)); c.NextPollMs != 5000 {
		t.Fatalf("poll should land on the rotation, got %d", c.NextPollMs)
	}
	if c := d.Card(t0.Add(61 * time.Second)); c.Type != screenFocus {
		t.Fatalf("at 61s: %s", c.Type)
	}
	if c := d.Card(t0.Add(122 * time.Second)); c.Type != screenWeather {
		t.Fatalf("at 122s: %s", c.Type)
	}
}

func TestDisplaySwipe(t *testing.T) {
	d := newTestDisplay()
	d.Action("prev", t0) // wraps around
	if c := d.Card(t0); c.Type != screenFocus || c.ScreenIndex != 1 || c.ScreenCount != 2 {
		t.Fatalf("prev: %+v", c)
	}
	d.Action("next", t0.Add(50*time.Second))
	// A swipe restarts the full period.
	if c := d.Card(t0.Add(100 * time.Second)); c.Type != screenWeather {
		t.Fatalf("after next: %s", c.Type)
	}
	if err := d.Action("nope", t0); err == nil {
		t.Fatal("unknown action accepted")
	}
}

func TestRunningTimerPinsFocusScreen(t *testing.T) {
	d := newTestDisplay()
	d.Action("next", t0)
	d.Action("pomo-start", t0)
	c := d.Card(t0.Add(10 * time.Minute))
	if c.Type != screenFocus {
		t.Fatalf("running timer did not pin: %s", c.Type)
	}
	if !strings.Contains(c.HTML, "FOCUS 1 OF 4") || !strings.Contains(c.HTML, `data-action="pomo-pause"`) {
		t.Fatalf("timer view missing parts: %s", c.HTML)
	}
	// Paused still pins; reset unpins and rotation resumes a full period later.
	d.Action("pomo-pause", t0.Add(11*time.Minute))
	if c := d.Card(t0.Add(20 * time.Minute)); c.Type != screenFocus || !strings.Contains(c.HTML, "Resume") {
		t.Fatalf("paused: %s", c.Type)
	}
	d.Action("pomo-reset", t0.Add(21*time.Minute))
	if c := d.Card(t0.Add(21*time.Minute + 30*time.Second)); c.Type != screenFocus {
		t.Fatalf("rotated too early after reset: %s", c.Type)
	}
	if c := d.Card(t0.Add(22*time.Minute + time.Second)); c.Type != screenWeather {
		t.Fatalf("did not rotate after reset: %s", c.Type)
	}
}

func TestTimerPollLandsOnPhaseEnd(t *testing.T) {
	d := newTestDisplay()
	d.Action("next", t0)
	d.Action("pomo-start", t0)
	c := d.Card(t0.Add(25*time.Minute - 4*time.Second))
	if c.NextPollMs != 4300 {
		t.Fatalf("next poll %d, want 4300", c.NextPollMs)
	}
}

func TestToggleLeftAndVersions(t *testing.T) {
	d := newTestDisplay()
	d.Action("next", t0)
	a := d.Card(t0)
	if !strings.Contains(a.HTML, `data-flipclock="1"`) || !strings.Contains(a.HTML, ">POMODORO<") || !strings.Contains(a.HTML, "Vikunja isn") {
		t.Fatalf("clock view: %s", a.HTML)
	}
	d.Action("toggle-left", t0)
	b := d.Card(t0)
	if !strings.Contains(b.HTML, `data-action="pomo-start"`) || a.Version == b.Version {
		t.Fatalf("toggle: same version or no timer view")
	}
	// Same state, same version: the phone does not redraw.
	if d.Card(t0.Add(time.Second)).Version != b.Version {
		t.Fatal("version changed without a state change")
	}
}

func TestMMSS(t *testing.T) {
	for d, want := range map[time.Duration]string{25 * time.Minute: "25:00", 1500 * time.Millisecond: "0:02", 0: "0:00", 61 * time.Second: "1:01"} {
		if got := mmss(d); got != want {
			t.Errorf("mmss(%v) = %s, want %s", d, got, want)
		}
	}
}

func TestPomodoroAdjustOnlyWhenIdle(t *testing.T) {
	p := NewPomodoro()
	p.Do("focus-up", t0)
	p.Do("break-down", t0)
	if p.FocusDur != 30*time.Minute || p.ShortDur != 4*time.Minute || p.LongDur != 12*time.Minute || !p.Idle() {
		t.Fatalf("adjust: %+v", p)
	}
	if p.TimeLeft(t0) != 30*time.Minute {
		t.Fatalf("idle countdown should follow the focus length: %v", p.TimeLeft(t0))
	}
	for i := 0; i < 30; i++ { // clamps at the limits
		p.Do("focus-down", t0)
		p.Do("break-up", t0)
	}
	if p.FocusDur != focusMin || p.ShortDur != breakMax {
		t.Fatalf("clamp: %v %v", p.FocusDur, p.ShortDur)
	}
	p.Do("start", t0)
	p.Do("focus-up", t0)
	if p.FocusDur != focusMin {
		t.Fatal("adjusted while running")
	}
	// The break uses the adjusted length.
	p.Advance(t0.Add(focusMin))
	if !p.EndsAt.Equal(t0.Add(focusMin + breakMax)) {
		t.Fatalf("break end %v", p.EndsAt)
	}
}

func TestTimerViewShowsAdjustOnlyBeforeStart(t *testing.T) {
	d := newTestDisplay()
	d.Action("next", t0)
	d.Action("toggle-left", t0)
	c := d.Card(t0)
	if !strings.Contains(c.HTML, `data-action="pomo-focus-up"`) || !strings.Contains(c.HTML, ">CLOCK<") {
		t.Fatalf("idle timer view: %s", c.HTML)
	}
	if err := d.Action("pomo-break-up", t0); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(d.Card(t0).HTML, `<span class="adj-v">6</span>`) {
		t.Fatal("break not shown as 6")
	}
	d.Action("pomo-start", t0)
	if strings.Contains(d.Card(t0).HTML, "pomo-focus-up") {
		t.Fatal("adjust controls shown while running")
	}
}

func TestFlipClockMarkup(t *testing.T) {
	d := newTestDisplay()
	d.Action("next", t0)
	h := d.Card(t0).HTML
	if !strings.Contains(h, `data-flip="h"`) || !strings.Contains(h, `data-flip="m"`) || strings.Count(h, `class="h t flap ft"`) != 2 {
		t.Fatalf("flip clock markup: %s", h)
	}
}

func TestPreviewDoesNotRotate(t *testing.T) {
	d := newTestDisplay()
	c, ok := d.Preview(screenFocus, t0)
	if !ok || c.Type != screenFocus {
		t.Fatalf("preview: %+v", c)
	}
	if d.Card(t0).Type != screenWeather {
		t.Fatal("preview changed the current screen")
	}
	if _, ok := d.Preview("nope", t0); ok {
		t.Fatal("unknown screen previewed")
	}
}

func TestNoRotationByDefault(t *testing.T) {
	d := NewDisplay(NewWeatherStore(defaultConfig.Cities, "fahrenheit"), nil, 0, t0)
	d.Action("next", t0)
	c := d.Card(t0.Add(24 * time.Hour))
	if c.Type != screenFocus {
		t.Fatalf("screen changed on its own: %s", c.Type)
	}
	if c.NextPollMs != 15000 {
		t.Fatalf("next poll %d", c.NextPollMs)
	}
}

func TestWeatherCityOpenClose(t *testing.T) {
	d := NewDisplay(NewWeatherStore(defaultConfig.Cities, "fahrenheit"), nil, 0, t0)
	for _, bad := range []string{"weather-open:4", "weather-open:-1", "weather-open:x"} {
		if err := d.Action(bad, t0); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	grid := d.Card(t0).Version
	if err := d.Action("weather-open:2", t0); err != nil || d.city != 2 {
		t.Fatalf("open: %v, city %d", err, d.city)
	}
	if d.Card(t0).Version != grid {
		// No snapshot yet: both views say "waiting", so nothing to redraw.
		t.Error("version changed without weather data")
	}
	d.Action("weather-close", t0)
	if d.city != -1 {
		t.Fatalf("close left city %d", d.city)
	}
	// Swiping away folds an open city back into the grid.
	d.Action("weather-open:1", t0)
	d.Action("next", t0)
	d.Action("prev", t0)
	if d.city != -1 {
		t.Fatalf("swipe left city %d open", d.city)
	}
}
