package console

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

func panelFixture() (PanelControls, PanelSnapshot) {
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	return PanelControls{Keys: true, Advanced: true, Logs: true, Tasks: true, Host: true, OpenTask: func(string) {}}, PanelSnapshot{
		Board: vm.Board{
			Activity: []vm.Event{
				{At: at.Add(time.Minute), Kind: "worker", Tone: vm.ToneWarn, Text: "Waiting", Detail: "Retry scheduled"},
				{At: at, Kind: "run", Tone: vm.ToneInfo, Text: "Started"},
			},
			Tasks: []vm.Task{
				{ID: "T2", State: "review", Title: "Check", Writer: "codex"},
				{ID: "T1", State: "building", Title: "Build", Writer: "claude"},
			},
			System: vm.System{CPUPct: 51, MemPct: 40, TempC: 62, DiskPct: -1},
		},
		History: []vm.System{{CPUPct: 20, MemPct: 60, TempC: 62, DiskPct: -1}},
		EventFields: func(e vm.Event) PanelFields {
			if e.Kind == "worker" {
				return PanelFields{Task: "T1", Branch: "topic"}
			}
			return PanelFields{}
		},
	}
}

func TestPanelsGolden(t *testing.T) {
	for _, size := range []struct {
		name                string
		cols, height, width int
		light               bool
	}{
		{"dark-120x40", 120, 37, 57, false},
		{"light-80x24", 80, 21, 80, true},
	} {
		for key, name := range map[string]string{"L": "logs", "t": "tasks", "h": "host"} {
			t.Run(name+"-"+size.name, func(t *testing.T) {
				c, s := panelFixture()
				var p Panels
				p.Key(c, key)
				p.Sync(c, s)
				if key == "L" {
					p.Key(c, "enter")
				}
				rows := p.Panel(c, StatusView{Light: size.light}, size.cols, size.height)
				bg := "48;5;232m"
				if size.light {
					bg = "48;5;231m"
				}
				for i, line := range rows {
					if !strings.Contains(line, bg) {
						t.Fatal("wrong background")
					}
					rows[i] = strings.TrimRight(statusRow(t, line, size.width), " ")
				}
				path := filepath.Join("..", "..", "testdata", "board", "console", "panels-"+name+"-"+size.name+".golden")
				want, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.Join(rows, "\n") + "\n"; got != string(want) {
					t.Errorf("panel differs\n%s", got)
				}
			})
		}
	}
}

func TestPanelsKeysAndWebOnly(t *testing.T) {
	c, s := panelFixture()
	var p Panels
	opens, toggles := 0, 0
	c.OpenArchitectureWeb = func() { opens++ }
	c.SetAdvanced = func(on bool) { toggles++; c.Advanced = on }
	c.Keys = false
	for _, key := range []string{"A", "L", "t", "h", "o", "enter", "esc"} {
		if ok, hint := p.Key(c, key); ok || hint != "" {
			t.Fatal("stole key", key)
		}
	}
	if p.Choose(c, "", c.Items(true, "Architecture")[0]) {
		t.Fatal("inactive palette")
	}
	c.Keys = true
	c.Advanced = false
	for _, key := range []string{"o", "t", "s", "S", "8", "ctrl+k", "ctrl+x", "X", "?"} {
		if ok, _ := p.Key(c, key); ok {
			t.Fatal("legacy", key)
		}
	}
	for _, key := range []string{"L", "h"} {
		if ok, hint := p.Key(c, key); !ok || hint != "press A for advanced" || p.Open() {
			t.Fatal(key)
		}
	}
	if opens != 0 || toggles != 0 {
		t.Fatal("unexpected callback")
	}
	p.Key(c, "A")
	if !c.Advanced || toggles != 1 || p.Open() {
		t.Fatal("toggle")
	}
	p.Key(c, "L")
	p.Sync(c, s)
	p.Panel(c, StatusView{}, 99, 20)
	p.Panel(c, StatusView{}, 100, 20)
	c.Keys = false
	if ok, _ := p.Key(c, "o"); ok || opens != 0 {
		t.Fatal("legacy view lost o")
	}
	c.Keys = true
	if ok, hint := p.Key(c, "o"); !ok || hint != "" || opens != 1 || p.Open() || p.Panel(c, StatusView{}, 120, 37) != nil {
		t.Fatal("Web only")
	}
	stale := c.Items(true, "Architecture")[0]
	c.OpenArchitectureWeb = nil
	if ok, _ := p.Key(c, "o"); ok || p.Choose(c, "", stale) || opens != 1 {
		t.Fatal("missing opener")
	}
	p.Key(c, "h")
	p.Key(c, "A")
	if c.Advanced || toggles != 2 || p.Open() {
		t.Fatal("leave Advanced")
	}
}

func TestPanelsPaletteParity(t *testing.T) {
	c, _ := panelFixture()
	var p Panels
	var called string
	c.Chat = func() { called = "Chat" }
	c.Reviews = func() { called = "Reviews" }
	c.Limits = func() { called = "Limits" }
	c.Settings = func() { called = "Settings" }
	c.OpenArchitectureWeb = func() { called = "Architecture in the Web" }
	// The Web feature list, excluding only the disabled label. Local
	// destinations must work without the Web opener.
	want := []string{"Chat", "Architecture in the Web", "Logs", "Tasks and lanes", "Reviews", "Limits", "Host", "Settings"}
	var got []string
	for _, item := range c.Items(true, "") {
		if !item.Focusable() {
			continue
		}
		got = append(got, item.Label)
		called = ""
		if !p.Choose(c, "", item) {
			t.Fatal(item)
		}
		if local := map[string]panelAction{"Logs": showLogs, "Tasks and lanes": showTasks, "Host": showHost}[item.Label]; local != noAction {
			if p.active != local || called != "" {
				t.Fatal(item)
			}
		} else if called != item.Label || p.Open() {
			t.Fatal(item)
		}
		p.Close()
	}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
	none := PanelControls{Keys: true, Advanced: true}
	for _, item := range none.Items(true, "") {
		if item.Focusable() {
			t.Fatal("unsupported", item)
		}
	}
}

func TestPanelsSecurityExclusions(t *testing.T) {
	c, _ := panelFixture()
	var p Panels
	c.SetAdvanced = func(bool) { t.Fatal("unexpected toggle") }
	c.OpenArchitectureWeb = func() { t.Fatal("unexpected open") }
	for _, palette := range []bool{false, true} {
		rows := c.Items(palette, "")
		last := len(rows) - 1
		disabled := rows[last]
		if disabled.Key != "" || disabled.Focusable() || disabled.action != noAction || p.Choose(c, "", disabled) {
			t.Fatal(disabled)
		}
		line := disabled.Line(StatusView{}, 44, true)
		if !strings.Contains(line, "38;5;247") || strings.TrimSpace(statusRow(t, line, 44)) != "Security  soon (unavailable)" {
			t.Fatal(line)
		}
		for _, back := range []bool{true, false} {
			i := -1
			for range len(rows) * 2 {
				i = NextPanelItem(rows, i, back)
				if i < 0 || i == last {
					t.Fatal("focused disabled row")
				}
			}
			for _, q := range []string{"SECURITY", "soon", "unavailable"} {
				filtered := c.Items(palette, q)
				if len(filtered) != 1 || NextPanelItem(filtered, 0, back) != -1 || p.Choose(c, q, filtered[0]) || p.Choose(c, q, rows[0]) {
					t.Fatal(q)
				}
			}
		}
		simple := c
		simple.Advanced = false
		if len(simple.Items(palette, "security")) != 0 || p.Choose(simple, "", disabled) {
			t.Fatal("visible in Simple")
		}
	}
	for _, key := range []string{"", "s", "S", "security", "Security", "enter", "ctrl+s"} {
		if ok, _ := p.Key(c, key); ok || p.Open() {
			t.Fatal("legacy shortcut", key)
		}
	}
}

func TestPanelsTailResizeAndRestore(t *testing.T) {
	c, s := panelFixture()
	var p Panels
	focus, selection, captures, restores := "keys", 7, 0, 0
	c.Capture = func() func() {
		captures++
		saved, index := focus, selection
		focus, selection = "panel", 0
		return func() { focus, selection = saved, index; restores++ }
	}
	p.Key(c, "L")
	p.Sync(c, s)
	l := &p.logs
	check := func(text string, expanded bool) {
		t.Helper()
		if len(l.shown) == 0 || l.shown[l.cursor].text != text || l.expanded != expanded {
			t.Fatalf("want %s expanded %v, got %+v", text, expanded, l)
		}
	}
	check("Waiting", false)
	p.Key(c, "enter")
	at := s.Board.Activity[0].At
	s.Board.Activity[0].Count = 2
	s.Board.Activity[0].Last = at.Add(time.Second)
	s.Board.Activity = append(s.Board.Activity, vm.Event{At: at.Add(time.Minute), Kind: "worker", Text: "Next", Tone: vm.ToneBad})
	p.Sync(c, s)
	check("Waiting", true)
	p.Key(c, "v")
	p.Key(c, "v")
	if len(l.shown) != 2 || l.level != "warn" {
		t.Fatal("minimum level")
	}
	p.Key(c, "f")
	if len(l.shown) != 0 || l.expanded {
		t.Fatal("empty intersection")
	}
	p.Key(c, "f")
	p.Key(c, "up")
	p.Key(c, "enter")
	for _, cols := range []int{120, 99, 100, 48, 80, 120} {
		rows := p.Panel(c, StatusView{Plain: true}, cols, 21)
		if strings.HasPrefix(rows[0], "│") != (cols >= 100) || !strings.Contains(strings.Join(rows, "\n"), "Retry scheduled") {
			t.Fatal(cols, rows)
		}
		check("Waiting", true)
	}
	p.Key(c, "esc")
	check("Waiting", false)
	p.Key(c, "esc")
	if l.level != "" || l.source != "" || !p.Open() {
		t.Fatal("unwind filters")
	}
	check("Waiting", false)
	s.Board.Activity = append(s.Board.Activity, vm.Event{At: at.Add(2 * time.Minute), Text: "Later"})
	p.Sync(c, s)
	check("Waiting", false)
	p.Key(c, "j")
	p.Key(c, "down")
	s.Board.Activity = append(s.Board.Activity, vm.Event{At: at.Add(3 * time.Minute), Text: "Latest"})
	p.Sync(c, s)
	check("Latest", false)
	p.Key(c, "t")
	p.Sync(c, s)
	p.Key(c, "j")
	s.Board.Tasks[0].State = "waiting"
	p.Sync(c, s)
	if p.task != 0 || p.tasks[0].id != "T2" {
		t.Fatal("task selection moved")
	}
	p.Key(c, "h")
	p.Sync(c, s)
	p.Key(c, "esc")
	p.Close()
	if captures != 1 || restores != 1 || focus != "keys" || selection != 7 || p.Open() {
		t.Fatal("focus restoration")
	}
}

func TestPanelsCellsAndPrivacy(t *testing.T) {
	c, s := panelFixture()
	var p Panels
	s.KnownSecrets = []string{"hidden-value"}
	s.Board.Activity[0].Text = "hidden-value"
	s.Board.Activity[0].Detail = "https://example.invalid/?token=example"
	s.Board.Activity[1].Text = strings.Repeat("界", 50) + "\x1b[0m"
	s.Board.Tasks[0].Title = "界界\t\u202e"
	s.Board.System.Notice = "hidden-value"
	for _, key := range []string{"L", "h", "t"} {
		p.Key(c, key)
		p.Sync(c, s)
		if key == "L" {
			p.Key(c, "enter")
		}
		for _, ascii := range []bool{false, true} {
			for _, cols := range []int{1, 9, 10, 13, 24, 48, 80, 99, 100, 120, 200} {
				for _, height := range []int{1, 5, 21, 37} {
					v := StatusView{ASCII: ascii, Light: ascii}
					rows := p.Panel(c, v, cols, height)
					if len(rows) == 0 || len(rows) > height {
						t.Fatal("height", height)
					}
					w := cols
					if cols >= 100 {
						w = min(62, cols*48/100)
					}
					for _, line := range rows {
						raw := statusRow(t, line, w)
						for _, bad := range []string{"hidden-value", "example.invalid", "token=", "Security"} {
							if strings.Contains(raw, bad) {
								t.Fatal("private or unrelated field")
							}
						}
						if ascii && strings.ContainsAny(raw, "─│┌┐└┘›▁▂▃▄▅▆▇█°…") {
							t.Fatal(raw)
						}
					}
				}
			}
		}
	}
	var opened string
	c.OpenTask = func(id string) { opened = id }
	p.Key(c, "enter")
	if opened != "T1" || p.Open() {
		t.Fatal("task callback", opened)
	}
}

func TestPanelsMeasuredHost(t *testing.T) {
	c, s := panelFixture()
	var p Panels
	p.Key(c, "h")
	s.History = nil
	s.Board.System = vm.System{CPUPct: -1, MemPct: 0, TempC: -1, DiskPct: -1}
	p.Sync(c, s)
	rows := strings.Join(p.Panel(c, StatusView{Plain: true}, 48, 27), "\n")
	if strings.Count(rows, "unknown") != 3 || !strings.Contains(rows, "mem   0%") || strings.Contains(rows, "▁") {
		t.Fatal(rows)
	}
	c.Host = false
	p.Sync(c, s)
	if p.Open() {
		t.Fatal("lost feed")
	}
}

func TestPanelsProducerIdentityAndLinkBoundary(t *testing.T) {
	c, s := panelFixture()
	var p Panels
	p.Key(c, "L")
	s.EventFields = func(e vm.Event) PanelFields { return PanelFields{ID: e.Kind} }
	p.Sync(c, s)
	p.Key(c, "enter")
	s.Board.Activity[0].Text = "Updated"
	s.Board.Activity[0].Detail = "?t=" + strings.Repeat("a", 43)
	s.Board.Activity[1].Detail = "#architecture/r=fragment"
	s.Board.Activity[1].Text = "configured\u200bvalue"
	s.KnownSecrets = []string{"configuredvalue"}
	p.Sync(c, s)
	if !p.logs.expanded || p.logs.shown[p.logs.cursor].text != "Updated" {
		t.Fatal("lost producer identity")
	}
	for _, event := range p.logs.shown {
		if strings.Contains(event.detail, "?t=") || strings.Contains(event.detail, "fragment") || strings.Contains(event.text, "configured") {
			t.Fatal("retained private field")
		}
	}
	s.Board.Activity = s.Board.Activity[1:]
	p.Sync(c, s)
	if p.logs.expanded || len(p.logs.shown) != 1 || p.logs.cursor != 0 {
		t.Fatal("expanded replacement row")
	}
	p.Close()
	s.EventFields = func(vm.Event) PanelFields { t.Fatal("inactive feed"); return PanelFields{} }
	p.Sync(c, s)
}
