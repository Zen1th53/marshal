//go:build linux

package tui

import (
	"context"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"os"
	"strings"
	"testing"
)

func TestStopAllKeyStaysWithEveryPaneAndStopsOnlyWorkers(t *testing.T) {
	fake, log := setupFakeTmux(t)
	w := NewWorkspace(nil, "project", "session")
	w.tmuxPath = fake
	w.workDir = t.TempDir()
	w.tmuxSession = fixtureTmuxNamespace(t, w.providerRoot())
	t.Setenv("MARSHAL_TEST_FORCE_TMUX", "1")
	// Use real tmux ID syntax: Marshal %0, its chat %1, and a worker %2.
	w.tmuxMarshalPaneID = "%0"
	for _, pane := range []string{"%0", "%1", "%2"} {
		if err := w.bindWorkspaceKeys(context.Background(), pane, w.workDir); err != nil {
			t.Fatal(err)
		}
	}
	// Exercise the stop target without launching a provider or process supervisor.
	cancelled := false
	handle := driver.NewHandle(driver.Request{})
	handle.SetCancel(func() { cancelled = true })
	handle.Complete()
	chat := &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", paneID: "%1"}
	ownerHandle := driver.NewHandle(driver.Request{})
	ownerHandle.SetCancel(func() { t.Error("Stop cancelled the owner’s native session") })
	ownerHandle.Complete()
	owner := &activeTmuxAgent{id: "owner", role: "worker", launchOrigin: nativeLaunchOperator, paneID: "%3", driver: driver.Native{}, handle: ownerHandle}
	w.tmuxActiveWins = map[string]*activeTmuxAgent{
		"owner":        owner,
		"worker":       {id: "worker", role: "worker", taskID: "T01", launchOrigin: nativeLaunchAutomated, label: "Worker", paneID: "%2", driver: driver.Native{}, handle: handle},
		"marshal-chat": chat,
	}
	response, err := w.cmd.Handle(context.Background(), "/stop all")
	if err != nil || !cancelled || response != stopWorkAnswer {
		t.Fatalf("stop target: %s %v", response, err)
	}
	if w.tmuxActiveWins["marshal-chat"] != chat || w.tmuxActiveWins["owner"] != owner {
		t.Fatal("stop removed Marshal chat or the owner session")
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	// Ctrl+X and Alt+X stay with the pane they are typed in (OpenCode's
	// leader key is Ctrl+X); each table unbinds what earlier builds bound.
	if strings.Contains(string(data), "C-x if-shell") || strings.Contains(string(data), "send-keys -t %0 C-x") || strings.Count(string(data), " C-x\n") != 3 {
		t.Fatalf("a pane still forwards the stop key: %s", data)
	}
	if strings.Contains(string(data), "kill-pane -t %3") || strings.Contains(string(data), "kill-pane -t %1") || strings.Contains(string(data), "kill-pane -t %0") {
		t.Fatalf("wrong panes stopped: %s", data)
	}
	if strings.Contains(string(data), "/stop all") {
		t.Fatal("stop key typed into a composer")
	}
}
