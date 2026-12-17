//go:build linux

package tui

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

// TestStatusLineOwnedSessionOnly: in a session Marshal made, the status line
// carries the vitals row and, once the chat is docked, the title row; the
// [m] click is bound only in the dock's own key tables (never root, never a
// key the chat types), and quit unbinds it and gives the status line back.
// In a session the operator made nothing of this is installed and the titles
// stay on the pane borders.
func TestStatusLineOwnedSessionOnly(t *testing.T) {
	for _, owned := range []bool{true, false} {
		t.Run(map[bool]string{true: "owned", false: "operator's"}[owned], func(t *testing.T) {
			f := newDockFake(t, 160)
			if owned {
				f.write("owned", "1")
			}
			w, chat := dockWorkspace(t)
			f.pane(chat.paneID, "@1", 160)
			// The chat's title names the model the Codex chat was started
			// with (--model), not the model of Codex's newest session, which
			// can be a worker's (Unreleased: "The Board names the Marshal
			// model you configured for a Codex chat").
			chat.provider, chat.args = "codex", []string{"--model", "gpt-6.1-sol"}
			now := time.Now()
			w.storeUsage([]usage.Quota{{Provider: "codex", Known: true, AsOf: now, Model: "gpt-6.2-astra",
				Windows: []usage.Window{codexWindow(now)}}})
			ctx := context.Background()
			dt, bt := dockKeyTable(w.providerRoot()), boardDockKeyTable(w.providerRoot())
			if err := w.reconcileDock(ctx); err != nil {
				t.Fatal(err)
			}
			if err := w.reconcileStatus(ctx, true); err != nil {
				t.Fatal(err)
			}
			log := f.take()
			mustNotContain(t, log, "bind-key -T root", "bind-key -n", "bind-key -T "+dt+" m ", "bind-key -T "+bt+" m ")
			if !owned {
				mustNotContain(t, log, "status-format", dockClickKey)
				mustContain(t, log, "pane-border-status top", "@marshal_dock_title")
				if w.vitalsInStatus() {
					t.Fatal("an operator's session reports the vitals in its status line")
				}
				return
			}
			mustContain(t, log,
				"set-option -t ="+w.tmuxSession+": status-position top",
				"set-option -t ="+w.tmuxSession+": status-format[0] ",
				"set-option -t ="+w.tmuxSession+": status-format[1] #{?#{==:#{window_id},@0},",
				"set-option -t ="+w.tmuxSession+": status 2",
				"bind-key -T "+dt+" "+dockClickKey+" if-shell -F ",
				"bind-key -T "+bt+" "+dockClickKey+" if-shell -F ",
				"select-pane -t %0 ; send-keys -t %0 -H 1b 5b 39 30 30 31 7e",
				"GPT-6.1-Sol",
			)
			mustNotContain(t, log, "pane-border-status top", "@marshal_dock_title")
			if !w.vitalsInStatus() {
				t.Fatal("the status line does not report the vitals row")
			}
			// The click lands on [m]: the binding's range is where the title
			// puts it, the marker's width in.
			title, at := w.dockTitleAt(chat, dockWidth(160), true)
			if !strings.Contains(title, "GPT-6.1-Sol") || strings.Contains(title, "Astra") {
				t.Fatalf("dock title does not name the chat's configured model: %q", title)
			}
			x0 := dockMarkerW + at
			if !strings.HasPrefix(string([]rune(title)[at:]), "[m]") ||
				!strings.Contains(log, "#{e|>=:#{mouse_x},"+strconv.Itoa(x0)+"},#{e|<:#{mouse_x},"+strconv.Itoa(x0+3)+"}") {
				t.Fatalf("click range for [m] at %d in %q not bound:\n%s", x0, title, log)
			}

			// Quit: the dock unbinds its tables, the status line is restored.
			w.dock.enabled = false
			if err := w.reconcileDock(ctx); err != nil {
				t.Fatal(err)
			}
			w.endStatus()
			log = f.take()
			mustContain(t, log, "unbind-key -q -a -T "+dt, "unbind-key -q -a -T "+bt,
				"-t ="+w.tmuxSession+": status-format[0]", "-t ="+w.tmuxSession+": status-position")
			if w.vitalsInStatus() {
				t.Fatal("vitals still reported in the status line after quit")
			}
			// Undocked, the status line is back to the vitals row alone.
			if d := w.status.dock.Load(); d != nil {
				t.Fatalf("dock title row kept after undock: %+v", d)
			}
		})
	}
}

func TestStartupStatusLineSuccessIsSilent(t *testing.T) {
	f := newDockFake(t, 160)
	f.write("owned", "1")
	w, _ := dockWorkspace(t)
	w.manualModeSeen.Store(true)
	stop := startStatusForTest(t, w)
	waitFor(t, w.vitalsInStatus)
	stop()

	mustContain(t, f.take(), "set-option -t ="+w.tmuxSession+": status-format[0] ")
	if notes := w.noteList(); len(notes) != 0 {
		t.Fatalf("successful status setup recorded Activity: %+v", notes)
	}
}

func TestStartupStatusLineFailureActivity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		manual bool
	}{
		{"Manual", true},
		{"Auto", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDockFake(t, 160)
			f.write("owned", "1")
			f.write("fail-status-format", "1")
			w, _ := dockWorkspace(t)
			w.manualModeSeen.Store(tc.manual)
			stop := startStatusForTest(t, w)
			waitFor(t, func() bool { return w.noteSeq() > 0 })

			if editionExtreme {
				// A third attempt proves the second failure has already
				// been handled by the startup loop.
				command := "set-option -t =" + w.tmuxSession + ": status-format[0] "
				attempts := 0
				for minAttempts := 2; minAttempts <= 3; minAttempts++ {
					w.kickStatus()
					waitFor(t, func() bool {
						attempts += strings.Count(f.take(), command)
						return attempts >= minAttempts
					})
				}
			}
			stop()

			notes := w.noteList()
			if len(notes) != 1 {
				t.Fatalf("expected one status failure in Activity, got %+v", notes)
			}
			if editionExtreme {
				const want = "Could not set the Marshal status line."
				if notes[0].Text != want || w.state.LastOutput != want {
					t.Fatalf("expected one plain failure sentence, got Activity %q and output %q", notes[0].Text, w.state.LastOutput)
				}
			} else {
				mustContain(t, notes[0].Text, "Marshal status line: tmux [set-option ", "#[fg=", "status format rejected")
			}
		})
	}
}

func TestStartupStatusLineNoGeometryIsOnePlainSentence(t *testing.T) {
	f := newDockFake(t, 0)
	f.write("owned", "1")
	w, _ := dockWorkspace(t)
	w.manualModeSeen.Store(true)
	stop := startStatusForTest(t, w)
	if !editionExtreme {
		time.Sleep(200 * time.Millisecond)
		stop()
		if notes := w.noteList(); len(notes) != 0 {
			t.Fatalf("governed status line changed: %+v", notes)
		}
		return
	}
	waitFor(t, func() bool { return w.noteSeq() > 0 })
	w.kickStatus()
	time.Sleep(200 * time.Millisecond)
	stop()
	notes := w.noteList()
	const want = "Could not set the Marshal status line."
	if len(notes) != 1 || notes[0].Text != want {
		t.Fatalf("expected one plain sentence, got %+v", notes)
	}
}

func startStatusForTest(t *testing.T, w *Workspace) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	stop := func() {
		cancel()
		w.workers.wg.Wait()
	}
	t.Cleanup(stop)
	w.startStatus(ctx)
	return stop
}
