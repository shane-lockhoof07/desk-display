package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// The parts of Vikunja's API (v2.8) the to-do pane uses.
type VKProject struct {
	ID         int64   `json:"id"`
	Title      string  `json:"title"`
	HexColor   string  `json:"hex_color"`
	IsFavorite bool    `json:"is_favorite"`
	IsArchived bool    `json:"is_archived"`
	Position   float64 `json:"position"`
}

type VKTask struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	ProjectID   int64  `json:"project_id"`
	DueDate     string `json:"due_date"` // RFC 3339; year 1 means no due date
	Done        bool   `json:"done"`
	Priority    int    `json:"priority"`
	RepeatAfter int64  `json:"repeat_after"`
	RepeatMode  int    `json:"repeat_mode"`
}

// Due returns the due time, or false when the task has none.
func (t VKTask) Due() (time.Time, bool) {
	d, err := time.Parse(time.RFC3339, t.DueDate)
	if err != nil || d.Year() <= 1 {
		return time.Time{}, false
	}
	return d, true
}

// Repeats: Vikunja reopens the task with a later due date when it is ticked.
func (t VKTask) Repeats() bool { return t.RepeatAfter > 0 || t.RepeatMode != 0 }

const (
	todoPoll    = 30 * time.Second
	todoStruck  = 6 * time.Second // a ticked task stays up, struck through, this long (tap again to undo)
	todoForget  = 2 * time.Minute
	todoPerPage = 50 // Vikunja's max_items_per_page
)

// tick remembers a task ticked off from the desk, so it can show struck
// through for a moment even after Vikunja stops listing it.
type tick struct {
	task VKTask // as it was before the tick
	at   time.Time
}

// TodoView is what the to-do pane renders.
type TodoView struct {
	Connected bool // false: no Vikunja configured
	Loaded    bool
	Projects  []VKProject // not archived
	Tasks     []VKTask    // open tasks, plus ones ticked moments ago
	Struck    map[int64]bool
	Fetched   time.Time
	Err       error
	Note      string
	Sample    bool
}

// TodoStore polls Vikunja for open tasks and ticks them off. The API token
// stays on this server. A source starting with "file:" reads a sample file
// ({"projects": [...], "tasks": [...]}) and plays ticks out locally.
type TodoStore struct {
	base   string
	file   string
	token  string
	client *http.Client
	kick   chan struct{}

	mu        sync.Mutex
	loaded    bool
	projects  []VKProject
	tasks     []VKTask
	fetched   time.Time
	lastErr   error
	note      string
	noteUntil time.Time
	ticks     map[int64]tick
	simDone   map[int64]bool   // file mode: ticked tasks
	simDue    map[int64]string // file mode: repeating tasks' next due date
}

func NewTodoStore(source, token string) *TodoStore {
	s := &TodoStore{token: token, client: &http.Client{Timeout: 5 * time.Second},
		kick: make(chan struct{}, 1), ticks: map[int64]tick{}, simDone: map[int64]bool{}, simDue: map[int64]string{}}
	if path, ok := strings.CutPrefix(source, "file:"); ok {
		s.file = path
	} else {
		s.base = strings.TrimRight(source, "/")
	}
	return s
}

func (s *TodoStore) View(now time.Time) TodoView {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := TodoView{Connected: true, Loaded: s.loaded, Projects: s.projects, Fetched: s.fetched,
		Err: s.lastErr, Sample: s.file != "", Struck: map[int64]bool{}}
	if now.Before(s.noteUntil) {
		v.Note = s.note
	}
	listed := map[int64]bool{}
	for _, t := range s.tasks {
		tk, ticked := s.ticks[t.ID]
		switch {
		case !ticked:
		case now.Sub(tk.at) < todoStruck:
			v.Struck[t.ID] = true
		case t.DueDate == tk.task.DueDate:
			continue // the list is older than the tick: hide it
		}
		listed[t.ID] = true
		v.Tasks = append(v.Tasks, t)
	}
	// Ticked moments ago and already gone from Vikunja's list: keep it struck.
	for id, tk := range s.ticks {
		if !listed[id] && now.Sub(tk.at) < todoStruck {
			v.Tasks = append(v.Tasks, tk.task)
			v.Struck[id] = true
		}
	}
	return v
}

// NextChange: when a struck task should next disappear, if any.
func (s *TodoStore) NextChange(now time.Time) (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var next time.Duration
	found := false
	for _, tk := range s.ticks {
		if left := todoStruck - now.Sub(tk.at); left > 0 && (!found || left < next) {
			next, found = left, true
		}
	}
	return next, found
}

func (s *TodoStore) setNote(now time.Time, note string) {
	s.note, s.noteUntil = note, now.Add(20*time.Second)
}

// ---------- reading ----------

func (s *TodoStore) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/api/v1"+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("vikunja %s: status %d", strings.SplitN(path, "?", 2)[0], resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

// getAll follows Vikunja's pages (50 items each).
func getAll[T any](ctx context.Context, s *TodoStore, path string) ([]T, error) {
	var all []T
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	for page := 1; page <= 40; page++ {
		var batch []T
		if err := s.get(ctx, fmt.Sprintf("%s%spage=%d&per_page=%d", path, sep, page, todoPerPage), &batch); err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) < todoPerPage {
			break
		}
	}
	return all, nil
}

func (s *TodoStore) read(ctx context.Context) ([]VKProject, []VKTask, error) {
	if s.file != "" {
		b, err := os.ReadFile(s.file)
		if err != nil {
			return nil, nil, err
		}
		var f struct {
			Projects []VKProject `json:"projects"`
			Tasks    []VKTask    `json:"tasks"`
		}
		if err := json.Unmarshal(b, &f); err != nil {
			return nil, nil, err
		}
		return f.Projects, f.Tasks, nil
	}
	projects, err := getAll[VKProject](ctx, s, "/projects")
	if err != nil {
		return nil, nil, err
	}
	tasks, err := getAll[VKTask](ctx, s, "/tasks?filter="+url.QueryEscape("done = false"))
	if err != nil {
		return nil, nil, err
	}
	return projects, tasks, nil
}

func (s *TodoStore) fetch(ctx context.Context, now time.Time) error {
	projects, tasks, err := s.read(ctx)
	if err != nil {
		return err
	}
	known := map[int64]bool{}
	var keep []VKProject
	for _, p := range projects {
		if p.ID > 0 && !p.IsArchived { // -1 is Vikunja's "Favorites" pseudo project
			keep = append(keep, p)
			known[p.ID] = true
		}
	}
	var open []VKTask
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range tasks {
		if !t.Done && known[t.ProjectID] && !s.simDone[t.ID] {
			if due, ok := s.simDue[t.ID]; ok {
				t.DueDate = due
			}
			open = append(open, t)
		}
	}
	sortTasks(open)
	for id, tk := range s.ticks {
		if now.Sub(tk.at) > todoForget {
			delete(s.ticks, id)
		}
	}
	s.loaded, s.projects, s.tasks, s.fetched, s.lastErr = true, keep, open, now, nil
	return nil
}

// sortTasks: soonest due first, then tasks with no due date by priority.
func sortTasks(ts []VKTask) {
	sort.SliceStable(ts, func(i, j int) bool {
		di, oki := ts[i].Due()
		dj, okj := ts[j].Due()
		switch {
		case oki && okj && !di.Equal(dj):
			return di.Before(dj)
		case oki != okj:
			return oki
		case ts[i].Priority != ts[j].Priority:
			return ts[i].Priority > ts[j].Priority
		}
		return ts[i].ID < ts[j].ID
	})
}

func (s *TodoStore) Run(ctx context.Context) {
	for {
		if err := s.fetch(ctx, time.Now()); err != nil {
			log.Printf("vikunja: %v", err)
			s.mu.Lock()
			s.lastErr = err
			s.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-s.kick:
		case <-time.After(todoPoll):
		}
	}
}

func (s *TodoStore) refreshSoon() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// ---------- ticking off ----------

// SetDone marks a task done (or, as an undo, open again) in Vikunja.
func (s *TodoStore) SetDone(id int64, done bool, now time.Time) {
	s.mu.Lock()
	var before VKTask
	found := false
	for _, t := range s.tasks {
		if t.ID == id {
			before, found = t, true
		}
	}
	tk, ticked := s.ticks[id]
	s.mu.Unlock()

	if done && (!found || ticked) {
		return // gone already, or a double tap
	}
	if !done {
		if !ticked || now.Sub(tk.at) >= todoStruck || tk.task.Repeats() {
			return // undo only while struck, and not for repeating tasks
		}
		before = tk.task
	}

	after, err := s.update(id, done)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		log.Printf("vikunja: task %d: %v", id, err)
		s.setNote(now, "Couldn't reach Vikunja")
		return
	}
	if done {
		s.ticks[id] = tick{task: before, at: now}
		if after.Repeats() && !after.Done {
			s.replace(after) // shows again with its next due date
		}
	} else {
		delete(s.ticks, id)
		s.replace(before)
	}
	s.refreshSoon()
}

// replace puts t in the list in place of the task with the same id (or adds it).
func (s *TodoStore) replace(t VKTask) {
	out := []VKTask{t}
	for _, x := range s.tasks {
		if x.ID != t.ID {
			out = append(out, x)
		}
	}
	sortTasks(out)
	s.tasks = out
}

// update sets done on one task. Vikunja's update replaces the whole task, so
// read it first and send every field back unchanged apart from done.
func (s *TodoStore) update(id int64, done bool) (VKTask, error) {
	if s.file != "" {
		return s.simUpdate(id, done)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var full map[string]any
	if err := s.get(ctx, fmt.Sprintf("/tasks/%d", id), &full); err != nil {
		return VKTask{}, err
	}
	full["done"] = done
	body, _ := json.Marshal(full)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("%s/api/v1/tasks/%d", s.base, id), bytes.NewReader(body))
	if err != nil {
		return VKTask{}, err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return VKTask{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return VKTask{}, fmt.Errorf("update status %d", resp.StatusCode)
	}
	var t VKTask
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&t)
	return t, err
}

// simUpdate plays a tick out on the sample file's tasks.
func (s *TodoStore) simUpdate(id int64, done bool) (VKTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.tasks {
		if t.ID != id {
			continue
		}
		if done && t.Repeats() {
			if d, ok := t.Due(); ok {
				t.DueDate = d.Add(time.Duration(t.RepeatAfter) * time.Second).Format(time.RFC3339)
				s.simDue[id] = t.DueDate
			}
			return t, nil
		}
		s.simDone[id] = done
		t.Done = done
		return t, nil
	}
	if !done {
		delete(s.simDone, id)
		if tk, ok := s.ticks[id]; ok {
			return tk.task, nil
		}
	}
	return VKTask{}, fmt.Errorf("task %d not found", id)
}
