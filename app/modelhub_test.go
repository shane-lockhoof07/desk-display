package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Both fixtures are generated at a fixed time in the Pi's zone (UTC-7).
var hubNow = time.Date(2026, 12, 9, 21, 30, 10, 0, time.FixedZone("MST", -7*3600))

func loadHub(t *testing.T, file string) *HubStore {
	t.Helper()
	h := NewHubStore("file:testdata/"+file, "")
	if err := h.fetch(context.Background(), hubNow); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestAISampleScreen(t *testing.T) {
	h := loadHub(t, "modelhub-sample.json")
	html, _, live := renderAI(h.View(hubNow), hubNow)
	for _, want := range []string{
		"SAMPLE", "PC GPU", "awake &middot; qwen3.5:4b", "Claude", "ready",
		`data-action="ai-rerun-local:412"`, `data-action="ai-rerun-cloud:412"`,
		"capture &middot; sort &middot; 21:14 &middot; <em>model timeout</em>",
		"queued&hellip; (cloud)", // job 371 is already being rerun
		"NOW RUNNING",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(html, "ai-rerun-local:371") || strings.Contains(html, "RUN NOW") || strings.Contains(html, "more") {
		t.Error("rerunning job should have no buttons; no backlog or +more in the sample")
	}
	if live.Values["ai-ran"] != "37" || live.Values["ai-failed"] != "2" || live.Values["ai-running"] != "1" {
		t.Errorf("counts: %v", live.Values)
	}
}

func TestAITroubleScreen(t *testing.T) {
	h := loadHub(t, "modelhub-trouble.json") // also carries an unknown field
	html, _, live := renderAI(h.View(hubNow), hubNow)
	if live.Values["ai-wait"] != "5" {
		t.Errorf("backlog count: %v", live.Values)
	}
	for _, want := range []string{
		"asleep", "not set up",
		"captures waiting", "oldest Tue 23:47", `data-action="ai-run-now"`,
		"running&hellip; (local)",
		"Mon 22:10", // older failures carry the day
		`<span class="btn ab ab-off">CLOUD</span>`, // greyed, not hidden
		"+3 more", // 4 listed, 3 shown, failed_more 2
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(html, "ai-rerun-cloud") {
		t.Error("cloud reruns must not be tappable when can_rerun.cloud is false")
	}
	if n := strings.Count(html, `class="frow"`); n != aiMaxFailed {
		t.Errorf("%d failure lines, want %d", n, aiMaxFailed)
	}
}

func TestAIUnreachableAndStale(t *testing.T) {
	html, _, _ := renderAI(HubView{Err: errors.New("dial tcp: timeout")}, hubNow)
	if !strings.Contains(html, "model-hub unreachable") || strings.Contains(html, "dial tcp") {
		t.Errorf("want a quiet unreachable state, got %s", html)
	}
	h := loadHub(t, "modelhub-sample.json")
	v := h.View(hubNow)
	v.Err = errors.New("timeout")
	html, _, _ = renderAI(v, hubNow.Add(2*time.Minute))
	if !strings.Contains(html, "stale &middot; as of 21:30") || !strings.Contains(html, "model timeout") {
		t.Error("stale data should still show, with its age")
	}
}

func TestAISampleRerunPlaysOut(t *testing.T) {
	h := loadHub(t, "modelhub-sample.json")
	h.Rerun(412, "local", hubNow)
	html, _, _ := renderAI(h.View(hubNow), hubNow)
	if !strings.Contains(html, "queued&hellip; (local)") || strings.Contains(html, "ai-rerun-local:412") {
		t.Fatal("tapped job should show queued at once")
	}
	h.fetch(context.Background(), hubNow.Add(6*time.Second))
	if html, _, _ = renderAI(h.View(hubNow), hubNow); !strings.Contains(html, "running&hellip; (local)") {
		t.Fatal("should be running after 5 s")
	}
	h.fetch(context.Background(), hubNow.Add(21*time.Second))
	if html, _, _ = renderAI(h.View(hubNow), hubNow); strings.Contains(html, "21:14") {
		t.Fatal("succeeded rerun should drop off")
	}
}

// fakeHub is a stand-in model-hub that records requests and replies as told.
type fakeHub struct {
	mu       sync.Mutex
	auth     []string
	bodies   []string
	status   int
	reply    string
	captures int
}

func (f *fakeHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	if r.Method == http.MethodGet && r.URL.Path == "/api/summary" {
		json.NewEncoder(w).Encode(map[string]any{
			"counts":    map[string]int{"ran": 3},
			"failed":    []map[string]any{{"id": 412, "app": "capture", "kind": "sort", "error": "model timeout", "can_rerun": map[string]bool{"local": true, "cloud": true}}},
			"endpoints": []any{},
			"waiting":   map[string]any{"captures": f.captures},
		})
		return
	}
	var body map[string]string
	json.NewDecoder(r.Body).Decode(&body)
	f.bodies = append(f.bodies, r.Method+" "+r.URL.Path+" "+body["where"])
	w.WriteHeader(f.status)
	w.Write([]byte(f.reply))
}

func TestHubTapsAgainstServer(t *testing.T) {
	f := &fakeHub{captures: 4}
	srv := httptest.NewServer(f)
	defer srv.Close()
	h := NewHubStore(srv.URL+"/", "desk-token")
	if err := h.fetch(context.Background(), hubNow); err != nil {
		t.Fatal(err)
	}

	f.status, f.reply = 202, `{"rerun":{"state":"queued","where":"cloud","requested_at":"2026-12-09T21:31:00-07:00"}}`
	h.Rerun(412, "cloud", hubNow)
	html, _, _ := renderAI(h.View(hubNow), hubNow)
	if !strings.Contains(html, "queued&hellip; (cloud)") {
		t.Error("202 should show queued straight away")
	}

	cases := []struct {
		status int
		reply  string
		note   string
	}{
		{429, `{"error":"too_soon","retry_after_s":412}`, "wait 7 min"},
		{503, `{"error":"cloud_not_configured"}`, "Claude isn't set up"},
		{503, `{"error":"pc_asleep"}`, "PC didn't wake up"},
		{401, ``, "refused the desk display's token"},
		{409, `{"error":"resolved"}`, ""},
		{404, `{"error":"not_found"}`, ""},
	}
	for _, c := range cases {
		h.mu.Lock()
		h.note, h.noteUntil = "", time.Time{}
		h.mu.Unlock()
		f.status, f.reply = c.status, c.reply
		h.Rerun(412, "local", hubNow)
		if got := h.View(hubNow).Note; !strings.Contains(got, c.note) || (c.note == "" && got != "") {
			t.Errorf("%d %s: note %q, want %q", c.status, c.reply, got, c.note)
		}
	}
	if h.View(hubNow.Add(hubNoteFor+time.Second)).Note != "" {
		t.Error("notes should clear after a while")
	}

	f.status, f.reply = 202, `{"started":true}`
	h.RunNow(hubNow)
	if !h.View(hubNow).RunNowSent || !h.Active(hubNow) {
		t.Error("RUN NOW should show starting and poll faster")
	}
	f.captures = 1 // backlog moved
	h.fetch(context.Background(), hubNow.Add(5*time.Second))
	if h.View(hubNow.Add(5 * time.Second)).RunNowSent {
		t.Error("starting… should clear once the backlog moves")
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.auth {
		if a != "Bearer desk-token" {
			t.Fatalf("auth header %q", a)
		}
	}
	if f.bodies[0] != "POST /api/jobs/412/rerun cloud" || f.bodies[len(f.bodies)-1] != "POST /api/run-now " {
		t.Errorf("requests: %v", f.bodies)
	}
}

func TestAIActions(t *testing.T) {
	d := NewDisplay(NewWeatherStore(defaultConfig.Cities, "fahrenheit"), nil, 0, hubNow)
	if err := d.Action("ai-run-now", t0); err == nil {
		t.Error("no hub: AI taps should be refused")
	}
	d.AddHub(loadHub(t, "modelhub-sample.json"))
	for _, a := range []string{"ai-rerun-local:412", "ai-rerun-cloud:412", "ai-run-now"} {
		if err := d.Action(a, hubNow); err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
	for _, a := range []string{"ai-rerun-sideways:1", "ai-rerun-local:x", "ai-rerun-local:-4", "ai-rerun-local", "ai-other"} {
		if err := d.Action(a, hubNow); err == nil {
			t.Errorf("%s should be refused", a)
		}
	}
	if c, ok := d.Preview(screenAI, hubNow); !ok || c.Type != screenAI || c.NextPollMs != hubPollActive.Milliseconds() {
		t.Errorf("preview: %+v", c)
	}
}
