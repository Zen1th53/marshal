package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/statepath"
)

type attnSnapshot struct {
	observed, needsYou, closed, stopped bool
	runID, stopNote                     string
	// waiting is how many decisions wait; exact is false for "at least".
	waiting int
	exact   bool
	seen    map[string]time.Time
}
type attnEvent struct{ kind, title, body, runID string }
type notifier interface {
	Bell() error
	Notify(context.Context, string, string) error
}
type attentionState struct {
	mu       sync.Mutex
	started  bool
	previous attnSnapshot
	now      func() time.Time
	notifier notifier
	failures map[string]bool
	program  programState // what the terminal was told last
}

// replying reports that Marshal worked or answered when it was last looked at.
func (a *attentionState) replying() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.program.state == "working"
}

func (w *Workspace) attentionNow() attnSnapshot {
	w.mu.RLock()
	p := w.state.Marshal
	w.mu.RUnlock()
	v := w.stopVisual(p)
	v.gates = w.ownerGates(p)
	v.guard, _, _, _ = w.guardPaint()
	s, stopped := v.stopNotice()
	needs := v.ownerWaits()
	if stopped {
		needs = s.waiting
	}
	return attnSnapshot{observed: true, needsYou: needs, runID: v.board.Run.ID, closed: v.board.Run.State == marshal.Closed, stopped: stopped && !s.waiting, stopNote: s.reason}
}

// attentionEdges does not mutate either snapshot, including its dedup history.
func attentionEdges(prev, next attnSnapshot, now time.Time) []attnEvent {
	if !prev.observed || prev.runID != next.runID {
		return nil
	}
	var out []attnEvent
	add := func(kind, title, body string) {
		if at, ok := prev.seen[kind+":"+next.runID]; kind != "closed" && ok && now.Sub(at) < 30*time.Second {
			return
		}
		out = append(out, attnEvent{kind, title, body, next.runID})
	}
	if !prev.needsYou && next.needsYou || next.waiting > prev.waiting {
		body := "The Marshal needs you. Open the Board."
		if next.waiting > 0 && next.exact {
			body = fmt.Sprintf("%d %s", next.waiting, pickWord(next.waiting, "decision waits", "decisions wait"))
		}
		add("attention", "Marshal needs you", body)
	}
	if !prev.closed && next.closed {
		add("closed", "Run finished", "The run finished.")
	}
	if next.stopped && !next.closed && (!prev.stopped || prev.stopNote != next.stopNote) {
		add("stopped", "Run stopped", next.stopNote)
	}
	return out
}

func (w *Workspace) attentionPoll(ctx context.Context) {
	next := w.attentionNow()
	board := w.boardV2()
	next.waiting, next.exact = newDecisions(board)
	program := programStateOf(board)
	w.terminal.showProgram(program)
	a := &w.attn
	a.mu.Lock()
	a.program = program
	now := time.Now()
	if a.now != nil {
		now = a.now()
	}
	events := attentionEdges(a.previous, next, now)
	next.seen = make(map[string]time.Time)
	if a.previous.runID == next.runID {
		for key, at := range a.previous.seen {
			next.seen[key] = at
		}
	}
	for _, e := range events {
		next.seen[e.kind+":"+e.runID] = now
	}
	a.previous = next
	n := a.notifier
	if n == nil {
		n = &desktopNotifier{root: w.providerRoot(), terminal: w.terminal, DesktopNotifier: app.NewDesktopNotifier()}
		a.notifier = n
	}
	a.mu.Unlock()
	if len(events) == 0 || !attentionEnabled(w.providerRoot()) {
		return
	}
	for _, e := range events {
		// The bell is for the owner being needed (a From-you card) or a run being
		// done; a stop that asks nothing is a desktop notification only.
		if e.kind == "attention" || e.kind == "closed" {
			w.attentionFailure("bell", n.Bell()) // Poll runs on the input loop.
		}
		go func(e attnEvent) { w.attentionFailure("desktop", n.Notify(ctx, e.title, e.body)) }(e)
	}
}

func (w *Workspace) attentionFailure(kind string, err error) {
	if err == nil {
		return
	}
	a := &w.attn
	a.mu.Lock()
	if a.failures == nil {
		a.failures = make(map[string]bool)
	}
	first := !a.failures[kind]
	a.failures[kind] = true
	a.mu.Unlock()
	if !first {
		return
	}
	// A tool that is not installed is not a failure: the note says how to get it.
	var missing *app.MissingNotifierError
	if errors.As(err, &missing) {
		if headlessDisplay() || v2Getenv("SSH_CONNECTION") != "" {
			return // no tool could show a notice where the owner is
		}
		w.addNote(missing.Error(), false)
	} else {
		w.addNote(fmt.Sprintf("Notification %s failed: %v", kind, err), true)
	}
}

func (w *Workspace) startAttention(ctx context.Context) {
	a := &w.attn
	a.mu.Lock()
	if a.started {
		a.mu.Unlock()
		return
	}
	a.started = true
	a.mu.Unlock()
	go func() {
		if ctx.Err() != nil {
			return
		}
		if !w.postUI(ctx, func() { w.attentionPoll(ctx) }) {
			return
		}
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !w.postUI(ctx, func() { w.attentionPoll(ctx) }) {
					return
				}
			}
		}
	}()
}

// desktopNotifier rings this terminal's bell and raises its notices; where the
// terminal has none, the notifier the application chose for this machine does.
type desktopNotifier struct {
	root     string
	terminal *Terminal
	*app.DesktopNotifier
}

func (n *desktopNotifier) Bell() error {
	if n.terminal != nil {
		return n.terminal.Bell()
	}
	return nil
}

// Notify raises one notice: the terminal's own where it is known to have them,
// else the desktop's. Of several open windows of a project, one raises it.
func (n *desktopNotifier) Notify(ctx context.Context, title, body string) error {
	if !n.HasTurn(n.root) {
		return nil
	}
	text := body
	if title == "Run stopped" {
		text = "The run stopped. " + body
	}
	if n.terminal.notice("Marshal: " + text) {
		return nil
	}
	return n.DesktopNotifier.Notify(ctx, title, body)
}

func attentionPath(root string) string { return filepath.Join(root, statepath.DirName, "notify") }
func attentionEnabled(root string) bool {
	if root == "" || statepath.CheckPath(root, attentionPath(root)) != nil {
		return true
	}
	p, err := settingscatalog.ReadScopedPreference(attentionPath(root), "notifications")
	return err != nil || settingscatalog.Preference(p, "notifications") != "off"
}
func saveAttention(root, value string) error {
	if root == "" {
		return fmt.Errorf("no project is open")
	}
	path := attentionPath(root)
	if err := statepath.CheckPath(root, path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	_, err := settingscatalog.WriteScopedPreference(path, "notifications", value, "owner")
	return err
}

// notifyCommand is the old /notify spelling of the notifications setting. It
// writes through the same applyFileSetting path as /marshal settings
// notifications and the Settings view, so there is one setting and one
// history; the command stays as an alias but is no longer listed.
func (w *Workspace) notifyCommand(args []string) string {
	root := w.providerRoot()
	if len(args) > 1 || (len(args) == 1 && args[0] != "status" && args[0] != "on" && args[0] != "off") {
		msg := "Usage: /marshal settings notifications on|off (alias: /notify on|off|status)"
		w.addNote(msg, true)
		return msg
	}
	if len(args) == 1 && args[0] != "status" {
		if root == "" {
			msg := "Notifications: no project is open"
			w.addNote(msg, true)
			return msg
		}
		if _, err := w.applyFileSetting("notifications", args[0], "owner"); err != nil {
			msg := "Notifications: " + err.Error()
			w.addNote(msg, true)
			return msg
		}
	}
	status := "on"
	if !attentionEnabled(root) {
		status = "off"
	}
	msg := fmt.Sprintf("Notifications %s for this project (%s)", status, attentionPath(root))
	if len(args) == 0 {
		msg += "\nChange it with /marshal settings notifications on|off (bare /notify changes nothing)"
	}
	w.addNote(msg, false)
	return msg
}
