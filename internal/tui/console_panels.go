package tui

import (
	"context"
	"math"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// consolePanelHistory is how many earlier host readings the Host panel
// draws behind the current one. The panel keeps at most 40 in all.
const consolePanelHistory = 39

// consolePanels binds the Console Advanced panels to the workspace: the
// Board's activity, tasks and host figures, the shared Console preference
// for Advanced, and the existing openers for tasks, views and the Web
// architecture review. One per Console session. It starts no goroutine,
// timer or watcher; it reads only when the shell calls it.
//
// The shell owner calls, in this order of priority:
//   - Key after every higher-priority handler (an open editor, a decision,
//     a legacy view, the palette while it filters), with keys reporting
//     that the Console KEYS context owns input now;
//   - Items for the help list (palette=false) and the Functions list
//     (palette=true), and Choose on Enter or click with the painted item;
//   - View when painting the conversation area, excluding pinned rows;
//   - Close when the Console is left or the workspace is replaced.
type consolePanels struct {
	w       *Workspace
	actor   string // who is attached, and saves
	panels  console.Panels
	capture func() func()
	// prefsPath locates the shared user preferences; tests use a temp file.
	prefsPath func() (string, error)
	// last is the controls of the latest input call; View paints with them
	// so a repaint does no file read.
	last console.PanelControls
	// saveNote is the refusal of the last Advanced save, shown once as the
	// local hint.
	saveNote string
	// runID is the run whose tasks the open panel shows. A task opens only
	// while that run is still the workspace's run.
	runID string
	// block is the panel painted last with the places a click takes.
	block paintedBlock
}

// newConsolePanels returns the adapter for the Console session of actor. capture,
// when not nil, records the Console's focus and selection and returns the
// one-shot function that puts them back when the panel closes.
func (w *Workspace) newConsolePanels(actor string, capture func() func()) *consolePanels {
	return &consolePanels{w: w, actor: actor, capture: capture, prefsPath: settingscatalog.PreferencesPath}
}

// consoleAdvancedPreference reads the effective shared Console preference.
// writable is false when the record is damaged or newer: its display
// fallback must never be saved over the original.
func (cp *consolePanels) consoleAdvancedPreference() (pref settingscatalog.ConsolePreference, revision int64, writable bool) {
	path, err := cp.prefsPath()
	if err != nil {
		return settingscatalog.DefaultConsolePreference(), 0, false
	}
	p, err := settingscatalog.ReadPreferences(path)
	if err != nil {
		return settingscatalog.DefaultConsolePreference(), 0, false
	}
	pref, err = settingscatalog.ConsolePreferenceFor(p)
	if err != nil {
		return pref, p.Revision, false
	}
	return pref, p.Revision, true
}

// setAdvanced saves only Advanced, keeping the layout, hidden positions and
// backdrop of the record it read. A record changed meanwhile is refused by
// the revision check and nothing is written.
func (cp *consolePanels) setAdvanced(pref settingscatalog.ConsolePreference, revision int64, on bool) {
	path, err := cp.prefsPath()
	if err == nil {
		pref.Advanced = on
		_, err = settingscatalog.ApplyConsolePreference(path, pref, cp.actor, revision)
	}
	if err != nil {
		cp.w.logTUIError("console advanced", err)
		cp.saveNote = "Advanced was not saved. Press A again."
		return
	}
	cp.saveNote = ""
	cp.w.requestRepaint()
}

// consoleKeysFree reports whether no Board question owns the Console keys.
// The first-start Auto / Manual question answers a and A.
func (w *Workspace) consoleKeysFree() bool {
	return w.boardWorkModeChosen()
}

// Controls builds the capabilities from the workspace as it is now. Only
// openers the workspace can run are supplied; a nil one hides its entry.
func (cp *consolePanels) Controls(ctx context.Context, keys bool) console.PanelControls {
	w := cp.w
	pref, revision, writable := cp.consoleAdvancedPreference()
	c := console.PanelControls{
		Keys:     keys && w.consoleKeysFree(),
		Advanced: pref.Advanced,
		Logs:     true,
		Tasks:    true,
		Host:     w.hostWatch.Load() != nil,
		Capture:  cp.capture,
	}
	if writable {
		c.SetAdvanced = func(on bool) { cp.setAdvanced(pref, revision, on) }
	}
	// The Architecture view's own o: a loaded, existing review only.
	if src := w.archSrc(); src != nil {
		if snap := w.paintArchState().Snap; snap.Loaded && snap.Status.Exists {
			c.OpenArchitectureWeb = src.Open
		}
	}
	c.Chat = func() {
		w.closeBodyViews()
		w.boardUI.homePage = ""
	}
	if w.boardVisible() && w.hasRun() && w.verifySrc() != nil {
		c.Reviews = w.openVerifyView
	}
	c.Settings = func() { w.runCommand(ctx, "/marshal settings") }
	if w.marshalPanel() != nil {
		c.OpenTask = func(id string) {
			// The palette's "Inspect task" path, refused when the run
			// changed after the panel last read its tasks.
			if w.paletteRunCurrent(cp.runID) {
				w.enterPageRow(homePageRun, "task:"+id)
			}
		}
	}
	cp.last = c
	return c
}

// consolePanelKey is the Console's normalized name for a key, "" for keys
// the panels never take.
func consolePanelKey(event KeyEvent) string {
	switch event.Type {
	case KeyRune:
		return string(event.Rune)
	case KeyEnter:
		return "enter"
	case KeyEsc:
		return "esc"
	case KeyUp:
		return "up"
	case KeyDown:
		return "down"
	}
	return ""
}

// Key offers one key to the panels. A false result passes the key on to the
// old key map unchanged. hint belongs in the local hint line only.
func (cp *consolePanels) Key(ctx context.Context, keys bool, event KeyEvent) (handled bool, hint string) {
	key := consolePanelKey(event)
	// Pasted text is never a deliberate key, and t answers the usage
	// counts question while it is on screen.
	if key == "" || !keys || event.Burst || key == "t" && cp.w.usageAsked(cp.w.boardV2()) {
		return false, ""
	}
	handled, hint = cp.panels.Key(cp.Controls(ctx, keys), key)
	if handled {
		if note := cp.settle(ctx, keys); note != "" {
			hint = note
		}
	}
	return handled, hint
}

// settle follows a handled key or choice: it reads the open panel's data and
// returns the refusal of an Advanced save, once.
func (cp *consolePanels) settle(ctx context.Context, keys bool) string {
	cp.Controls(ctx, keys)
	cp.Sync()
	note := cp.saveNote
	cp.saveNote = ""
	return note
}

// Items lists the Console additions for the help (palette=false) or the
// Functions list (palette=true), filtered by query.
func (cp *consolePanels) Items(ctx context.Context, keys, palette bool, query string) []console.PanelItem {
	return cp.Controls(ctx, keys).Items(palette, query)
}

// Choose runs a Functions row on Enter or click. It rechecks the current
// capabilities, so a stale or unavailable row does nothing. hint is for the
// local hint line, as Key's is.
func (cp *consolePanels) Choose(ctx context.Context, keys bool, query string, item console.PanelItem) (handled bool, hint string) {
	if !cp.panels.Choose(cp.Controls(ctx, keys), query, item) {
		return false, ""
	}
	return true, cp.settle(ctx, keys)
}

// Sync feeds the open panel the current Board with the controls of the
// latest Controls call. View calls it before painting an open panel. When
// the shared preference may have changed (a Web edit, a restart), the shell
// calls Controls first; a panel whose capability went away closes here.
func (cp *consolePanels) Sync() {
	if !cp.panels.Open() {
		return
	}
	// The run is read before its tasks: a run replaced in between is
	// refused when a task opens.
	cp.runID = ""
	if p := cp.w.marshalPanel(); p != nil {
		cp.runID = p.RunID
	}
	cp.panels.Sync(cp.last, cp.snapshot())
}

// snapshot is the Board the terminal paints, with the earlier measured
// host readings and the session's known secrets for redaction.
func (cp *consolePanels) snapshot() console.PanelSnapshot {
	w := cp.w
	s := console.PanelSnapshot{Board: w.boardV2(), EventFields: consoleEventFields, KnownSecrets: append([]string(nil), w.GetUIState().KnownSecrets...)}
	if h := w.hostWatch.Load(); h != nil {
		s.History = consoleHostHistory(h.snapshot(), consolePanelHistory)
	}
	return s
}

// consoleEventFields is what a line of the Board says about its own origin.
func consoleEventFields(e vm.Event) console.PanelFields {
	return console.PanelFields{ID: e.ID, Task: e.Task, Branch: e.Branch}
}

// consoleHostHistory replays the watcher's ring: each earlier sample is
// read the way the Board reads the latest one (collectV2System), with -1
// for what that sample did not measure. The current sample is excluded;
// the Board's System carries it.
func consoleHostHistory(snap hostSnapshot, n int) []vm.System {
	if len(snap.Samples) < 2 {
		return nil
	}
	var out []vm.System
	for end := max(1, len(snap.Samples)-n); end < len(snap.Samples); end++ {
		prefix := snap
		prefix.Samples = snap.Samples[:end]
		out = append(out, consoleHostReading(prefix))
	}
	return out
}

func consoleHostReading(snap hostSnapshot) vm.System {
	s := vm.System{CPUPct: -1, MemPct: -1, DiskPct: -1, TempC: -1}
	if pct, ok := snap.cpuBusy(); ok {
		s.CPUPct = int(math.Round(pct))
	}
	if last, ok := snap.memorySample(); ok {
		s.MemPct = int(math.Round(float64(last.MemTotalBytes-last.MemAvailableBytes) / float64(last.MemTotalBytes) * 100))
	}
	c := snap.chip()
	if c.TempKnown {
		s.TempC = int(math.Round(c.Temp))
	}
	if c.DiskKnown {
		s.DiskPct = c.DiskPct
	}
	return s
}

// View paints the open panel, bottom-right anchored in the conversation
// area of cols by height cells: a right split from 100 columns, a bottom
// sheet below. It returns nil when no panel is open.
func (cp *consolePanels) View(v console.StatusView, cols, height int) []string {
	if !cp.panels.Open() {
		return nil
	}
	cp.Sync()
	cp.block = paintedBlock{lines: cp.panels.Panel(cp.last, v, cols, height)}
	for _, place := range cp.panels.Places() {
		cp.block.hits = append(cp.block.hits, boardHit{kind: hitKey, row: place.Row, x0: place.X0, x1: place.X1,
			id: "panel:" + place.Name(), free: true, to: func(ctx context.Context, _ KeyEvent) { clickCall.panel(cp, ctx, place) }})
	}
	return cp.block.lines
}

// click is a click on a place of the open panel: it chooses the row and sends its
// key the way the keyboard does.
func (cp *consolePanels) click(ctx context.Context, place console.PanelPlace) {
	if c := cp.w.consoleMount; c == nil || c.panels != cp || !cp.panels.Point(place) {
		return
	}
	switch place.Key {
	case "esc":
		cp.w.consoleMount.closePanels()
	case "enter":
		cp.w.consolePanelInput(ctx, KeyEvent{Type: KeyEnter})
	default:
		cp.w.consolePanelInput(ctx, KeyEvent{Type: KeyRune, Rune: rune(place.Key[0])})
	}
}

// Open reports whether a panel holds the Console keys.
func (cp *consolePanels) Open() bool { return cp.panels.Open() }

// Close closes the open panel and restores the captured focus. Call it when
// the Console is left; it leaves nothing running.
func (cp *consolePanels) Close() {
	cp.panels.Close()
	cp.saveNote, cp.runID = "", ""
}
