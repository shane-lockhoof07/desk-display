package main

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// ---------- the to-do pane (right half of the focus screen) ----------

// dueLabel: "Overdue · Dec 3", "Today 17:00", "Tomorrow", "Thu", "Dec 18".
// The class is "over" (red) or "soon" (today) or "".
func dueLabel(t VKTask, now time.Time) (string, string) {
	due, ok := t.Due()
	if !ok {
		return "", ""
	}
	due = due.In(now.Location())
	y1, m1, d1 := now.Date()
	y2, m2, d2 := due.Date()
	days := int(time.Date(y2, m2, d2, 0, 0, 0, 0, time.UTC).Sub(time.Date(y1, m1, d1, 0, 0, 0, 0, time.UTC)).Hours() / 24)
	at := ""
	if due.Hour() != 0 || due.Minute() != 0 {
		at = " " + due.Format("15:04")
	}
	date := due.Format("Jan 2")
	if y2 != y1 {
		date = due.Format("Jan 2 2006")
	}
	switch {
	case days < 0:
		return "Overdue &middot; " + date, "over"
	case days == 0 && due.Before(now):
		return "Overdue &middot; today" + at, "over"
	case days == 0:
		return "Today" + at, "soon"
	case days == 1:
		return "Tomorrow" + at, ""
	case days < 7:
		return due.Format("Mon"), ""
	}
	return date, ""
}

// todoTabs: All, then the favourite projects in Vikunja's order.
func todoTabs(projects []VKProject) []VKProject {
	var favs []VKProject
	for _, p := range projects {
		if p.IsFavorite {
			favs = append(favs, p)
		}
	}
	sort.SliceStable(favs, func(i, j int) bool {
		if favs[i].Position != favs[j].Position {
			return favs[i].Position < favs[j].Position
		}
		return strings.ToLower(favs[i].Title) < strings.ToLower(favs[j].Title)
	})
	return favs
}

func todoMessage(title, msg string) string {
	return `<div class="pane right todo"><div class="todo-msg"><b>` + esc(title) + `</b>` + esc(msg) + `</div></div>`
}

// renderTodo returns the pane, its version, and the tab actually shown (a tab
// whose project is no longer a favourite falls back to All).
func renderTodo(v TodoView, tab int64, now time.Time) (string, string, int64) {
	if !v.Connected {
		return todoMessage("TO-DO", "Vikunja isn't connected yet."), "todo|off", 0
	}
	if !v.Loaded {
		msg := "Loading from Vikunja…"
		if v.Err != nil {
			msg = "Can't reach Vikunja right now."
		}
		return todoMessage("TO-DO", msg), "todo|" + msg, 0
	}
	favs := todoTabs(v.Projects)
	names, colors := map[int64]string{}, map[int64]string{}
	for _, p := range v.Projects {
		names[p.ID] = p.Title
		if c := strings.TrimPrefix(p.HexColor, "#"); len(c) == 6 && strings.Trim(strings.ToLower(c), "0123456789abcdef") == "" {
			colors[p.ID] = "#" + c
		}
	}
	if _, ok := names[tab]; !ok || !isFav(favs, tab) {
		tab = 0
	}
	count := map[int64]int{}
	for _, t := range v.Tasks {
		if !v.Struck[t.ID] {
			count[0]++
			count[t.ProjectID]++
		}
	}

	var b, ver strings.Builder
	fmt.Fprintf(&ver, "tab:%d|s:%t|err:%t|n:%s|", tab, v.Sample, v.Err != nil, v.Note)
	b.WriteString(`<div class="pane right todo"><div class="tabs">`)
	tabHTML := func(id int64, label string) {
		on := ""
		if id == 0 {
			on = " all"
		}
		if id == tab {
			on += " on"
		}
		fmt.Fprintf(&b, `<span class="tab%s" data-action="todo-tab:%d"><span class="tl">%s</span><i>%d</i></span>`, on, id, esc(label), count[id])
		fmt.Fprintf(&ver, "t:%d:%s:%d|", id, label, count[id])
	}
	tabHTML(0, "All")
	for _, p := range favs {
		tabHTML(p.ID, p.Title)
	}
	b.WriteString(`</div>`)

	fmt.Fprintf(&b, `<div class="tlist" data-scroll="todo-%d">`, tab)
	shown := 0
	for _, t := range v.Tasks {
		if tab != 0 && t.ProjectID != tab {
			continue
		}
		shown++
		label, cls := dueLabel(t, now)
		struck := v.Struck[t.ID]
		rowCls := "ti"
		action := fmt.Sprintf("todo-done:%d", t.ID)
		if struck {
			rowCls += " struck"
			action = fmt.Sprintf("todo-undo:%d", t.ID)
		}
		fmt.Fprintf(&b, `<div class="%s"><span class="tick" data-action="%s"><span class="box"></span></span><div class="tt">%s</div><div class="td">`,
			rowCls, action, esc(t.Title))
		meta := []string{}
		if tab == 0 {
			dot := ""
			if c := colors[t.ProjectID]; c != "" {
				dot = `<i class="pc" style="background:` + c + `"></i>`
			}
			meta = append(meta, dot+esc(names[t.ProjectID]))
		}
		if label != "" {
			meta = append(meta, `<b class="due `+cls+`">`+label+`</b>`)
		}
		if t.Repeats() {
			meta = append(meta, `<span class="rep">repeats</span>`)
		}
		b.WriteString(strings.Join(meta, " &middot; "))
		b.WriteString(`</div></div>`)
		fmt.Fprintf(&ver, "%d:%s:%s:%d:%t:%s|", t.ID, t.Title, t.DueDate, t.ProjectID, struck, label)
	}
	if shown == 0 {
		b.WriteString(`<div class="todo-empty">Nothing open here</div>`)
	}
	b.WriteString(`</div>`)
	switch {
	case v.Note != "":
		fmt.Fprintf(&b, `<div class="todo-foot bad">%s</div>`, esc(v.Note))
	case v.Err != nil:
		fmt.Fprintf(&b, `<div class="todo-foot">Vikunja offline &middot; as of %s</div>`, v.Fetched.In(now.Location()).Format("15:04"))
	case v.Sample:
		b.WriteString(`<div class="todo-foot">SAMPLE DATA</div>`)
	}
	b.WriteString(`</div>`)
	return b.String(), "todo|" + ver.String(), tab
}

func isFav(favs []VKProject, id int64) bool {
	for _, p := range favs {
		if p.ID == id {
			return true
		}
	}
	return false
}
