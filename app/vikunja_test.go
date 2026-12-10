package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

var mst = time.FixedZone("MST", -7*3600)
var todoNow = time.Date(2026, 12, 9, 21, 30, 0, 0, mst)

func loadTodo(t *testing.T) *TodoStore {
	t.Helper()
	s := NewTodoStore("file:testdata/vikunja-sample.json", "")
	if err := s.fetch(context.Background(), todoNow); err != nil {
		t.Fatal(err)
	}
	return s
}

func taskIDs(ts []VKTask) []int64 {
	var out []int64
	for _, t := range ts {
		out = append(out, t.ID)
	}
	return out
}

func TestTodoSampleOrderAndFilters(t *testing.T) {
	v := loadTodo(t).View(todoNow)
	// Soonest due first; no due date last (higher priority first); archived
	// projects and done tasks left out.
	want := "[101 102 103 104 105 106 107 108 109 110 112 111]"
	if got := fmt.Sprint(taskIDs(v.Tasks)); got != want {
		t.Fatalf("order %s, want %s", got, want)
	}
	if favs := todoTabs(v.Projects); len(favs) != 3 || favs[0].Title != "Homelab" || favs[2].Title != "Desk display" {
		t.Fatalf("tabs: %+v", favs)
	}
}

func TestDueLabels(t *testing.T) {
	cases := map[string]string{
		"2026-12-07T12:00:00-07:00": "Overdue &middot; Dec 7",
		"2026-12-09T18:00:00-07:00": "Overdue &middot; today 18:00",
		"2026-12-09T23:00:00-07:00": "Today 23:00",
		"2026-12-10T00:00:00-07:00": "Tomorrow",
		"2026-12-11T09:30:00-07:00": "Fri",
		"2026-12-19T00:00:00-07:00": "Dec 19",
		"2027-01-15T00:00:00-07:00": "Jan 15 2027",
		"2026-12-10T05:00:00Z":      "Today 22:00", // shown in the Pi's zone
		"0001-01-01T00:00:00Z":      "",
	}
	for due, want := range cases {
		if got, _ := dueLabel(VKTask{DueDate: due}, todoNow); got != want {
			t.Errorf("%s: %q, want %q", due, got, want)
		}
	}
}

func TestTodoPaneTabs(t *testing.T) {
	v := loadTodo(t).View(todoNow)
	html, _, tab := renderTodo(v, 0, todoNow)
	for _, want := range []string{`class="tab all on" data-action="todo-tab:0"`, ">All</span><i>12</i>", ">Homelab</span><i>5</i>",
		`data-action="todo-done:101"`, "Overdue &middot; Dec 7", "Inbox", `data-scroll="todo-0"`} {
		if !strings.Contains(html, want) {
			t.Errorf("All tab missing %q", want)
		}
	}
	if tab != 0 || strings.Contains(html, "Old ideas") || strings.Contains(html, "Archived project task") {
		t.Error("archived project should not appear")
	}
	html, _, tab = renderTodo(v, 4, todoNow)
	if tab != 4 || strings.Count(html, `class="ti"`) != 3 || strings.Contains(html, "Renew domain") {
		t.Errorf("Desk display tab: %s", html)
	}
	if _, _, tab = renderTodo(v, 1, todoNow); tab != 0 {
		t.Error("a project that isn't a favourite falls back to All")
	}
	if html, _, _ = renderTodo(TodoView{}, 0, todoNow); !strings.Contains(html, "isn&#39;t connected") {
		t.Error("no store: not connected message")
	}
}

func TestTodoTickAndUndo(t *testing.T) {
	s := loadTodo(t)
	s.SetDone(105, true, todoNow)
	v := s.View(todoNow.Add(time.Second))
	if !v.Struck[105] {
		t.Fatal("ticked task shows struck")
	}
	html, _, _ := renderTodo(v, 0, todoNow)
	if !strings.Contains(html, `data-action="todo-undo:105"`) {
		t.Fatal("struck task can be undone")
	}
	s.SetDone(105, false, todoNow.Add(2*time.Second))
	if v := s.View(todoNow.Add(3 * time.Second)); v.Struck[105] || fmt.Sprint(taskIDs(v.Tasks)) != "[101 102 103 104 105 106 107 108 109 110 112 111]" {
		t.Fatalf("undo: %v %v", v.Struck, taskIDs(v.Tasks))
	}

	s.SetDone(103, true, todoNow)
	s.fetch(context.Background(), todoNow.Add(time.Second)) // Vikunja no longer lists it
	if v := s.View(todoNow.Add(2 * time.Second)); !v.Struck[103] {
		t.Fatal("stays struck for a moment even once gone from the list")
	}
	if v := s.View(todoNow.Add(todoStruck + time.Second)); strings.Contains(fmt.Sprint(taskIDs(v.Tasks)), "103") {
		t.Fatal("then drops off")
	}
	s.SetDone(103, false, todoNow.Add(todoStruck+time.Second))
	if left, ok := s.NextChange(todoNow.Add(time.Second)); !ok || left != todoStruck-time.Second {
		t.Fatalf("next change %v %v", left, ok)
	}

	// Repeating: comes back with its next due date, no undo.
	s.SetDone(102, true, todoNow)
	s.fetch(context.Background(), todoNow.Add(time.Second))
	v = s.View(todoNow.Add(todoStruck + time.Second))
	for _, tk := range v.Tasks {
		if tk.ID == 102 && tk.DueDate != "2026-12-12T18:00:00-07:00" {
			t.Fatalf("repeat due %s", tk.DueDate)
		}
	}
	if !strings.Contains(fmt.Sprint(taskIDs(v.Tasks)), "102") {
		t.Fatal("repeating task should come back")
	}
}

// fakeVikunja serves two pages of tasks and records updates.
type fakeVikunja struct {
	mu      sync.Mutex
	auth    map[string]bool
	updates []map[string]any
	queries []string
}

func (f *fakeVikunja) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auth[r.Header.Get("Authorization")] = true
	switch {
	case r.URL.Path == "/api/v1/projects":
		json.NewEncoder(w).Encode([]map[string]any{{"id": 7, "title": "Home", "is_favorite": true}})
	case r.URL.Path == "/api/v1/tasks":
		f.queries = append(f.queries, r.URL.RawQuery)
		n := todoPerPage
		if r.URL.Query().Get("page") == "2" {
			n = 3
		}
		var ts []map[string]any
		for i := 0; i < n; i++ {
			ts = append(ts, map[string]any{"id": len(f.queries)*1000 + i, "title": "t", "project_id": 7, "due_date": "0001-01-01T00:00:00Z"})
		}
		json.NewEncoder(w).Encode(ts)
	case r.URL.Path == "/api/v1/tasks/1000" && r.Method == http.MethodGet:
		w.Write([]byte(`{"id":1000,"title":"t","project_id":7,"done":false,"description":"keep me","labels":[{"id":3}],"due_date":"0001-01-01T00:00:00Z"}`))
	case r.URL.Path == "/api/v1/tasks/1000" && r.Method == http.MethodPost:
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.updates = append(f.updates, body)
		json.NewEncoder(w).Encode(body)
	default:
		http.NotFound(w, r)
	}
}

func TestTodoAgainstServer(t *testing.T) {
	f := &fakeVikunja{auth: map[string]bool{}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	s := NewTodoStore(srv.URL, "vk-token")
	if err := s.fetch(context.Background(), todoNow); err != nil {
		t.Fatal(err)
	}
	if v := s.View(todoNow); len(v.Tasks) != todoPerPage+3 {
		t.Fatalf("pages: got %d tasks", len(v.Tasks))
	}
	if !strings.Contains(f.queries[0], "filter=done+%3D+false") && !strings.Contains(f.queries[0], "filter=done%20%3D%20false") {
		t.Errorf("query %s", f.queries[0])
	}
	s.SetDone(1000, true, todoNow)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.auth) != 1 || !f.auth["Bearer vk-token"] {
		t.Errorf("auth %v", f.auth)
	}
	if len(f.updates) != 1 || f.updates[0]["done"] != true || f.updates[0]["description"] != "keep me" || f.updates[0]["labels"] == nil {
		t.Errorf("update must send the whole task back with done set: %v", f.updates)
	}
}

func TestTodoActions(t *testing.T) {
	d := NewDisplay(NewWeatherStore(defaultConfig.Cities, "fahrenheit"), nil, 0, todoNow)
	if err := d.Action("todo-tab:2", todoNow); err == nil {
		t.Error("no Vikunja: refuse")
	}
	d.AddTodo(loadTodo(t))
	for _, a := range []string{"todo-tab:2", "todo-done:101", "todo-undo:101", "todo-tab:0"} {
		if err := d.Action(a, todoNow); err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
	for _, a := range []string{"todo-tab:x", "todo-done:0", "todo-zap:3", "todo-done:-1"} {
		if err := d.Action(a, todoNow); err == nil {
			t.Errorf("%s accepted", a)
		}
	}
	d.Action("next", todoNow)
	d.Action("todo-tab:3", todoNow)
	c := d.Card(todoNow)
	if !strings.Contains(c.HTML, `class="tab on" data-action="todo-tab:3"`) {
		t.Error("House tab should be selected on the focus screen")
	}
}
