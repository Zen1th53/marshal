//go:build linux

package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tmux"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// q then Enter on the "what next?" card ends the tmux session
// MARSHAL made: the chat docked beside the Board and every worker view are
// closed and the Board's own pane closes with the process, so the attach
// that showed the session returns the operator to the shell. Before, the
// chat went back to its own window and stayed: with the Board gone tmux
// showed it full screen, and only detaching got the operator out.
func TestQuitFromNextCardEndsOwnedSession(t *testing.T) {
	f := newDockFake(t, 200)
	w, _ := dockWorkspace(t)
	w.theme = NewTheme(ThemeNoColor, true, false)
	w.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
	w.homeBoard = true
	f.pane("%7", "@1", 200)
	f.pane("%8", "@2", 200)
	// The finished worker left a pane in the owned session.
	ctx := context.Background()
	f.write("owned", "1")
	f.write("panes", strings.Join([]string{
		"%0\t@0\tmarshal\t1\t0\t0\t0\t",
		"%7\t@1\tmarshal-chat-x\t2\t0\t0\t0\t",
		"%8\t@2\tmarshal-task-a\t3\t0\t0\t0\t",
	}, "\n"))

	w.openNext(boardmodel.RunHead{ID: "run", State: marshal.Closed, Done: 1, Total: 1})
	if w.handleTerminalKey(ctx, runeKey('q')) || !answerQuitAfterSettle(t, w) {
		t.Fatal("q then Enter did not quit the idle session")
	}
	w.Close()
	w.endOwnedSession()
	log := f.take()
	mustContain(t, log,
		"show-options -qv -t ="+w.tmuxSession+": @marshal_owned",
		"set-option -p -t %0 remain-on-exit off",
		"kill-pane -t %7",
		"kill-pane -t %8",
	)
	mustNotContain(t, log, "kill-pane -t %0", "kill-session")
	w.tmuxMu.Lock()
	left := len(w.tmuxActiveWins)
	w.tmuxMu.Unlock()
	if left != 0 {
		t.Fatalf("%d agents still listed as running after the session ended", left)
	}
}

// In the owner's own session no window is closed, a chat window of an earlier
// version included.
func TestQuitLeavesSessionNotOwned(t *testing.T) {
	f := newDockFake(t, 200)
	w, _ := dockWorkspace(t)
	f.pane("%7", "@1", 200)
	f.write("panes", "%0\t@0\tmarshal\t1\t0\t0\t\n%7\t@1\tmarshal-chat-x\t2\t0\t0\t\n")
	w.Close()
	w.endOwnedSession()
	log := f.take()
	mustNotContain(t, log, "kill-pane", "kill-session", "remain-on-exit off")
}

// dockFake is a fake tmux that keeps just enough pane state: which window each
// pane is in and its width. The Board is %0 in @0.
type dockFake struct {
	t    *testing.T
	dir  string
	log  string
	seen int
}

func newDockFake(t *testing.T, windowCols int) *dockFake {
	t.Helper()
	dir := t.TempDir()
	f := &dockFake{t: t, dir: dir, log: filepath.Join(dir, "argv.log")}
	script := fmt.Sprintf(`#!/bin/sh
d=%q
# Log on exit, after the effect: a test that sees a command logged may rely
# on its effect.
args="$*"
trap 'echo "$args" >> "$d/argv.log"' EXIT
target=""; prev=""; width=""; src=""
for a in "$@"; do
  case "$prev" in -t) target="$a";; -l|-x) width="$a";; -s) src="$a";; esac
  prev="$a"
done
key() { printf '%%s' "$1" | tr -d '%%'; }
case "$1" in
  display-message)
    case "$*" in
      *"#{pane_dead} #{pane_dead_status}"*) echo "0 0"; exit 0;;
      *"#{pane_active}"*) [ -f "$d/active" ] && cat "$d/active"; exit 0;;
      *"#{pane_id} #{window_id} #{window_width} #{pane_width}"*)
        ww=$(cat "$d/winw")
        if [ "$target" = "%%0" ]; then
          printf '%%%%0 @0 %%s %%s\n' "$ww" "$ww"; exit 0
        fi
        k=$(key "$target")
        [ -f "$d/win_$k" ] || exit 1
        printf '%%s %%s %%s %%s\n' "$target" "$(cat "$d/win_$k")" "$ww" "$(cat "$d/w_$k")"
        exit 0;;
      *"#{session_id}"*) printf '$0\n'; exit 0;;
      *"#{session_name}:#{window_id}"*) printf 'test-session:@0\n'; exit 0;;
      *"#{pane_id}"*)
        k=$(key "$target")
        if [ "$target" = "%%0" ] || [ -f "$d/win_$k" ]; then printf '%%s\n' "$target"; fi
        exit 0;;
    esac;;
  show-options) [ -f "$d/owned" ] && cat "$d/owned"; exit 0;;
  set-option)
    if [ "$4" = "status-format[0]" ] && [ -f "$d/fail-status-format" ]; then
      echo 'status format rejected' >&2; exit 1
    fi;;
  list-panes) [ -f "$d/panes" ] && cat "$d/panes"; exit 0;;
  join-pane) k=$(key "$src"); echo @0 > "$d/win_$k"; echo "$width" > "$d/w_$k";;
  break-pane) k=$(key "$src"); echo @9 > "$d/win_$k";;
  resize-pane) k=$(key "$target"); echo "$width" > "$d/w_$k";;
esac
exit 0
`, dir)
	path := filepath.Join(dir, "tmux")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	f.setWindow(windowCols)
	tmux.SetBinaryPath(path)
	t.Cleanup(tmux.ResetBinaryPath)
	return f
}

func (f *dockFake) setWindow(cols int) {
	f.write("winw", strconv.Itoa(cols))
}

// pane creates a chat pane in its own window.
func (f *dockFake) pane(id, window string, width int) {
	k := strings.TrimPrefix(id, "%")
	f.write("win_"+k, window)
	f.write("w_"+k, strconv.Itoa(width))
}

func (f *dockFake) write(name, value string) {
	if err := os.WriteFile(filepath.Join(f.dir, name), []byte(value+"\n"), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// take returns the complete commands logged since the last take. The log is
// only appended to, so a command the fake is still writing is never lost.
func (f *dockFake) take() string {
	data, _ := os.ReadFile(f.log)
	data = data[min(f.seen, len(data)):]
	if i := strings.LastIndexByte(string(data), '\n'); i >= 0 {
		data = data[:i+1]
	} else {
		data = nil
	}
	f.seen += len(data)
	return string(data)
}

func dockWorkspace(t *testing.T) (*Workspace, *activeTmuxAgent) {
	t.Helper()
	t.Setenv("TMUX", "/tmp/tmux-dock-test/default,1,0")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "1")
	w := NewWorkspace(nil, "test-proj", "test-session")
	w.workDir = t.TempDir()
	w.tmuxSession = fixtureTmuxNamespace(t, w.workDir)
	w.tmuxMarshalPaneID = "%0"
	chat := &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", paneID: "%7", window: "marshal-chat-x", windowID: "@1"}
	w.tmuxMu.Lock()
	w.tmuxActiveWins[chat.id] = chat
	w.tmuxMu.Unlock()
	w.tmuxPath = "tmux"
	return w, chat
}

func mustContain(t *testing.T, log string, want ...string) {
	t.Helper()
	for _, s := range want {
		if !strings.Contains(log, s) {
			t.Fatalf("missing %q in tmux calls:\n%s", s, log)
		}
	}
}

func mustNotContain(t *testing.T, log string, bad ...string) {
	t.Helper()
	for _, s := range bad {
		if strings.Contains(log, s) {
			t.Fatalf("unexpected %q in tmux calls:\n%s", s, log)
		}
	}
}
