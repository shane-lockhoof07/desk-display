package main

import (
	"fmt"
	"strings"
	"time"
)

// ---------- screen 5: AI jobs (model-hub) ----------

const (
	aiMaxFailed  = 3                // failure lines shown
	aiStaleAfter = 45 * time.Second // three missed polls
)

// hubTime shows an API timestamp as 21:14 today, or Tue 02:31 before that.
func hubTime(s string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return "--:--"
	}
	n := now.In(t.Location())
	if t.Year() == n.Year() && t.YearDay() == n.YearDay() {
		return t.Format("15:04")
	}
	return t.Format("Mon 15:04")
}

// endpointState is the word and colour class for one endpoint's state.
func endpointState(e MHEndpoint) (string, string) {
	switch e.State {
	case "up":
		return "awake", "ok"
	case "ready":
		return "ready", "ok"
	case "asleep":
		return "asleep", "off"
	case "not_configured":
		return "not set up", "off"
	case "down":
		return "down", "bad"
	}
	return strings.ReplaceAll(e.State, "_", " "), "off"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func renderAI(v HubView, now time.Time) (string, string, liveValues) {
	live := newLive()
	if v.Doc == nil {
		msg := "Waiting for model-hub…"
		if v.Err != nil {
			msg = "model-hub unreachable"
		}
		return `<div class="hl-off"><div class="hl-off-t">AI JOBS</div><div class="msg ai-quiet">` + msg + `</div></div>`,
			"ai|none|" + msg, live
	}
	d := v.Doc
	var b, ver strings.Builder

	b.WriteString(`<div class="ai">`)

	// Header: title, window, then the endpoints on the right.
	window := d.WindowHours
	if window <= 0 {
		window = 24
	}
	fmt.Fprintf(&b, `<div class="lab-h ai-h"><b>AI JOBS</b><span class="lab-host">last %d h</span>`, window)
	if v.Sample {
		b.WriteString(`<span class="pill p-sample">SAMPLE</span>`)
	}
	stale := v.Err != nil || now.Sub(v.Fetched) > aiStaleAfter
	if stale {
		fmt.Fprintf(&b, `<span class="pill p-warn">stale &middot; as of %s</span>`, v.Fetched.Format("15:04"))
	}
	fmt.Fprintf(&ver, "w:%d|s:%t|st:%t:%s|", window, v.Sample, stale, v.Fetched.Format("15:04"))
	b.WriteString(`<span class="ai-eps">`)
	for _, e := range d.Endpoints {
		word, cls := endpointState(e)
		detail := ""
		if e.Provider == "ollama" && e.State == "up" {
			var models []string
			for _, l := range e.Loaded {
				models = append(models, l.Model)
			}
			if len(models) > 0 {
				detail = " &middot; " + esc(strings.Join(models, ", "))
			} else {
				detail = " &middot; no model loaded"
			}
		}
		fmt.Fprintf(&b, `<span class="ep"><span class="ep-n">%s</span> <i class="ed e-%s"></i> %s%s</span>`, esc(e.Name), cls, word, detail)
		fmt.Fprintf(&ver, "ep:%s:%s:%s|", e.ID, e.State, detail)
	}
	b.WriteString(`</span></div>`)

	// Counts for the window.
	b.WriteString(`<div class="ai-top"><div class="ai-counts">`)
	box := func(key, label, cls string, n int) {
		fmt.Fprintf(&b, `<div class="cbox %s"><div class="cn" data-k="%s"></div><div class="cl">%s</div></div>`, cls, key, label)
		live.Values[key] = fmt.Sprint(n)
	}
	failCls, runCls := "", ""
	if d.Counts.Failed > 0 {
		failCls = "c-bad"
	}
	if d.Counts.Running > 0 {
		runCls = "c-run"
	}
	box("ai-ran", "ran", "", d.Counts.Ran)
	box("ai-failed", "failed", failCls, d.Counts.Failed)
	box("ai-running", "running", runCls, d.Counts.Running)
	fmt.Fprintf(&ver, "c:%s:%s|", failCls, runCls)
	b.WriteString(`</div>`)

	// Right of the counts: the backlog card, else what is running now.
	b.WriteString(`<div class="ai-side">`)
	switch {
	case d.Waiting.Captures > 0:
		n := d.Waiting.Captures
		b.WriteString(`<div class="backlog">`)
		if v.RunNowSent {
			b.WriteString(`<div class="rr-state">starting&hellip;</div>`)
		} else {
			b.WriteString(`<div class="btn ab ab-go" data-action="ai-run-now">RUN NOW</div>`)
		}
		fmt.Fprintf(&b, `<div class="bl-n"><b data-k="ai-wait"></b> %s waiting</div>`, plural(n, "capture", "captures"))
		live.Values["ai-wait"] = fmt.Sprint(n)
		if d.Waiting.OldestAt != nil {
			fmt.Fprintf(&b, `<div class="bl-s">oldest %s</div>`, hubTime(*d.Waiting.OldestAt, now))
		}
		b.WriteString(`</div>`)
		fmt.Fprintf(&ver, "bl:%t:%d:%t|", d.Waiting.OldestAt != nil, n, v.RunNowSent)
	case len(d.Running) > 0:
		b.WriteString(`<div class="sec">NOW RUNNING</div>`)
		for i, r := range d.Running {
			if i == 2 {
				break
			}
			fmt.Fprintf(&b, `<div class="runl"><i class="rdot"></i>%s &middot; %s <span>%s &middot; since %s</span></div>`,
				esc(r.App), esc(r.Kind), esc(r.Model), hubTime(r.StartedAt, now))
			fmt.Fprintf(&ver, "r:%d|", r.ID)
		}
		if len(d.Running) > 2 {
			fmt.Fprintf(&b, `<div class="more">+%d more</div>`, len(d.Running)-2)
		}
	default:
		b.WriteString(`<div class="sec">NOW RUNNING</div><div class="idle">Nothing running</div>`)
	}
	b.WriteString(`</div></div>`)

	// Unresolved failures, newest first.
	shown := min(len(d.Failed), aiMaxFailed)
	more := len(d.Failed) - shown + d.FailedMore
	fmt.Fprintf(&b, `<div class="sec ai-fh">UNRESOLVED FAILURES <span class="sec-n">last 7 days</span></div>`)
	if shown == 0 {
		b.WriteString(`<div class="idle ok">None &mdash; all caught up</div>`)
	}
	for _, f := range d.Failed[:shown] {
		fmt.Fprintf(&b, `<div class="frow"><span class="fa">`)
		if f.Rerun != nil {
			state := "queued"
			if f.Rerun.State == "running" {
				state = "running"
			}
			fmt.Fprintf(&b, `<span class="rr-state">%s&hellip; (%s)</span>`, state, esc(f.Rerun.Where))
			fmt.Fprintf(&ver, "f:%d:%s:%s|", f.ID, f.Rerun.State, f.Rerun.Where)
		} else {
			for _, w := range []struct {
				where string
				ok    bool
			}{{"local", f.CanRerun.Local}, {"cloud", f.CanRerun.Cloud}} {
				if w.ok {
					fmt.Fprintf(&b, `<span class="btn ab" data-action="ai-rerun-%s:%d">%s</span>`, w.where, f.ID, strings.ToUpper(w.where))
				} else {
					fmt.Fprintf(&b, `<span class="btn ab ab-off">%s</span>`, strings.ToUpper(w.where))
				}
			}
			fmt.Fprintf(&ver, "f:%d:-:%t:%t|", f.ID, f.CanRerun.Local, f.CanRerun.Cloud)
		}
		fmt.Fprintf(&b, `</span><span class="ft">%s &middot; %s &middot; %s &middot; <em>%s</em></span></div>`,
			esc(f.App), esc(f.Kind), hubTime(f.FailedAt, now), esc(f.Error))
		fmt.Fprintf(&ver, "%s|", hubTime(f.FailedAt, now))
	}
	if more > 0 {
		fmt.Fprintf(&b, `<div class="more">+%d more</div>`, more)
	}
	fmt.Fprintf(&ver, "m:%d|", more)

	if v.Note != "" {
		fmt.Fprintf(&b, `<div class="ticker t-note">%s</div>`, esc(v.Note))
	}
	fmt.Fprintf(&ver, "n:%s|", v.Note)
	b.WriteString(`</div>`)
	return b.String(), "ai|" + ver.String(), live
}
