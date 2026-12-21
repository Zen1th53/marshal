package console

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/rivo/uniseg"
)

func statusFixture() (StatusView, vm.Board) {
	dirty := 2
	v := StatusView{StatusEditor: StatusEditor{Preference: settingscatalog.DefaultConsolePreference(), Open: true}, Keys: true, Branch: "topic", Dirty: &dirty}
	b := vm.Board{
		Screen:  vm.ScreenRunning,
		Top:     vm.TopBar{WorkMode: "manual", Project: "src", Clock: time.Date(2026, 1, 1, 12, 45, 0, 0, time.UTC)},
		Marshal: vm.Marshal{Provider: "codex", Model: "model", ContextPct: 34, ContextWindow: 10000, WeeklyPct: 51, Limit5hPct: -1},
		Plan:    vm.Plan{Done: 2, Total: 5, TokensKnown: true, Tokens: 12000},
		Limits:  []vm.ProviderLimits{{Provider: "codex", Plan: "Team", Dispatch: true}},
		System:  vm.System{CPUPct: 35, TempC: 48},
	}
	return v, b
}

var statusSGR = regexp.MustCompile("\x1b\\[[0-9;]+m")

func statusRow(t *testing.T, s string, w int) string {
	t.Helper()
	raw := statusSGR.ReplaceAllString(s, "")
	if !utf8.ValidString(raw) || strings.ContainsAny(raw, "\n\r\t\x1b\x07\u202e\u2028") || uniseg.StringWidth(raw) != w {
		t.Fatalf("expected %d safe cells, got %q", w, raw)
	}
	return raw
}

func TestStatusGolden(t *testing.T) {
	for _, tc := range []struct {
		name               string
		cols, rows, pw, ph int
		light              bool
	}{
		{"dark-80x24", 80, 24, 80, 14, false},
		{"light-120x40", 120, 40, 57, 37, true},
		{"dark-48x30", 48, 30, 48, 18, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, b := statusFixture()
			v.Light = tc.light
			panel := v.Panel(b, tc.cols, tc.rows-3)
			if len(panel) != tc.ph {
				t.Fatalf("height %d", len(panel))
			}
			for i, s := range panel {
				panel[i] = strings.TrimRight(statusRow(t, s, tc.pw), " ")
			}
			line := v.RenderLine(b, tc.cols)
			color := "48;5;235m"
			if v.Light {
				color = "48;5;254m"
			}
			if !strings.Contains(line, color) || !strings.HasPrefix(line, "\x1b[1;7;") {
				t.Fatalf("colors %q", line)
			}
			raw := statusRow(t, line, tc.cols)
			if raw[6:] != v.Line(b, tc.cols-6) {
				t.Fatal("home callback differs")
			}
			for prefix, got := range map[string]string{"editor": strings.Join(panel, "\n"), "statusline": strings.TrimRight(raw, " ")} {
				path := filepath.Join("..", "..", "testdata", "board", "console", prefix+"-"+tc.name+".golden")
				want, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if got+"\n" != string(want) {
					t.Errorf("%s differs\n%s", path, got)
				}
			}
		})
	}
}

func TestStatusKeys(t *testing.T) {
	p := settingscatalog.DefaultConsolePreference()
	p.Advanced = true
	e := StatusEditor{Preference: p}
	for _, key := range []string{"S", "s", " ", "1", "J", "K", "up", "down", "shift+up", "shift+down", "esc"} {
		if next, ok, edit := e.Update(false, key); ok || edit || !reflect.DeepEqual(next, e) {
			t.Fatalf("TYPE consumed %s", key)
		}
	}
	press := func(key string, handled, edited bool) {
		t.Helper()
		before := slices.Clone(e.Preference.Layout)
		next, ok, edit := e.Update(true, key)
		if ok != handled || edit != edited || !slices.Equal(before, e.Preference.Layout) || !next.Preference.Advanced || next.Preference.Version != p.Version {
			t.Fatalf("%q: %v %v %+v", key, ok, edit, next)
		}
		e = next
	}
	press("s", false, false)
	press("1", false, false)
	press("S", true, false)
	press("p", false, false)
	press("K", true, false)
	for i, preset := range vm.StatusPresets() {
		press(fmt.Sprint(i+1), true, i != 0)
		if !slices.Equal(e.Preference.Layout, preset.Layout) || e.Selected != 0 {
			t.Fatal(preset.Name)
		}
		press(" ", true, true)
		for _, key := range []string{"J", "shift+down", "K", "shift+up"} {
			press(key, true, true)
			if seg := e.Preference.Layout[e.Selected]; seg.ID != preset.Layout[0].ID || seg.Enabled {
				t.Fatal("lost disabled selection")
			}
		}
		press("down", true, false)
		press("j", true, false)
		if e.Selected != 2 {
			t.Fatal(e.Selected)
		}
		press("k", true, false)
		press("up", true, false)
	}
	for range e.Preference.Layout {
		press("j", true, false)
	}
	press("J", true, false)
	if e.Selected != len(e.Preference.Layout)-1 {
		t.Fatal(e.Selected)
	}
	press("esc", true, false)
	press(" ", false, false)
	press("S", true, false)
	press("S", true, false)
	if e.Open {
		t.Fatal("still open")
	}
}

func TestStatusFit(t *testing.T) {
	v, b := statusFixture()
	v.Preference.Layout = vm.StatusPresets()[3].Layout
	b.System.TempC = 82
	slices.Reverse(v.Preference.Layout)
	saved := slices.Clone(v.Preference.Layout)
	values := v.values(b)
	full := v.Line(b, 200)
	last := -1
	for _, s := range saved {
		i := strings.Index(full, " "+values[s.ID]+" ")
		if i <= last || values[s.ID] == "" {
			t.Fatalf("%s order in %q", s.ID, full)
		}
		last = i
	}
	room := uniseg.StringWidth(strings.TrimRight(strings.TrimSuffix(full, " ? keys "), " ")) + 1
	for _, id := range vm.TerminalStatusDropOrder(false) {
		wanted := " " + values[id] + " "
		if !strings.Contains(v.Line(b, room), wanted) || strings.Contains(v.Line(b, room-1), wanted) {
			t.Fatalf("drop %s at %d: %q", id, room, v.Line(b, room-1))
		}
		room -= uniseg.StringWidth(wanted) + 1
	}
	if v.Line(b, room) != " 82°C " || full != v.Line(b, 200) || !slices.Equal(saved, v.Preference.Layout) {
		t.Fatal("resize changed preference")
	}
	v.Preference.Layout = settingscatalog.StatusLayout("host")
	if got := v.Line(b, 17); got != " manual ⇄ › 82°C " {
		t.Fatal(got)
	}
	if got := v.Line(b, 16); !strings.HasPrefix(got, " manual ⇄ ") {
		t.Fatal(got)
	}
	v.Preference.Layout = settingscatalog.StatusLayout()
	if got := v.Line(b, 16); !strings.HasPrefix(got, " manual ⇄ ") {
		t.Fatal(got)
	}
	if got := v.Line(b, 6); got != "manual" {
		t.Fatal(got)
	}
}

func TestStatusAvailability(t *testing.T) {
	v, b := statusFixture()
	if got := (StatusView{}).values(vm.Board{}); got["mode"] != "" || got["limits"] != "" || got["host"] != "" {
		t.Fatal(got)
	}
	b.Marshal.ContextWindow = 0
	b.Marshal.WeeklyPct = -1
	b.Plan.TokensKnown = false
	b.Limits[0].Dispatch = false
	b.Top.WorkMode = "auto"
	b.System.ThermalGuard = true
	b.System.TempC = -1
	v.Branch = ""
	values := v.values(b)
	for _, id := range []string{"branch", "ctx", "limits", "plan", "task", "host", "tokens"} {
		if values[id] != "" {
			t.Errorf("unexpected %s %q", id, values[id])
		}
	}
	b.Marshal.Limit5hPct = 0
	b.System.CPUPct = 75
	b.Top.WorkMode = "manual"
	b.Top.Failed = 1
	b.Plan.Done = 0
	values = v.values(b)
	if values["limits"] != "5h 0% left" || values["host"] != "cpu 75%" || values["task"] != "1 failed" {
		t.Fatal(values)
	}
	b.Marshal.LimitsStale = true
	b.System = vm.System{TempC: 69, CPUPct: 74}
	b.Top.Failed, b.Top.Built = 0, 1
	values = v.values(b)
	if values["host"] != "" || values["limits"] != "" || values["task"] != "1 built" {
		t.Fatal(values)
	}
}

func TestStatusCells(t *testing.T) {
	v, b := statusFixture()
	v.Preference.Layout = vm.StatusPresets()[3].Layout
	v.Selected = len(v.Preference.Layout) - 1
	b.Top.Project = "改行\n\t\x1b[2J\u202e\u2028"
	b.Marshal.Model = "cafe\u0301 👩‍💻"
	v.Branch = "漢字👩‍💻"
	for w := 1; w <= 160; w++ {
		v.Keys = w%2 == 0
		statusRow(t, v.RenderLine(b, w), w)
		statusRow(t, v.Line(b, w), w)
		pw := w
		if w >= 100 {
			pw = min(62, w*48/100)
		}
		panel := v.Panel(b, w, 21)
		for _, row := range panel {
			statusRow(t, row, pw)
		}
		if w >= 48 && !strings.Contains(statusSGR.ReplaceAllString(strings.Join(panel, ""), ""), "› [x] Time") {
			t.Fatalf("selection hidden at %d", w)
		}
	}
	if got := v.field("a👩‍💻bc", 4); got != "a👩‍💻…" {
		t.Fatal(got)
	}
	v, b = statusFixture()
	v.ASCII, v.Plain = true, true
	b.System.TempC = 80
	for _, row := range append(v.Panel(b, 48, 27), v.RenderLine(b, 48)) {
		for _, r := range row {
			if r < 32 || r > 126 {
				t.Fatalf("ASCII %q", row)
			}
		}
	}
}

func TestStatusLean(t *testing.T) {
	v, b := statusFixture()
	v.StatusEditor, _, _ = v.Update(true, "2")
	if got := v.Line(b, 74); !strings.HasPrefix(got, " manual ⇄ › codex model › topic ?2 › ━━34%━━━━ ") {
		t.Fatal(got)
	}
	v.StatusEditor, _, _ = v.Update(true, " ")
	v.StatusEditor, _, _ = v.Update(true, "shift+down")
	if got := v.Line(b, 74); strings.Contains(got, "codex") || !strings.Contains(got, "topic ?2") {
		t.Fatal(got)
	}
	if got := strings.Join(v.Panel(b, 80, 21), ""); !strings.Contains(statusSGR.ReplaceAllString(got, ""), "› [ ] Engine and model") {
		t.Fatal("selection did not follow engine")
	}
	v.StatusEditor, _, _ = v.Update(true, "esc")
	if v.Panel(b, 80, 21) != nil {
		t.Fatal("closed editor rendered")
	}
}
