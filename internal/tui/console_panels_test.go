//go:build linux

package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// consolePanelsWorkspace is the real Board workspace (a published run, its
// store decisions and workers) with the Console panels bound to a private
// preferences file.
func consolePanelsWorkspace(t *testing.T) (*Workspace, *consolePanels, string) {
	t.Helper()
	w, _ := boardWorkspace(t)
	t.Cleanup(w.Close)
	path := filepath.Join(t.TempDir(), "preferences.json")
	cp := w.newConsolePanels(nil)
	cp.prefsPath = func() (string, error) { return path, nil }
	return w, cp, path
}

func consolePanelsAnswer(w *Workspace) string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.answer
}

func consolePanelsRune(r rune) KeyEvent { return KeyEvent{Type: KeyRune, Rune: r} }

func consolePanelsText(lines []string) string { return StripANSI(strings.Join(lines, "\n")) }

func consolePanelsPref(t *testing.T, path string) (settingscatalog.ConsolePreference, int64) {
	t.Helper()
	p, err := settingscatalog.ReadPreferences(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := settingscatalog.ConsolePreferenceFor(p)
	if err != nil {
		t.Fatal(err)
	}
	return c, p.Revision
}

// Simple keeps every old key; A saves only Advanced in the shared record,
// keeping the saved layout and backdrop; Advanced then owns L, t and h.
func TestConsolePanelsAdvancedPreference(t *testing.T) {
	w, cp, path := consolePanelsWorkspace(t)
	watcher, _, _ := testWatcher(t, nil)
	w.hostWatch.Store(watcher)
	ctx := t.Context()
	custom := settingscatalog.DefaultConsolePreference()
	custom.HideDots = true
	custom.Layout = settingscatalog.StatusLayout("engine", "branch")
	if _, err := settingscatalog.ApplyConsolePreference(path, custom, "owner", 0); err != nil {
		t.Fatal(err)
	}
	for _, r := range "otsS8?" {
		if ok, _ := cp.Key(ctx, true, consolePanelsRune(r)); ok {
			t.Fatalf("Simple took legacy %q", r)
		}
	}
	for _, r := range "Lh" {
		if ok, hint := cp.Key(ctx, true, consolePanelsRune(r)); !ok || hint != "press A for advanced" || cp.Open() {
			t.Fatalf("Simple %q: %v %q", r, ok, hint)
		}
	}
	if ok, _ := cp.Key(ctx, true, consolePanelsRune('A')); !ok {
		t.Fatal("A not taken")
	}
	got, _ := consolePanelsPref(t, path)
	if !got.Advanced || !got.HideDots || !slices.Equal(got.Layout, custom.Layout) {
		t.Fatalf("Advanced save lost fields: %+v", got)
	}
	if ok, _ := cp.Key(ctx, true, consolePanelsRune('L')); !ok || !cp.Open() {
		t.Fatal("L does not open Logs in Advanced")
	}
	if ok, _ := cp.Key(ctx, true, consolePanelsRune('A')); !ok || cp.Open() {
		t.Fatal("A off keeps a panel open")
	}
	if got, _ = consolePanelsPref(t, path); got.Advanced || !got.HideDots {
		t.Fatalf("Advanced off: %+v", got)
	}
}

// A save against a record changed elsewhere (a Web edit) is refused, the
// other client's record stays, and the refusal is the local hint.
func TestConsolePanelsStaleAdvancedSave(t *testing.T) {
	_, cp, path := consolePanelsWorkspace(t)
	ctx := t.Context()
	c := cp.Controls(ctx, true)
	other := settingscatalog.DefaultConsolePreference()
	other.Layout = settingscatalog.StatusLayout("time")
	if _, err := settingscatalog.ApplyConsolePreference(path, other, "owner", 0); err != nil {
		t.Fatal(err)
	}
	c.SetAdvanced(true)
	got, rev := consolePanelsPref(t, path)
	if got.Advanced || !slices.Equal(got.Layout, other.Layout) || rev != 1 {
		t.Fatalf("stale save wrote: %+v rev %d", got, rev)
	}
	if cp.saveNote == "" {
		t.Fatal("refusal not kept for the hint")
	}
	// The next A reads the new revision and succeeds; the old refusal is gone.
	if note := cp.settle(ctx, true); note == "" || cp.saveNote != "" {
		t.Fatalf("refusal not shown once: %q", note)
	}
	if ok, hint := cp.Key(ctx, true, consolePanelsRune('A')); !ok || hint != "" {
		t.Fatalf("fresh A: %v %q", ok, hint)
	}
	if got, _ = consolePanelsPref(t, path); !got.Advanced || !slices.Equal(got.Layout, other.Layout) {
		t.Fatalf("fresh save: %+v", got)
	}
}

// A damaged record shows the safe defaults and is never overwritten.
func TestConsolePanelsDamagedPreference(t *testing.T) {
	_, cp, path := consolePanelsWorkspace(t)
	if err := os.WriteFile(path, []byte(`{"revision":3,"values":{"console-display":"{\"version\":99}"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	c := cp.Controls(t.Context(), true)
	if c.SetAdvanced != nil || c.Advanced {
		t.Fatal("damaged record is writable")
	}
	if ok, _ := cp.Key(t.Context(), true, consolePanelsRune('A')); ok {
		t.Fatal("A over a damaged record")
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("damaged record changed")
	}
}

func consolePanelsAdvancedOn(t *testing.T, path string) {
	t.Helper()
	c := settingscatalog.DefaultConsolePreference()
	c.Advanced = true
	_, rev := consolePanelsPref(t, path)
	if _, err := settingscatalog.ApplyConsolePreference(path, c, "owner", rev); err != nil {
		t.Fatal(err)
	}
}

// The Tasks panel lists the Board's real tasks; Enter opens the selected
// one through the palette's Inspect task path; Esc restores focus.
func TestConsolePanelsTasksFromBoard(t *testing.T) {
	w, cp, path := consolePanelsWorkspace(t)
	consolePanelsAdvancedOn(t, path)
	ctx := t.Context()
	restored := 0
	cp.capture = func() func() { return func() { restored++ } }
	b := w.boardV2()
	if len(b.Tasks) == 0 {
		t.Fatal("fixture run has no Board tasks")
	}
	if ok, _ := cp.Key(ctx, true, consolePanelsRune('t')); !ok || !cp.Open() {
		t.Fatal("t does not open Tasks")
	}
	text := consolePanelsText(cp.View(console.StatusView{}, 120, 37))
	for _, task := range b.Tasks {
		if !strings.Contains(text, task.ID) {
			t.Errorf("task %s missing:\n%s", task.ID, text)
		}
	}
	if ok, _ := cp.Key(ctx, true, KeyEvent{Type: KeyEnter}); !ok || cp.Open() {
		t.Fatal("Enter does not open the task")
	}
	if restored != 1 {
		t.Fatalf("focus restored %d times", restored)
	}
	if answer := consolePanelsAnswer(w); !strings.Contains(answer, "T-") {
		t.Fatalf("task card not shown: %q", answer)
	}
	if ok, _ := cp.Key(ctx, true, consolePanelsRune('t')); !ok {
		t.Fatal("reopen")
	}
	if ok, _ := cp.Key(ctx, true, KeyEvent{Type: KeyEsc}); !ok || cp.Open() || restored != 2 {
		t.Fatal("Esc does not close and restore")
	}
}

// A run replaced after the panel last read its tasks: Enter on the old row
// is refused, and the next paint lists the new run.
func TestConsolePanelsReplacedRun(t *testing.T) {
	w, cp, path := consolePanelsWorkspace(t)
	consolePanelsAdvancedOn(t, path)
	ctx := t.Context()
	replace := func(id, title string) {
		run := fakeRun()
		run.Tasks[0].Title = title
		w.setMarshalPanel(newMarshalPanel(id, "codex", run, "running"))
	}
	cp.Key(ctx, true, consolePanelsRune('t'))
	replace("R-next", "second run task")
	if ok, _ := cp.Key(ctx, true, KeyEvent{Type: KeyEnter}); !ok {
		t.Fatal("Enter not taken")
	}
	if answer := consolePanelsAnswer(w); answer != paletteRunChanged {
		t.Fatalf("old row opened in the new run: %q", answer)
	}
	cp.Key(ctx, true, consolePanelsRune('t'))
	replace("R-third", "third run task")
	if text := consolePanelsText(cp.View(console.StatusView{}, 120, 37)); !strings.Contains(text, "third run task") {
		t.Fatalf("paint kept the old run:\n%s", text)
	}
	if cp.Key(ctx, true, KeyEvent{Type: KeyEnter}); consolePanelsAnswer(w) == paletteRunChanged {
		t.Fatal("a repainted row was refused")
	}
}

// Before any run the panels open empty: no invented task or log rows.
func TestConsolePanelsNoRun(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	w.screen = NewScreen(nil)
	t.Cleanup(w.Close)
	path := filepath.Join(t.TempDir(), "preferences.json")
	cp := w.newConsolePanels(nil)
	cp.prefsPath = func() (string, error) { return path, nil }
	consolePanelsAdvancedOn(t, path)
	ctx := t.Context()
	if c := cp.Controls(ctx, true); c.OpenTask != nil || c.Reviews != nil || c.OpenArchitectureWeb != nil {
		t.Fatal("run actions offered without a run")
	}
	cp.Key(ctx, true, consolePanelsRune('t'))
	if text := consolePanelsText(cp.View(console.StatusView{}, 80, 21)); !strings.Contains(text, "no tasks") {
		t.Fatalf("tasks:\n%s", text)
	}
	if ok, _ := cp.Key(ctx, true, KeyEvent{Type: KeyEnter}); !ok || !cp.Open() {
		t.Fatal("Enter on an empty list")
	}
}

// Logs come from the Board's activity; filters and Esc unwind in order.
func TestConsolePanelsLogsFromBoard(t *testing.T) {
	w, cp, path := consolePanelsWorkspace(t)
	consolePanelsAdvancedOn(t, path)
	ctx := t.Context()
	if len(w.boardV2().Activity) == 0 {
		t.Fatal("fixture run has no Board activity")
	}
	cp.Key(ctx, true, consolePanelsRune('L'))
	text := consolePanelsText(cp.View(console.StatusView{}, 120, 37))
	if !strings.Contains(text, "Logs") || strings.Contains(text, "no lines match") {
		t.Fatalf("logs:\n%s", text)
	}
	for _, key := range []KeyEvent{consolePanelsRune('f'), {Type: KeyEnter}, {Type: KeyEsc}, {Type: KeyEsc}} {
		if ok, _ := cp.Key(ctx, true, key); !ok || !cp.Open() {
			t.Fatalf("logs key %+v", key)
		}
	}
	if ok, _ := cp.Key(ctx, true, KeyEvent{Type: KeyEsc}); !ok || cp.Open() {
		t.Fatal("last Esc keeps the panel")
	}
}

// The run's events come from the store in UTC, the notes of this session in
// local time: the panel shows both on the local clock. A build result that
// mentions the architecture is a build line, and Enter shows all of it.
func TestConsolePanelsLogsClockSourceAndWholeLine(t *testing.T) {
	old := time.Local
	time.Local = time.FixedZone("UTC+5", 5*3600)
	t.Cleanup(func() { time.Local = old })
	w, src := boardWorkspace(t)
	t.Cleanup(w.Close)
	path := filepath.Join(t.TempDir(), "preferences.json")
	cp := w.newConsolePanels(nil)
	cp.prefsPath = func() (string, error) { return path, nil }
	consolePanelsAdvancedOn(t, path)
	ctx := t.Context()
	// Publish the run again with its events as the store returns them.
	src.mu.Lock()
	for i := range src.events {
		src.events[i].At = src.events[i].At.UTC()
	}
	src.mu.Unlock()
	p := newMarshalPanel("R-7f3a", "codex", fakeRun(), "running")
	w.boardFeed.mu.Lock()
	w.boardFeed.runID = ""
	w.boardFeed.mu.Unlock()
	evs, _, _, err := w.boardFeed.read(ctx, src, p.RunID)
	if err != nil {
		t.Fatal(err)
	}
	p.Board = w.projectBoard(p, evs)
	w.setMarshalPanel(p)
	w.addNote("Architecture review opened.", false)
	const result = "Build finished: order-1 changed roman.py, test_roman.py on branch marshal/order-1 · your check passed. Next: merge it (/marshal merge order-1). A review first is optional. The architecture was not checked at the very end."
	w.addNote(result, false)
	b := w.boardV2()
	utc, whole := false, ""
	for _, e := range b.Activity {
		if strings.HasPrefix(e.Text, "Build finished") {
			whole = strings.Join(strings.Fields(e.Text), " ")
		}
		utc = utc || e.At.Location() == time.UTC
	}
	if !utc || !strings.HasSuffix(whole, "very end.") {
		t.Fatalf("fixture: run event in UTC %v, build line %q", utc, whole)
	}
	cp.Key(ctx, true, consolePanelsRune('L'))
	text := consolePanelsText(cp.View(console.StatusView{}, 120, 200))
	shown := map[string]bool{}
	for _, m := range regexp.MustCompile(`\d\d:\d\d:\d\d`).FindAllString(text, -1) {
		shown[m] = true
	}
	local := map[string]bool{}
	for _, e := range b.Activity {
		at := e.Last
		if at.IsZero() {
			at = e.At
		}
		local[at.Local().Format("15:04:05")] = true
	}
	for clock := range shown {
		if !local[clock] {
			t.Errorf("%s is not a local time of any event", clock)
		}
	}
	if len(shown) == 0 || !regexp.MustCompile(`build ─+ \d`).MatchString(text) || !regexp.MustCompile(`arch ─+ \d`).MatchString(text) {
		t.Errorf("clocks %v or sources are wrong:\n%s", shown, text)
	}
	for range len(b.Activity) {
		if strings.Contains(text, "› ") && strings.Contains(text[strings.Index(text, "› "):], "Build finished") {
			break
		}
		cp.Key(ctx, true, KeyEvent{Type: KeyUp})
		text = consolePanelsText(cp.View(console.StatusView{}, 120, 37))
	}
	if strings.Contains(text, "very end") {
		t.Fatal("fixture: the closed line is not cut")
	}
	cp.Key(ctx, true, KeyEvent{Type: KeyEnter})
	for _, cols := range []int{120, 80} {
		joined := strings.Join(strings.Fields(strings.ReplaceAll(consolePanelsText(cp.View(console.StatusView{}, cols, 37)), "│", " ")), " ")
		if !strings.Contains(joined, whole) {
			t.Fatalf("%d columns: the opened line is cut:\n%s", cols, joined)
		}
	}
}

// A Board link with its key and a known secret never reach the panel.
func TestConsolePanelsRedactsKnownSecrets(t *testing.T) {
	w, cp, path := consolePanelsWorkspace(t)
	consolePanelsAdvancedOn(t, path)
	w.mu.Lock()
	w.state.KnownSecrets = []string{"hunter2-value"}
	w.mu.Unlock()
	run := fakeRun()
	run.Tasks[0].Title = "use hunter2-value now"
	run.Tasks[1].Title = "see http://127.0.0.1:7777/?t=boardkey123"
	w.setMarshalPanel(newMarshalPanel("R-7f3a", "codex", run, "running"))
	cp.Key(t.Context(), true, consolePanelsRune('t'))
	text := consolePanelsText(cp.View(console.StatusView{}, 120, 37))
	if strings.Contains(text, "hunter2") || strings.Contains(text, "boardkey") || strings.Contains(text, "127.0.0.1") || !strings.Contains(text, "T-020") {
		t.Fatalf("secret in panel:\n%s", text)
	}
}

// Host readings come from the watcher's ring: each earlier sample read
// as the Board reads the latest, the current one excluded.
func TestConsolePanelsHostFromWatcher(t *testing.T) {
	w, cp, path := consolePanelsWorkspace(t)
	consolePanelsAdvancedOn(t, path)
	ctx := t.Context()
	w.hostWatch.Store(nil)
	if c := cp.Controls(ctx, true); c.Host {
		t.Fatal("Host without a watcher")
	}
	if ok, _ := cp.Key(ctx, true, consolePanelsRune('h')); ok && cp.Open() {
		t.Fatal("h opened Host without a watcher")
	}
	hw, _, clock := testWatcher(t, nil)
	steps(hw, clock, 5)
	w.hostWatch.Store(hw)
	history := consoleHostHistory(hw.snapshot(), consolePanelHistory)
	if len(history) != 4 {
		t.Fatalf("history %d, want the 4 earlier samples", len(history))
	}
	for _, h := range history {
		if h.MemPct < 0 || h.TempC <= 0 || h.DiskPct < 0 {
			t.Fatalf("measured reading lost: %+v", h)
		}
	}
	steps(hw, clock, 60)
	if n := len(consoleHostHistory(hw.snapshot(), consolePanelHistory)); n != consolePanelHistory {
		t.Fatalf("long history %d, want %d", n, consolePanelHistory)
	}
	if consoleHostHistory(hostSnapshot{}, consolePanelHistory) != nil {
		t.Fatal("history from no samples")
	}
	if ok, _ := cp.Key(ctx, true, consolePanelsRune('h')); !ok || !cp.Open() {
		t.Fatal("h does not open Host")
	}
	text := consolePanelsText(cp.View(console.StatusView{}, 80, 21))
	for _, want := range []string{"Host", "mem", "temp", "disk"} {
		if !strings.Contains(text, want) {
			t.Fatalf("host missing %s:\n%s", want, text)
		}
	}
}

// o opens the Web architecture review only from Advanced with a loaded,
// existing review; otherwise the old o keeps its meaning.
func TestConsolePanelsArchitectureWebOnly(t *testing.T) {
	w, cp, path := consolePanelsWorkspace(t)
	ctx := t.Context()
	src := &fakeArchView{}
	w.archSource = src
	w.arch.mu.Lock()
	w.arch.snap = archSnapshot{Loaded: true, Status: app.ArchitectureStatus{Exists: true}}
	w.arch.mu.Unlock()
	if ok, _ := cp.Key(ctx, true, consolePanelsRune('o')); ok || src.opens != 0 {
		t.Fatal("Simple took o")
	}
	consolePanelsAdvancedOn(t, path)
	if ok, _ := cp.Key(ctx, true, consolePanelsRune('o')); !ok || src.opens != 1 || cp.Open() {
		t.Fatal("Advanced o did not open the Web review")
	}
	w.arch.mu.Lock()
	w.arch.snap = archSnapshot{}
	w.arch.mu.Unlock()
	if ok, _ := cp.Key(ctx, true, consolePanelsRune('o')); ok || src.opens != 1 {
		t.Fatal("o opened an unloaded review")
	}
	for _, item := range cp.Items(ctx, true, true, "architecture") {
		if item.Focusable() {
			t.Fatalf("unloaded review listed: %+v", item)
		}
	}
}

// Security is listed as unavailable and does nothing by key or choice.
func TestConsolePanelsSecuritySoon(t *testing.T) {
	_, cp, path := consolePanelsWorkspace(t)
	consolePanelsAdvancedOn(t, path)
	ctx := t.Context()
	rows := cp.Items(ctx, true, true, "security")
	if len(rows) != 1 || rows[0].Focusable() || !strings.Contains(rows[0].Label, "soon") {
		t.Fatalf("security rows %+v", rows)
	}
	if ok, _ := cp.Choose(ctx, true, "security", rows[0]); ok || cp.Open() {
		t.Fatal("Security chosen")
	}
	if console.NextPanelItem(rows, -1, false) != -1 {
		t.Fatal("Security focusable")
	}
}

// Each opener in the Functions list reaches the workspace's own screen.
func TestConsolePanelsFunctionsOpeners(t *testing.T) {
	w, cp, path := consolePanelsWorkspace(t)
	consolePanelsAdvancedOn(t, path)
	w.verSource = &fakeVerifyView{}
	ctx := t.Context()
	choose := func(query string) {
		t.Helper()
		rows := cp.Items(ctx, true, true, query)
		if len(rows) != 1 {
			t.Fatalf("%s rows %+v", query, rows)
		}
		if ok, _ := cp.Choose(ctx, true, query, rows[0]); !ok {
			t.Fatalf("%s not chosen", query)
		}
	}
	choose("limits")
	if w.boardUI.homePage != homePageReady {
		t.Fatalf("Limits page %q", w.boardUI.homePage)
	}
	choose("limits")
	if w.boardUI.homePage != homePageReady {
		t.Fatal("Limits closed its own page")
	}
	choose("reviews")
	if !w.verView.Load() {
		t.Fatal("Reviews did not open Verify")
	}
	choose("chat")
	if w.verView.Load() || w.boardUI.homePage != "" {
		t.Fatal("Chat did not return home")
	}
	choose("logs")
	if !cp.Open() {
		t.Fatal("Logs not open")
	}
}

// Without the Console keys, or while the Auto / Manual question owns a and
// A, nothing is taken.
func TestConsolePanelsYieldKeys(t *testing.T) {
	w, cp, path := consolePanelsWorkspace(t)
	consolePanelsAdvancedOn(t, path)
	ctx := t.Context()
	for _, r := range "ALtho" {
		if ok, _ := cp.Key(ctx, false, consolePanelsRune(r)); ok {
			t.Fatalf("took %q without the Console keys", r)
		}
	}
	for _, r := range "ALtho" {
		event := consolePanelsRune(r)
		event.Burst = true
		if ok, _ := cp.Key(ctx, true, event); ok {
			t.Fatalf("took pasted %q", r)
		}
	}
	// The usage counts question owns t; running keeps a probe from
	// replacing the reading.
	w.v2m.mu.Lock()
	w.v2m.running, w.v2m.at = true, time.Now()
	w.v2m.probe = v2Probe{TelemetryOn: true}
	w.v2m.mu.Unlock()
	if ok, _ := cp.Key(ctx, true, consolePanelsRune('t')); ok {
		t.Fatal("t taken from the usage counts question")
	}
	w.v2m.mu.Lock()
	w.v2m.probe.Told = true
	w.v2m.mu.Unlock()
	if ok, _ := cp.Key(ctx, true, consolePanelsRune('t')); !ok || !cp.Open() {
		t.Fatal("t not free after the answer")
	}
	cp.Close()
	w.mu.Lock()
	w.boardSettings.chooseWorkMode = true
	w.mu.Unlock()
	if ok, _ := cp.Key(ctx, true, consolePanelsRune('A')); ok {
		t.Fatal("A taken from the Auto / Manual question")
	}
	if got, _ := consolePanelsPref(t, path); !got.Advanced {
		t.Fatal("A changed Advanced during the question")
	}
}

// Wide terminals get the right split, narrow ones the bottom sheet; a
// resize repaints the same selection; Close leaves nothing open.
func TestConsolePanelsGeometryAndClose(t *testing.T) {
	_, cp, path := consolePanelsWorkspace(t)
	consolePanelsAdvancedOn(t, path)
	restored := 0
	cp.capture = func() func() { return func() { restored++ } }
	cp.Key(t.Context(), true, consolePanelsRune('t'))
	wide := consolePanelsText(cp.View(console.StatusView{}, 120, 37))
	narrow := consolePanelsText(cp.View(console.StatusView{ASCII: true, Light: true}, 80, 21))
	if strings.Contains(wide, "┌") || !strings.Contains(narrow, "+") || strings.ContainsRune(narrow, '┌') {
		t.Fatalf("geometry\nwide:\n%s\nnarrow:\n%s", wide, narrow)
	}
	cp.Close()
	if cp.Open() || cp.View(console.StatusView{}, 120, 37) != nil || restored != 1 {
		t.Fatal("Close left a panel")
	}
	cp.Close()
	if restored != 1 {
		t.Fatal("restore ran twice")
	}
}
