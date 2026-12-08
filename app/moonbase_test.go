package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func loadTrouble(t *testing.T) *MBDoc {
	t.Helper()
	s := NewMoonStore("file:testdata/moonbase-trouble.json")
	if err := s.fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	d, _, _ := s.Latest()
	return d
}

func TestGroupAppsWorstState(t *testing.T) {
	g := groupApps(loadTrouble(t))
	want := map[string]string{"books": "RUNNING", "budget": "DEGRADED", "media": "OFFLINE", "receipts": "DOWN", "docker": "RUNNING"}
	if len(g) != len(want) {
		t.Fatalf("got %d groups", len(g))
	}
	for _, x := range g {
		if want[x.Name] != x.Worst {
			t.Errorf("%s worst = %s, want %s", x.Name, x.Worst, want[x.Name])
		}
	}
	if g[0].Name != "books" || len(g[0].Volumes) != 1 || g[0].Running != 2 {
		t.Errorf("books group wrong: %+v", g[0])
	}
}

func TestIssuesMostSeriousFirst(t *testing.T) {
	got := issues(loadTrouble(t))
	want := []string{
		"CPU at 72 °C",
		"receipts/api is down: 0/1 ready",
		"Vault crit: 2 pending sectors",
		"budget/api degraded: restarted 3x in 30 min",
		"Media 2 needs attention: 84% full",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("issues:\n%s", strings.Join(got, "\n"))
	}
}

func TestRenderMoon(t *testing.T) {
	d := loadTrouble(t)
	h, ver, live := renderMoon(d, nil, t0)
	for _, want := range []string{"MOON BASE", "demo-pi", `class="bot b-down"`, `class="bot b-deg"`, `class="bot b-off"`,
		`class="spark"`, `class="flame"`, "t-bad", "receipts/api is down", `data-k="h-temp"`} {
		if !strings.Contains(h, want) {
			t.Errorf("moon missing %q", want)
		}
	}
	if live.Values["h-temp"] != "72°C" || live.Values["sat-media2"] != "84%" {
		t.Errorf("live values: %+v", live.Values)
	}
	// Moving numbers must not change the version, or the scene would redraw.
	*d.Host.TempC = 73.9
	*d.Host.MemPct = 70
	if _, ver2, _ := renderMoon(d, nil, t0); ver2 != ver {
		t.Error("version changed with a temperature change")
	}
	d.Apps[0].State = "DOWN"
	if _, ver3, _ := renderMoon(d, nil, t0); ver3 == ver {
		t.Error("version did not change with a state change")
	}
}

func TestRenderLabInfo(t *testing.T) {
	d := loadTrouble(t)
	h, ver, live := renderLabInfo(d, nil, t0, t0)
	for _, want := range []string{"HOMELAB", "p-warn", "SMART FAILED", "6/9 running", `class="ad d-down"`, "3/3 bound", "13 Gi", `data-w="l-mem"`} {
		if !strings.Contains(h, want) {
			t.Errorf("info missing %q", want)
		}
	}
	if live.Widths["dr-media2"] != "84.0" || live.Values["dr-media1"] != "1.94 TB" || live.Values["l-temp"] != "72°C" {
		t.Errorf("live: %+v %+v", live.Values, live.Widths)
	}
	*d.Host.MemPct = 62
	if _, ver2, _ := renderLabInfo(d, nil, t0.Add(time.Minute), t0.Add(time.Minute)); ver2 != ver {
		t.Error("version changed with a memory change inside the same level")
	}
	*d.Host.MemPct = 95 // crosses into crit: the bar colour changes
	if _, ver3, _ := renderLabInfo(d, nil, t0, t0); ver3 == ver {
		t.Error("version did not change when memory went critical")
	}
}

func TestHomelabScreensOffline(t *testing.T) {
	d := NewDisplay(NewWeatherStore(defaultConfig.Cities, "fahrenheit"), NewMoonStore("file:testdata/missing.json"), time.Minute, t0)
	d.Action("next", t0)
	d.Action("next", t0)
	c := d.Card(t0)
	if c.Type != screenMoon || c.ScreenCount != 4 || !strings.Contains(c.HTML, "Waiting for moon-base") {
		t.Fatalf("offline moon: %+v", c)
	}
}
