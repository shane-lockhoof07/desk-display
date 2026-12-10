package main

import (
	"bytes"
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

// The parts of model-hub's GET /api/summary that the AI screen uses.
// Contract: plans/model-hub-desk-handoff.md. Unknown fields are ignored.
type MHDoc struct {
	GeneratedAt string       `json:"generated_at"`
	WindowHours int          `json:"window_hours"`
	Counts      MHCounts     `json:"counts"`
	Running     []MHRunning  `json:"running"`
	Failed      []MHFailed   `json:"failed"`
	FailedMore  int          `json:"failed_more"`
	Endpoints   []MHEndpoint `json:"endpoints"`
	Waiting     MHWaiting    `json:"waiting"`
}

type MHCounts struct {
	Ran     int `json:"ran"`
	Done    int `json:"done"`
	Failed  int `json:"failed"`
	Running int `json:"running"`
	Queued  int `json:"queued"`
}

type MHRunning struct {
	ID        int64  `json:"id"`
	App       string `json:"app"`
	Kind      string `json:"kind"`
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	StartedAt string `json:"started_at"`
}

type MHFailed struct {
	ID       int64      `json:"id"`
	App      string     `json:"app"`
	Kind     string     `json:"kind"`
	Provider string     `json:"provider"`
	Model    string     `json:"model"`
	Error    string     `json:"error"`
	FailedAt string     `json:"failed_at"`
	Rerun    *MHRerun   `json:"rerun"`
	CanRerun MHCanRerun `json:"can_rerun"`
}

type MHRerun struct {
	State       string `json:"state"` // queued | running
	Where       string `json:"where"` // local | cloud
	RequestedAt string `json:"requested_at"`
}

type MHCanRerun struct {
	Local bool `json:"local"`
	Cloud bool `json:"cloud"`
}

type MHEndpoint struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Provider  string     `json:"provider"`
	State     string     `json:"state"` // ollama: up | asleep | down; claude: ready | not_configured | down
	Loaded    []MHLoaded `json:"loaded"`
	Model     string     `json:"model"`
	CheckedAt string     `json:"checked_at"`
}

type MHLoaded struct {
	Model  string  `json:"model"`
	VramGB float64 `json:"vram_gb"`
}

type MHWaiting struct {
	Captures int     `json:"captures"`
	OldestAt *string `json:"oldest_at"`
}

// HubView is what the AI screen renders: the last good summary plus the
// desk display's own notes about taps.
type HubView struct {
	Doc        *MHDoc // nil until the first good read
	Fetched    time.Time
	Err        error  // the last read's error; Doc stays the last good one
	Note       string // short reply to the last tap, e.g. "Claude isn't set up"
	RunNowSent bool   // RUN NOW accepted; waiting for the backlog to move
	Sample     bool   // reading a local file, not model-hub
}

const (
	hubPoll       = 15 * time.Second
	hubPollActive = 5 * time.Second  // while a rerun or run-now is in flight
	hubNoteFor    = 20 * time.Second // how long a tap's note stays up
	hubRunNowFor  = 2 * time.Minute  // RUN NOW shows "starting…" at most this long
)

// HubStore polls model-hub and sends the screen's taps to it. The token stays
// here; the phone only ever talks to the desk-display server.
//
// A source starting with "file:" reads a local JSON file instead and plays
// taps out locally (queued, running, then done) so the flow can be tried
// before model-hub exists.
type HubStore struct {
	base   string // model-hub base URL, e.g. http://10.43.77.79:8080
	file   string // sample file path, when set
	token  string
	client *http.Client
	kick   chan struct{}

	mu         sync.Mutex
	doc        *MHDoc // never mutated once stored: patches replace it
	fetched    time.Time
	lastErr    error
	note       string
	noteUntil  time.Time
	runNowAt   time.Time
	runNowFrom int
	sim        map[int64]simRerun // file mode only
	simRunNow  time.Time          // file mode only
}

type simRerun struct {
	where string
	at    time.Time
}

func NewHubStore(source, token string) *HubStore {
	s := &HubStore{token: token, client: &http.Client{Timeout: 3 * time.Second}, kick: make(chan struct{}, 1)}
	if path, ok := strings.CutPrefix(source, "file:"); ok {
		s.file = path
		s.sim = map[int64]simRerun{}
	} else {
		s.base = strings.TrimRight(source, "/")
	}
	return s
}

// View returns what the screen should show at now.
func (s *HubStore) View(now time.Time) HubView {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := HubView{Doc: s.doc, Fetched: s.fetched, Err: s.lastErr, Sample: s.file != ""}
	if now.Before(s.noteUntil) {
		v.Note = s.note
	}
	v.RunNowSent = s.runNowPending(now)
	return v
}

// Active: something is in flight, so poll faster.
func (s *HubStore) Active(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runNowPending(now) {
		return true
	}
	if s.doc != nil {
		for _, f := range s.doc.Failed {
			if f.Rerun != nil {
				return true
			}
		}
	}
	return false
}

func (s *HubStore) runNowPending(now time.Time) bool {
	if s.runNowAt.IsZero() || now.Sub(s.runNowAt) > hubRunNowFor {
		return false
	}
	// Done once the backlog has moved.
	return s.doc != nil && s.doc.Waiting.Captures > 0 && s.doc.Waiting.Captures >= s.runNowFrom
}

func (s *HubStore) setNote(now time.Time, note string) {
	s.note, s.noteUntil = note, now.Add(hubNoteFor)
}

func (s *HubStore) refreshSoon() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func (s *HubStore) read(ctx context.Context) ([]byte, error) {
	if s.file != "" {
		return os.ReadFile(s.file)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/api/summary", nil)
	if err != nil {
		return nil, err
	}
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 2<<20))
}

func (s *HubStore) fetch(ctx context.Context, now time.Time) error {
	body, err := s.read(ctx)
	if err != nil {
		return err
	}
	var d MHDoc
	if err := json.Unmarshal(body, &d); err != nil {
		return fmt.Errorf("bad summary: %w", err)
	}
	s.mu.Lock()
	if s.file != "" {
		s.simApply(&d, now)
	}
	s.doc, s.fetched, s.lastErr = &d, now, nil
	s.mu.Unlock()
	return nil
}

// Run refreshes every 15 seconds (5 while a rerun is in flight), and straight
// away after a tap.
func (s *HubStore) Run(ctx context.Context) {
	for {
		if err := s.fetch(ctx, time.Now()); err != nil {
			log.Printf("model-hub: %v", err)
			s.mu.Lock()
			s.lastErr = err
			s.mu.Unlock()
		}
		wait := hubPoll
		if s.Active(time.Now()) {
			wait = hubPollActive
		}
		select {
		case <-ctx.Done():
			return
		case <-s.kick:
		case <-time.After(wait):
		}
	}
}

// ---------- taps ----------

// Rerun asks model-hub to run failed job id again, locally or in the cloud.
// The outcome shows on the screen: the job's line changes to "queued…", or a
// short note explains why not.
func (s *HubStore) Rerun(id int64, where string, now time.Time) {
	if s.file != "" {
		s.simRerunTap(id, where, now)
		return
	}
	status, body, err := s.post(fmt.Sprintf("/api/jobs/%d/rerun", id), map[string]string{"where": where})
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.setNote(now, "model-hub unreachable")
		return
	}
	var reply struct {
		Rerun       *MHRerun `json:"rerun"`
		Error       string   `json:"error"`
		RetryAfterS int      `json:"retry_after_s"`
	}
	json.Unmarshal(body, &reply)
	switch status {
	case http.StatusAccepted:
		if reply.Rerun == nil {
			reply.Rerun = &MHRerun{State: "queued", Where: where}
		}
		s.patchRerun(id, reply.Rerun)
	case http.StatusNotFound, http.StatusConflict:
		// Gone, resolved or already rerunning: the next summary shows which.
	default:
		s.setNote(now, errorNote(status, reply.Error, reply.RetryAfterS))
	}
	s.refreshSoon()
}

// RunNow asks model-hub to work through the overnight backlog now.
func (s *HubStore) RunNow(now time.Time) {
	if s.file != "" {
		s.mu.Lock()
		if s.doc != nil && s.doc.Waiting.Captures > 0 {
			s.simRunNow = now
			s.runNowAt, s.runNowFrom = now, s.doc.Waiting.Captures
		} else {
			s.setNote(now, "Nothing waiting")
		}
		s.mu.Unlock()
		return
	}
	status, body, err := s.post("/api/run-now", nil)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.setNote(now, "model-hub unreachable")
		return
	}
	var reply struct {
		Error string `json:"error"`
	}
	json.Unmarshal(body, &reply)
	switch status {
	case http.StatusAccepted:
		s.runNowAt = now
		if s.doc != nil {
			s.runNowFrom = s.doc.Waiting.Captures
		}
	case http.StatusConflict:
		s.setNote(now, "Nothing waiting")
	default:
		s.setNote(now, errorNote(status, reply.Error, 0))
	}
	s.refreshSoon()
}

func (s *HubStore) post(path string, body any) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(http.MethodPost, s.base+path, rd)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, b, nil
}

// errorNote turns a refused tap into a few words for the screen.
func errorNote(status int, code string, retryAfterS int) string {
	switch code {
	case "too_soon":
		if retryAfterS > 0 {
			return fmt.Sprintf("Already tried recently: wait %d min", (retryAfterS+59)/60)
		}
		return "Already tried recently"
	case "cloud_not_configured":
		return "Claude isn't set up"
	case "pc_asleep":
		return "PC didn't wake up"
	case "nothing_waiting":
		return "Nothing waiting"
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return "model-hub refused the desk display's token"
	}
	return fmt.Sprintf("model-hub said %d", status)
}

// patchRerun shows a rerun as queued straight away, before the next summary.
func (s *HubStore) patchRerun(id int64, r *MHRerun) {
	if s.doc == nil {
		return
	}
	d := *s.doc
	d.Failed = append([]MHFailed(nil), s.doc.Failed...)
	for i := range d.Failed {
		if d.Failed[i].ID == id {
			d.Failed[i].Rerun = r
		}
	}
	s.doc = &d
}

// ---------- file mode: play taps out locally ----------

func (s *HubStore) simRerunTap(id int64, where string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.doc == nil {
		return
	}
	for _, f := range s.doc.Failed {
		if f.ID != id {
			continue
		}
		switch {
		case f.Rerun != nil:
			return // already rerunning
		case where == "cloud" && !f.CanRerun.Cloud:
			s.setNote(now, "Claude isn't set up")
			return
		case where == "local" && !f.CanRerun.Local:
			s.setNote(now, "Can't rerun locally")
			return
		}
		s.sim[id] = simRerun{where: where, at: now}
		d := *s.doc
		s.simApply(&d, now)
		s.doc = &d
		return
	}
}

// simApply moves sample reruns along: queued, running after 5 s, done (gone
// from the list) after 20 s. RUN NOW empties the backlog after 10 s.
func (s *HubStore) simApply(d *MHDoc, now time.Time) {
	kept := make([]MHFailed, 0, len(d.Failed))
	for _, f := range d.Failed {
		r, ok := s.sim[f.ID]
		switch {
		case !ok:
		case now.Sub(r.at) >= 20*time.Second:
			d.Counts.Done++
			continue
		case now.Sub(r.at) >= 5*time.Second:
			f.Rerun = &MHRerun{State: "running", Where: r.where, RequestedAt: r.at.Format(time.RFC3339)}
		default:
			f.Rerun = &MHRerun{State: "queued", Where: r.where, RequestedAt: r.at.Format(time.RFC3339)}
		}
		kept = append(kept, f)
	}
	d.Failed = kept
	if !s.simRunNow.IsZero() && now.Sub(s.simRunNow) >= 10*time.Second {
		d.Waiting = MHWaiting{}
	}
}
