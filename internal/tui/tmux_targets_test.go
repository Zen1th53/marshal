package tui

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/tmux"
)

// Every project shares one tmux server, so a target that names a session by
// its bare name also reaches another session whose name it prefixes, or
// matches by pattern once its own is gone: a trial saw another project's
// Board in this project's Board pane. Two projects' commands never target
// each other: each names its own session exactly (=name) or an immutable
// window or pane ID.
func TestTwoProjectsNeverTargetEachOther(t *testing.T) {
	ctx := context.Background()
	a := quitTestWorkspace(t)
	log := quitFakeTmux(t, a, "")
	b := quitTestWorkspace(t)
	b.tmuxPath = a.tmuxPath
	// b's name starts with a's: a bare "-t marshal-app-1234abcd" would reach
	// b as soon as a's session is gone.
	sessions := map[*Workspace]string{a: "marshal-app-1234abcd", b: "marshal-app-1234abcd-2"}
	for w, s := range sessions {
		w.tmuxSession, w.tmuxMarshalWin = s, "marshal"
		w.tmuxActiveWins["chat"] = &activeTmuxAgent{id: "chat", role: "marshal-chat", paneID: "%9", windowID: "@9", launchOrigin: nativeLaunchOperator}
	}
	for _, w := range []*Workspace{a, b} {
		w.tmuxMu.Lock()
		target := w.marshalTarget()
		w.tmuxMu.Unlock()
		_ = tmux.SelectWindow(ctx, target)
		_ = w.permissionBusy()
		_, _ = tmux.ListPanes(ctx, w.tmuxSession)
		_ = tmux.HasSession(ctx, w.tmuxSession)
		w.returnFromExitedAgent(ctx, w.tmuxActiveWins["chat"])
	}
	got := readLog(t, log)
	if got == "" {
		t.Fatal("no tmux command was logged")
	}
	flag := regexp.MustCompile(`-t ['"]?([^ '"]+)`)
	for _, line := range strings.Split(strings.TrimSpace(got), "\n") {
		for _, m := range flag.FindAllStringSubmatch(line, -1) {
			target := m[1]
			if strings.HasPrefix(target, "%") || strings.HasPrefix(target, "@") || strings.HasPrefix(target, "$") || strings.HasPrefix(target, "=") {
				continue
			}
			t.Errorf("a target that is neither exact nor an ID: %q in %q", target, line)
		}
	}
	if tmux.ExactSession("marshal-app-1234abcd") != "=marshal-app-1234abcd" || tmux.SessionWindow("s", "marshal") != "=s:=marshal" || tmux.SessionWindow("s", "@3") != "=s:@3" {
		t.Fatal("ExactSession or SessionWindow does not name the session exactly")
	}
}

// Without TMUX_PANE this terminal's pane is unknown: asking the shared server
// for "the current pane" named the pane of whichever client was active last,
// another project's Board among them.
func TestCurrentPaneNeedsTmuxPane(t *testing.T) {
	t.Setenv("TMUX_PANE", "")
	if pane, err := tmux.CurrentPaneID(context.Background()); err == nil || pane != "" {
		t.Fatalf("CurrentPaneID without TMUX_PANE = %q, %v", pane, err)
	}
}
