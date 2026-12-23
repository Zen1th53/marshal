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
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/rivo/uniseg"
)

func statusFixture() (StatusView, vm.Board) {
	dirty := 2
	v := StatusView{StatusEditor: StatusEditor{Preference: settingscatalog.DefaultConsolePreference(), Open: true}, Keys: true, Branch: "topic", Dirty: &dirty}
	b := vm.Board{
		Now:     time.Date(2026, 1, 1, 12, 45, 0, 0, time.UTC),
		Screen:  vm.ScreenRunning,
		Top:     vm.TopBar{WorkMode: "manual", Project: "src", Clock: time.Date(2026, 1, 1, 12, 45, 0, 0, time.UTC)},
		Marshal: vm.Marshal{Provider: "codex", Model: "model", ContextPct: 34, ContextUsed: 68000, ContextWindow: 200000, WeeklyPct: 51, Limit5hPct: -1},
		Plan:    vm.Plan{Done: 2, Total: 5, TokensKnown: true, Tokens: 12000},
		Limits:  []vm.ProviderLimits{{Provider: "codex", State: vm.LimitUsable, Plan: "Team", Dispatch: true}},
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
			b.Marshal.Rate = new(41.8)
			b.Limits[0].Rows = []vm.LimitRow{{Window: "weekly", PercentLeft: 51, ResetsAt: b.Now.Add(65 * time.Minute)}}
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
	values := v.values(b).text
	full := v.Line(b, 200)
	last := -1
	for _, s := range saved {
		// This fixture has no speed, reset or turn measurements.
		if s.ID == "rate" || s.ID == "resets" || s.ID == "turn" {
			if values[s.ID] != "" {
				t.Fatalf("%s shows %q", s.ID, values[s.ID])
			}
			continue
		}
		i := strings.Index(full, " "+values[s.ID]+" ")
		if i <= last || values[s.ID] == "" {
			t.Fatalf("%s order in %q", s.ID, full)
		}
		last = i
	}
	room := uniseg.StringWidth(strings.TrimRight(strings.TrimSuffix(full, " ? keys "), " ")) + 1
	for _, id := range vm.TerminalStatusDropOrder(false) {
		if values[id] == "" {
			continue // Checked above.
		}
		// Bars and the model name give way before the next whole segment.
		if id == "tokens" {
			room -= 12
			values["ctx"], values["task"] = "34%", "2/5"
		}
		if id == "plan" {
			room -= 6
			values["engine"] = "codex"
		}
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
	for id, value := range (StatusView{}).values(vm.Board{}).text {
		if value != "" {
			t.Fatalf("empty board shows %s: %q", id, value)
		}
	}
	b.Marshal.ContextWindow = 0
	b.Marshal.ContextUsed = 0
	b.Marshal.WeeklyPct = -1
	b.Limits[0].Dispatch = false
	b.Top.WorkMode = "auto"
	b.System.ThermalGuard = true
	b.System.TempC = -1
	v.Branch = ""
	values := v.values(b).text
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
	values = v.values(b).text
	if values["limits"] != "5h 100% used" || values["host"] != "cpu 75%" || values["task"] != "1 failed" {
		t.Fatal(values)
	}
	b.Marshal.LimitsStale = true
	b.System = vm.System{TempC: 69, CPUPct: 74}
	b.Top.Failed, b.Top.Built = 0, 1
	values = v.values(b).text
	if values["host"] != "" || values["limits"] != "5h 100% used stale" || values["task"] != "1 built" {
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
	// A generated link indicator follows ASCII mode too.
	v, b = statusFixture()
	v.ASCII = true
	b.Top.Project = "http://localhost:12345/?t=" + strings.Repeat("a", 21)
	for w := 1; w <= 160; w++ {
		pw := w
		if w >= 100 {
			pw = min(62, w*48/100)
		}
		rows := []string{statusRow(t, v.RenderLine(b, w), w), statusRow(t, v.Line(b, w), w)}
		for _, row := range v.Panel(b, w, 21) {
			rows = append(rows, statusRow(t, row, pw))
		}
		for _, row := range rows {
			for _, r := range row {
				if r < 32 || r > 126 {
					t.Fatalf("non-ASCII cell at width %d", w)
				}
			}
			if strings.Contains(row, "aaaa") {
				t.Fatalf("unmasked link at width %d", w)
			}
		}
	}
	if raw := statusSGR.ReplaceAllString(v.RenderLine(b, 160), ""); !strings.Contains(raw, "localhost:12345/?t=~") {
		t.Fatal("missing ASCII link indicator")
	}
}

// In a narrowing window the Conversations button yields first, then Functions,
// and only then the model's name.
func TestStatusButtonsYieldBeforeModel(t *testing.T) {
	for _, tc := range []struct {
		cols    int
		layout  []string
		model   string
		buttons []string
	}{
		{80, []string{"mode", "engine"}, "codex gpt-fifteen-chr", []string{"Conversations", "Functions"}},
		{60, []string{"mode", "engine"}, "codex gpt-fifteen-chr", []string{"Functions"}},
		{48, []string{"mode", "engine"}, "codex gpt-fifteen-chr", nil},
		{40, []string{"mode", "engine"}, "codex gpt-fifteen-chr", nil},
		{36, []string{"mode", "engine"}, "codex", nil},
		{80, nil, "codex gpt-fifteen-chr", []string{"Conversations", "Functions"}},
		{60, nil, "codex gpt-fifteen-chr", []string{"Functions"}},
		{48, nil, "codex", nil},
	} {
		v, b := statusFixture()
		v.Preference.Layout = vm.StatusPresets()[3].Layout
		if tc.layout != nil {
			v.Preference.Layout = settingscatalog.StatusLayout(tc.layout...)
		}
		b.Marshal.Model = "gpt-fifteen-chr"
		cells := map[string][2]int{}
		v.Cells = func(id string, from, to int) { cells[id] = [2]int{from, to} }
		line := statusRow(t, v.RenderLine(b, tc.cols), tc.cols)
		if !strings.Contains(line, " "+tc.model+" ") || tc.model == "codex" && strings.Contains(line, "gpt") {
			t.Errorf("%d columns, %v: want %q in %q", tc.cols, tc.layout, tc.model, line)
		}
		var shown []string
		for _, label := range []string{"Conversations", "Functions"} {
			at, ok := cells[label]
			if !ok {
				continue
			}
			shown = append(shown, label)
			// The cells start after the focus badge.
			got := string([]rune(line)[6+at[0] : 6+at[1]])
			if got != " "+label+" " && !(label == "Conversations" && got == " Chats ") {
				t.Errorf("%d columns: %s is clickable on %q", tc.cols, label, got)
			}
		}
		if !slices.Equal(shown, tc.buttons) {
			t.Errorf("%d columns, %v: buttons %v, want %v: %q", tc.cols, tc.layout, shown, tc.buttons, line)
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

func TestStatusTokensMeasurement(t *testing.T) {
	v, b := statusFixture()
	b.Marshal.ContextUsed = 68000
	b.Marshal.ContextWindow = 200000
	b.Marshal.ContextPct = 34
	b.Plan.TokensKnown = true
	b.Plan.Tokens = 12000
	if got := v.values(b).text["tokens"]; got != "68k tok" {
		t.Fatalf("distinct context/run totals: got %q, want %q", got, "68k tok")
	}

	b.Marshal.ContextUsed = 64600
	if got := v.values(b).text["tokens"]; got != "64.6k tok" {
		t.Fatalf("non-round context tokens: got %q, want %q", got, "64.6k tok")
	}

	b.Marshal.ContextUsed = 82000
	b.Marshal.ContextWindow = 0
	b.Marshal.ContextPct = -1
	if vals := v.values(b).text; vals["tokens"] != "82k tok" || vals["ctx"] != "" {
		t.Fatalf("context used without window: tokens=%q ctx=%q", vals["tokens"], vals["ctx"])
	}

	for _, missing := range []int{0, -1} {
		b.Marshal.ContextUsed = missing
		b.Marshal.ContextWindow = 200000
		b.Marshal.ContextPct = 34
		b.Plan.TokensKnown = true
		b.Plan.Tokens = 95000
		if got := v.values(b).text["tokens"]; got != "" {
			t.Fatalf("missing context (%d) with run total: got %q, want empty", missing, got)
		}
	}

	// Completed previous run: run total must not populate context tokens, while
	// a measured live context still reports its own count.
	b.LastRun = true
	b.Plan.TokensKnown = true
	b.Plan.Tokens = 95000
	b.Marshal.ContextUsed = 0
	if vals := v.values(b).text; vals["tokens"] != "" || vals["task"] != "" {
		t.Fatalf("previous run without live context: tokens=%q task=%q", vals["tokens"], vals["task"])
	}
	b.Marshal.ContextUsed = 68000
	if vals := v.values(b).text; vals["tokens"] != "68k tok" || vals["task"] != "" {
		t.Fatalf("previous run with live context: tokens=%q task=%q", vals["tokens"], vals["task"])
	}
}

func TestStatusLimitsWarning(t *testing.T) {
	cases := []struct {
		name           string
		weekly, fiveHr int
		wantText       string
		wantWarn       bool
	}{
		{"weekly-26", 26, -1, "wk 74% used", false},
		{"weekly-25", 25, -1, "wk 75% used", true},
		{"weekly-0", 0, -1, "wk 100% used", true},
		{"5h-26", -1, 26, "5h 74% used", false},
		{"5h-25", -1, 25, "5h 75% used", true},
		{"5h-0", -1, 0, "5h 100% used", true},
		{"weekly-independent-of-low-5h", 26, 10, "5h 90% used · wk 74% used", false},
		{"weekly-warn-independent-of-high-5h", 25, 90, "5h 10% used · wk 75% used", true},
	}
	for _, light := range []bool{false, true} {
		theme := "dark"
		normalSGR, warnSGR := "\x1b[38;5;253;48;5;235m", "\x1b[38;5;215;48;5;235m"
		if light {
			theme = "light"
			normalSGR, warnSGR = "\x1b[38;5;233;48;5;254m", "\x1b[38;5;94;48;5;254m"
		}
		for _, tc := range cases {
			t.Run(theme+"/"+tc.name, func(t *testing.T) {
				v, b := statusFixture()
				v.Light = light
				b.Marshal.WeeklyPct = tc.weekly
				b.Marshal.Limit5hPct = tc.fiveHr
				line := v.RenderLine(b, 120)
				seg := " " + tc.wantText + " \x1b[0m"
				want, forbid := normalSGR+seg, warnSGR+seg
				if tc.wantWarn {
					want, forbid = warnSGR+seg, normalSGR+seg
				}
				if !strings.Contains(line, want) || strings.Contains(line, forbid) {
					t.Fatalf("expected %q (not %q) in %q", want, forbid, line)
				}
			})
		}
	}
}

func TestStatusPlanAccountState(t *testing.T) {
	for _, tc := range []struct {
		name     string
		state    vm.LimitState
		wantPlan string
	}{
		{"not-signed-in", vm.LimitNotSignedIn, ""},
		{"not-installed", vm.LimitNotInstalled, ""},
		{"usable", vm.LimitUsable, "Team"},
		{"out-of-limit", vm.LimitOut, "Team"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, b := statusFixture()
			b.Limits = []vm.ProviderLimits{
				{Provider: "codex", State: tc.state, Plan: "Team", Dispatch: true},
				{Provider: "codex", State: vm.LimitUsable, Plan: "Pro", Dispatch: false},
			}
			if got := v.values(b).text["plan"]; got != tc.wantPlan {
				t.Fatalf("state %q: got plan %q, want %q", tc.state, got, tc.wantPlan)
			}
			line := statusSGR.ReplaceAllString(v.RenderLine(b, 120), "")
			panel := statusSGR.ReplaceAllString(strings.Join(v.Panel(b, 120, 37), "\n"), "")
			if tc.wantPlan == "" {
				if strings.Contains(line, "Team") || strings.Contains(line, "Pro") {
					t.Fatalf("suppressed plan leaked into status line: %q", line)
				}
				if strings.Contains(panel, "Team") || strings.Contains(panel, "Pro") {
					t.Fatalf("suppressed plan leaked into editor panel: %q", panel)
				}
			} else if !strings.Contains(line, " "+tc.wantPlan+" ") || !strings.Contains(panel, tc.wantPlan) {
				t.Fatalf("expected plan %q in line and panel", tc.wantPlan)
			}
			for _, window := range []struct {
				weekly, fiveHr int
				text           string
			}{
				{51, 12, "5h 88% used · wk 49% used"},
				{-1, 12, "5h 88% used"},
				{0, 12, "5h 88% used · wk 100% used"},
				{-1, 0, "5h 100% used"},
			} {
				b.Marshal.WeeklyPct, b.Marshal.Limit5hPct = window.weekly, window.fiveHr
				want := window.text
				if tc.wantPlan == "" {
					want = ""
				}
				if got := v.values(b).text["limits"]; got != want {
					t.Errorf("quota %q, want %q", got, want)
				}
				smallPanel := statusSGR.ReplaceAllString(strings.Join(v.Panel(b, 120, 37), "\n"), "")
				if want == "" && strings.Contains(smallPanel, "% used") || want != "" && !strings.Contains(smallPanel, vm.ProjectConsole(b).Status.Limits.Short) {
					t.Errorf("unexpected narrow quota preview: %q", smallPanel)
				}
				for surface, output := range map[string]string{
					"line":  v.RenderLine(b, 120),
					"panel": strings.Join(v.Panel(b, 160, 37), "\n"),
				} {
					raw := statusSGR.ReplaceAllString(output, "")
					if (want == "" && strings.Contains(raw, "% used")) || (want != "" && !strings.Contains(raw, want)) {
						t.Errorf("%s: expected quota %q in %q", surface, want, raw)
					}
				}
			}
		})
	}
}

func TestStatusRedaction(t *testing.T) {
	credential := "ghp_" + strings.Repeat("x", 32)
	email := "fixture@example.invalid"
	v, b := statusFixture()
	b.Top.Project, v.Branch = credential, "topic/"+email
	b.Marshal.Model, b.Limits[0].Plan = email, credential
	check := func(surface, output string) {
		t.Helper()
		raw := statusSGR.ReplaceAllString(output, "")
		if strings.Contains(raw, "ghp_") || strings.Contains(raw, "fixture@") ||
			strings.Count(raw, redaction.Marker) != 2 || strings.Count(raw, "<email>") != 2 {
			t.Errorf("%s: expected masked project, branch, model and plan", surface)
		}
	}
	check("callback", v.Line(b, 154))
	// The redacted folder fits exactly even though its source does not.
	layout := v.Preference.Layout
	v.Preference.Layout = settingscatalog.StatusLayout("mode", "path")
	want := " manual › " + redaction.Marker + " "
	if v.Line(b, uniseg.StringWidth(want)) != want {
		t.Error("folder must be masked before measuring")
	}
	v.Preference.Layout = layout
	check("line", v.RenderLine(b, 160))
	check("editor", strings.Join(v.Panel(b, 160, 37), "\n"))
	v.Preference.Layout = settingscatalog.StatusLayout()
	check("disabled previews", strings.Join(v.Panel(b, 160, 37), "\n"))
}

func TestStatusSegmentTones(t *testing.T) {
	for _, theme := range []struct {
		name                            string
		normal, accent, muted, warn, bg int
	}{
		{"dark", 253, 75, 247, 215, 235},
		{"light", 233, 24, 240, 94, 254},
	} {
		for _, ascii := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/ascii=%t", theme.name, ascii), func(t *testing.T) {
				v, b := statusFixture()
				v.Light, v.ASCII = theme.name == "light", ascii
				v.Preference.Layout = vm.StatusPresets()[3].Layout
				v.Preference.Advanced = true
				b.Top.Inbox = 3
				b.Inbox.Lines = []string{"allow a", "allow b", "allow c"}
				line := v.RenderLine(b, 160)
				assertTone := func(text string, fg int) {
					t.Helper()
					want := fmt.Sprintf("\x1b[38;5;%d;48;5;%dm%s\x1b[0m", fg, theme.bg, text)
					if !strings.Contains(line, want) {
						t.Errorf("missing %q in %q", want, line)
					}
				}
				assertTone(" topic ", theme.normal)
				assertTone("?2 ", theme.warn)
				assertTone(" 2/5 ", theme.normal)
				assertTone(v.glyph("██", "##"), theme.accent)
				assertTone(v.glyph("░░░ ", "--- "), theme.muted)
				assertTone(v.glyph(" ━━", " --"), theme.accent)
				assertTone("34%", theme.normal)
				assertTone(v.glyph("━━━━ ", "---- "), theme.muted)
				assertTone(" adv ", theme.normal)
				assertTone(" 3 waits ", theme.accent)
				raw := statusRow(t, line, 160)
				v.Plain = true
				if raw != v.RenderLine(b, 160) || raw[6:] != v.Line(b, 154) {
					t.Fatal("color changed plain status text")
				}
			})
		}
	}
}

func TestStatusHiddenCredentialsAndFlags(t *testing.T) {
	wrapped := "?t=" + strings.Repeat("a", 21) + "\n" + strings.Repeat("b", 22)
	link := "http://localhost:12345/?t=" + strings.Repeat("a", 21) + "\u200b"
	for _, tc := range []struct{ name, input, want string }{
		{"repeated control", "demo\r--to\rken synthetic-value", "demo --token [redacted]"},
		{"repeated control and emoji", "👩‍💻\r--to\rken synthetic-value", "👩‍💻 --token [redacted]"},
		{"mixed separators", "demo\n--t\to\u2060ken synthetic-value", "demo --token [redacted]"},
		{"split loopback", link + strings.Repeat("b", 22), redaction.Marker},
		{"wrapped split loopback", link + strings.Repeat("b", 10) + "\n│ " + strings.Repeat("b", 12), redaction.Marker},
		{"zero width space", "g\u200bhp_" + strings.Repeat("x", 32), redaction.Marker},
		{"joiner", "gh\u200dp_" + strings.Repeat("x", 32), redaction.Marker},
		{"bidi", "ghp\u202e_" + strings.Repeat("x", 32), redaction.Marker},
		{"space", "demo --token synthetic-value", "demo --token [redacted]"},
		{"equals", "demo --token=synthetic-value", "demo --token=[redacted]"},
		{"quoted", "demo --token 'synthetic value'", "demo --token [redacted]"},
		{"hidden flag", "demo --to\u2060ken synthetic-value", "demo --token [redacted]"},
		{"mixed", "👩‍💻 --token synthetic-value", "👩‍💻 --token [redacted]"},
		{"emoji and concealed token", "👩‍💻 gh\u200dp_" + strings.Repeat("x", 32), "👩‍💻 " + redaction.Marker},
		{"lost flag boundary", "demo\r--token synthetic-value fixture@example.invalid", redaction.Marker},
		{"distinct flags", "demo\x00--token synthetic-one --to\u2060ken synthetic-two", redaction.Marker},
		{"distinct credentials", "g\u200bhp_" + strings.Repeat("x", 32) + " demo\u202e--token synthetic-value", redaction.Marker},
		{"JSON", `{"token":"fixture123"}`, `{"token":"[redacted]"}`},
		{"nested JSON", `[{"token":"fixture123"}]`, `[{"token":"[redacted]"}]`},
		{"hyphenated JSON", `{"token":"synthetic-value"}`, `{"token":"[redacted]"}`},
		{"mixed flag controls", "demo\r--to\u2060ken synthetic-value", "demo --token [redacted]"},
		{"mixed with emoji", "👩‍💻\r--to\u2060ken synthetic-value", "👩‍💻 --token [redacted]"},
		{"wrapped query", wrapped, "?t=…"},
		{"wrapped query and flag", wrapped + "\r--to\u2060ken synthetic-value", "?t=… --token [redacted]"},
		{"nested flags", `[["--token","synthetic-value"]]`, `[["--token","[redacted]"]]`},
		{"graphemes", "cafe\u0301 👩‍💻", "cafe\u0301 👩‍💻"},
		{"repeated carriage returns", "demo --to\rken\rfixture123", "demo --token [redacted]"},
		{"boundary and repeated carriage returns", "demo\r--to\rken\rfixture123", "demo --token [redacted]"},
		{"mixed split separators", "demo --to\u2028ken\tfixture123", "demo --token [redacted]"},
		{"split separators and emoji", "👩‍💻 --to\rken\rfixture123", "👩‍💻 --token [redacted]"},
		{"line separator prefix", "gh\u2028p_" + strings.Repeat("x", 32), redaction.Marker},
		{"newline prefix", "gh\np_" + strings.Repeat("x", 32), redaction.Marker},
		{"tab prefix", "gh\tp_" + strings.Repeat("x", 32), redaction.Marker},
		{"paragraph separator prefix", "g\u2029hp_" + strings.Repeat("x", 32), redaction.Marker},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, b := statusFixture()
			b.Top.Project = tc.input
			if statusText(tc.input) != tc.want {
				t.Error("unexpected masked label")
			}
			check := func(surface, output string) {
				t.Helper()
				raw := statusSGR.ReplaceAllString(output, "")
				if !strings.Contains(raw, tc.want) || strings.Contains(raw, "synthetic") || strings.Contains(raw, "xxxx") ||
					strings.Contains(raw, "fixture123") || strings.Contains(raw, "aaaa") || strings.Contains(raw, "bbbb") {
					t.Errorf("%s: unexpected project masking", surface)
				}
			}
			check("callback", v.Line(b, 154))
			check("line", v.RenderLine(b, 160))
			check("enabled preview", strings.Join(v.Panel(b, 160, 37), "\n"))
			v.Preference.Layout = settingscatalog.StatusLayout()
			check("disabled preview", strings.Join(v.Panel(b, 160, 37), "\n"))
		})
	}
}

func TestStatusEngineRedaction(t *testing.T) {
	const object = `{"token":"fixture123"}`
	const masked = `{"token":"[redacted]"}`
	for _, tc := range []struct{ name, provider, model, want string }{
		{"model", "p", object, "p " + masked},
		{"nested model", "p", "[" + object + "]", "p [" + masked + "]"},
		{"provider", object, "m", masked + " m"},
		{"flag across fields", "--token", "fixture123", "--token [redacted]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, b := statusFixture()
			b.Marshal.Provider, b.Marshal.Model = tc.provider, tc.model
			if v.values(b).text["engine"] != tc.want {
				t.Error("unexpected engine label")
			}
			check := func(surface, output string) {
				t.Helper()
				raw := statusSGR.ReplaceAllString(output, "")
				if !strings.Contains(raw, tc.want) || strings.Contains(raw, "fixture123") {
					t.Errorf("%s: unexpected engine masking", surface)
				}
			}
			check("callback", v.Line(b, 154))
			check("line", v.RenderLine(b, 160))
			check("enabled preview", strings.Join(v.Panel(b, 160, 37), "\n"))
			v.Preference.Layout = settingscatalog.StatusLayout()
			check("disabled preview", strings.Join(v.Panel(b, 160, 37), "\n"))
		})
	}
}

func TestStatusIndependentOfHome(t *testing.T) {
	v, b := statusFixture()
	b.Marshal.Model = "model-small"
	b.Top.Project = "/srv/test-home/project"
	v.Branch = "feature/small-change"
	render := func(home string) []string {
		t.Setenv("HOME", home)
		view := v
		rows := []string{view.Line(b, 194), view.RenderLine(b, 200), strings.Join(view.Panel(b, 200, 37), "\n")}
		view.Preference.Layout = settingscatalog.StatusLayout()
		return append(rows, strings.Join(view.Panel(b, 200, 37), "\n"))
	}
	first, second := render("/srv/test-home"), render("/srv/other")
	for i, row := range first {
		if row != second[i] {
			t.Errorf("surface %d changed with HOME", i)
		}
		for _, label := range []string{b.Marshal.Model, b.Top.Project, v.Branch} {
			if !strings.Contains(row, label) {
				t.Errorf("surface %d lost a hyphenated label", i)
			}
		}
	}
}

func TestStatusFooterTones(t *testing.T) {
	for _, theme := range []struct {
		name               string
		normal, accent, bg int
	}{
		{"dark", 253, 75, 232},
		{"light", 233, 24, 231},
	} {
		for _, cols := range []int{44, 80, 120} {
			for _, ascii := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%d/ascii=%t", theme.name, cols, ascii), func(t *testing.T) {
					v, b := statusFixture()
					v.Light, v.ASCII = theme.name == "light", ascii
					index, width := 2, cols
					if cols >= 100 {
						index, width = 1, cols*48/100
					}
					footer := func() string {
						panel := v.Panel(b, cols, 21)
						return panel[len(panel)-index]
					}
					move := "shift+↑↓"
					if ascii {
						move = "shift+up/down"
						if cols == 44 {
							move = "J/K"
						}
					}
					span := func(s string, fg int) string {
						return fmt.Sprintf("\x1b[38;5;%d;48;5;%dm%s\x1b[0m", fg, theme.bg, s)
					}
					want := span("space", theme.accent) + span(" toggle  ", theme.normal) +
						span(move, theme.accent) + span(" move  ", theme.normal) +
						span("1-4", theme.accent) + span(" preset", theme.normal)
					got := footer()
					if !strings.Contains(got, want) {
						t.Errorf("incorrect shortcut emphasis in %q", got)
					}
					raw := statusRow(t, got, width)
					v.Plain = true
					if raw != footer() || !strings.Contains(raw, "space toggle  "+move+" move  1-4 preset") {
						t.Error("footer styling changed plain hints")
					}
				})
			}
		}
	}
}

func TestStatusQuotaResize(t *testing.T) {
	v, b := statusFixture()
	v.Preference.Layout = settingscatalog.StatusLayout("resets", "mode", "limits")
	saved := slices.Clone(v.Preference.Layout)
	b.Marshal.Limit5hPct, b.Marshal.WeeklyPct = 58, 20
	b.Limits[0].Label = "~/.codex"
	b.Limits[0].Rows = []vm.LimitRow{
		{Window: "5h", PercentLeft: 58, ResetsAt: b.Now.Add(65 * time.Minute)},
		{Window: "weekly", PercentLeft: 20, ResetsAt: b.Now.Add(51 * time.Hour)},
	}
	for _, several := range []bool{false, true} {
		if several {
			b.Limits[0].Rows[1].PercentLeft = 0
			b.Marshal.WeeklyPct = 0
			b.Limits[0].State = vm.LimitOut
			b.Limits[0].Email = "dev…@example.com"
			b.Limits = append(b.Limits, vm.ProviderLimits{Provider: "codex", Label: "~/.codex-2", State: vm.LimitUsable, Rows: []vm.LimitRow{{Window: "5h", PercentLeft: 60}}})
		}
		for _, ascii := range []bool{false, true} {
			v.ASCII = ascii
			wide := statusRow(t, v.RenderLine(b, 120), 120)
			if several {
				if !strings.Contains(wide, v.glyph("next dev…@example.com", "next dev~@example.com")) || !strings.Contains(wide, "room 1/2") {
					t.Fatal(wide)
				}
			} else if !strings.Contains(wide, "5h 42% used (1h05m)"+v.glyph(" · ", " - ")+"wk 80% used (2d3h)") || strings.Contains(wide, "resets") {
				t.Fatal(wide)
			}
			medium, short := false, false
			for w := 120; w >= 1; w-- {
				line := statusRow(t, v.RenderLine(b, w), w)
				if strings.Count(line, "2d3h") > 1 || strings.Count(line, "1h05m") > 1 || strings.Contains(line, ".codex") ||
					!several && strings.Contains(line, "room ") || ascii && strings.ContainsAny(line, "·…›") {
					t.Fatalf("at %d: %q", w, line)
				}
				if !several {
					medium = medium || strings.Contains(line, "resets 2d3h"+v.glyph(" › ", " > ")+"manual"+v.glyph(" › ", " > ")+"5h 42% used") && !strings.Contains(line, "1h05m")
					short = short || strings.Contains(line, "resets 2d3h") && strings.Contains(line, "wk 80% used") && !strings.Contains(line, "5h")
				}
			}
			if !several && (!medium || !short) {
				t.Fatalf("missing tiers: medium=%v short=%v", medium, short)
			}
			if got := statusRow(t, v.RenderLine(b, 120), 120); got != wide || !slices.Equal(saved, v.Preference.Layout) {
				t.Fatal(got)
			}
		}
	}
}

func TestStatusMeasuredInputs(t *testing.T) {
	v, b := statusFixture()
	v.Preference.Layout = settingscatalog.StatusLayout("mode", "rate", "task", "engine", "tokens", "resets")
	b.Marshal.Effort = "high"
	b.Marshal.Rate = new(0.6)
	b.Top.Workers, b.Lanes.Max = 3, 12
	b.Limits[0].Rows = []vm.LimitRow{{Window: "weekly", PercentLeft: 51, ResetsAt: b.Now.Add(65 * time.Minute)}}
	for _, ascii := range []bool{false, true} {
		v.ASCII = ascii
		sep := v.glyph(" · ", " - ")
		line := statusRow(t, v.RenderLine(b, 120), 120)
		panel := statusSGR.ReplaceAllString(strings.Join(v.Panel(b, 160, 37), "\n"), "")
		for _, want := range []string{"<1 t/s", "codex model" + sep + "high", "workers 3/12", "68k tok", "resets 1h05m (13:50)"} {
			if !strings.Contains(line, want) || !strings.Contains(panel, want) {
				t.Fatalf("missing %q: %q\n%s", want, line, panel)
			}
		}
	}
	b.Marshal.Rate = nil
	b.Top.WorkMode = "auto"
	if line := v.Line(b, 120); !strings.Contains(line, "auto") || !strings.Contains(line, "resets 1h05m") || strings.Contains(line, "t/s") || strings.Contains(line, "workers") {
		t.Fatal(line)
	}
	b.Limits[0].Rows[0].ResetsAt = b.Now.Add(-time.Minute)
	if got := v.values(b).text; got["limits"] != "wk reset - awaiting reading" || got["resets"] != "" {
		t.Fatal(got)
	}
	b.Marshal.Model = ""
	b.Lanes.Max = 0
	b.Limits[0].State = vm.LimitNotSignedIn
	if got := v.values(b).text; got["rate"] != "" || got["task"] != "" || got["engine"] != "codex" || got["limits"] != "" || got["resets"] != "" {
		t.Fatal(got)
	}
	b.Top.WorkMode = "manual"
	for _, counts := range [][2]int{{0, 12}, {3, 0}} {
		b.Top.Workers, b.Lanes.Max = counts[0], counts[1]
		if strings.Contains(v.values(b).text["task"], "workers") {
			t.Fatal(counts)
		}
	}
	for n, want := range map[int]string{812: "812 tok", 1000: "1k tok", 12345: "12.3k tok", 999949: "999.9k tok", 999950: "1M tok", 1200000: "1.2M tok"} {
		b.Marshal.ContextUsed = n
		if got := v.values(b).text["tokens"]; got != want {
			t.Errorf("%d: %q", n, got)
		}
	}
}
