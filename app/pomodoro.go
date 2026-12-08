package main

import (
	"fmt"
	"time"
)

// Pomodoro phases.
const (
	phaseFocus = "focus"
	phaseShort = "short"
	phaseLong  = "long"
)

// Pomodoro is a 25/5 timer with a long break after every 4th focus session.
// Breaks start on their own; the next focus session waits for a tap.
// Not safe for concurrent use: Display guards it with its mutex.
type Pomodoro struct {
	FocusDur, ShortDur, LongDur time.Duration
	LongEvery                   int

	Phase     string
	Running   bool
	EndsAt    time.Time     // when Running
	Remaining time.Duration // when not Running
	Completed int           // focus sessions finished since the last reset
}

func NewPomodoro() *Pomodoro {
	p := &Pomodoro{FocusDur: 25 * time.Minute, ShortDur: 5 * time.Minute, LongDur: 15 * time.Minute, LongEvery: 4}
	p.Reset()
	return p
}

func (p *Pomodoro) dur(phase string) time.Duration {
	switch phase {
	case phaseShort:
		return p.ShortDur
	case phaseLong:
		return p.LongDur
	}
	return p.FocusDur
}

// Idle means a fresh focus session that has not been started.
func (p *Pomodoro) Idle() bool {
	return !p.Running && p.Phase == phaseFocus && p.Remaining == p.FocusDur
}

// Advance moves past every phase that has ended by now.
func (p *Pomodoro) Advance(now time.Time) {
	for p.Running && !now.Before(p.EndsAt) {
		ended := p.EndsAt
		if p.Phase == phaseFocus {
			p.Completed++
			p.Phase = phaseShort
			if p.LongEvery > 0 && p.Completed%p.LongEvery == 0 {
				p.Phase = phaseLong
			}
			p.EndsAt = ended.Add(p.dur(p.Phase)) // break starts on its own
		} else {
			p.Phase = phaseFocus
			p.Running = false
			p.Remaining = p.FocusDur // next focus waits for a tap
		}
	}
}

// Do applies a user action. It returns an error for an unknown action.
func (p *Pomodoro) Do(action string, now time.Time) error {
	p.Advance(now)
	switch action {
	case "start", "resume":
		if !p.Running {
			p.Running = true
			p.EndsAt = now.Add(p.Remaining)
		}
	case "pause":
		if p.Running {
			p.Running = false
			p.Remaining = p.EndsAt.Sub(now)
		}
	case "reset":
		p.Reset()
	case "focus-up", "focus-down", "break-up", "break-down":
		p.adjust(action)
	case "skip":
		// End the current phase now. A skipped focus session still counts.
		if !p.Running {
			p.Running = true
		}
		p.EndsAt = now
		p.Advance(now)
	default:
		return fmt.Errorf("unknown pomodoro action %q", action)
	}
	return nil
}

// Duration limits for the -/+ controls.
const (
	focusStep, focusMin, focusMax = 5 * time.Minute, 5 * time.Minute, 90 * time.Minute
	breakStep, breakMin, breakMax = time.Minute, time.Minute, 30 * time.Minute
)

// adjust changes the focus or break length. Only before a focus session
// starts (Idle); otherwise it does nothing. The long break is 3x the break.
func (p *Pomodoro) adjust(action string) {
	if !p.Idle() {
		return
	}
	clamp := func(d, lo, hi time.Duration) time.Duration { return min(max(d, lo), hi) }
	switch action {
	case "focus-up":
		p.FocusDur = clamp(p.FocusDur+focusStep, focusMin, focusMax)
	case "focus-down":
		p.FocusDur = clamp(p.FocusDur-focusStep, focusMin, focusMax)
	case "break-up":
		p.ShortDur = clamp(p.ShortDur+breakStep, breakMin, breakMax)
	case "break-down":
		p.ShortDur = clamp(p.ShortDur-breakStep, breakMin, breakMax)
	}
	p.LongDur = 3 * p.ShortDur
	p.Remaining = p.FocusDur // stays Idle
}

func (p *Pomodoro) Reset() {
	p.Phase = phaseFocus
	p.Running = false
	p.Remaining = p.FocusDur
	p.Completed = 0
}

// TimeLeft is the time left in the current phase.
func (p *Pomodoro) TimeLeft(now time.Time) time.Duration {
	if p.Running {
		if d := p.EndsAt.Sub(now); d > 0 {
			return d
		}
		return 0
	}
	return p.Remaining
}

// Version changes whenever what the display shows for the timer changes.
func (p *Pomodoro) Version() string {
	return fmt.Sprintf("%s|%t|%d|%d|%d|%d|%d", p.Phase, p.Running, p.EndsAt.UnixMilli(), p.Remaining.Milliseconds(),
		p.Completed, p.FocusDur.Milliseconds(), p.ShortDur.Milliseconds())
}
