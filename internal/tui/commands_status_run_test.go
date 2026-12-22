package tui

import (
	"runtime"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// /status finds the open run by itself: its first lines never say there is
// none while the lines below describe it.
func TestStatusNamesAnOpenRunTheBoardHasNotLoaded(t *testing.T) {
	st, w := settingsWorkspace(t)
	run := marshal.Run{PlanID: "PLAN-open", PlanVersion: 1, Settings: marshal.DefaultSettings(), State: marshal.Approved, Tasks: []marshal.Task{{PlanTaskID: "greeting", Title: "Add a greeting", State: marshal.Queued}}}
	if _, err := st.SetMarshalRun(t.Context(), w.runtime.Marshal().ProjectID, "open-run", run, 0); err != nil {
		t.Fatal(err)
	}
	w.setMarshalPanel(nil)
	out, err := NewCommandHandler(w).Handle(t.Context(), "/status")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "none yet") || !strings.Contains(out, "Tasks: 0 of 1 done") {
		t.Fatalf("/status with an open run:\n%s", out)
	}
}

func TestChatExitNamesTheBoundary(t *testing.T) {
	pane := "Codex\nbwrap: Failed to make / slave: Permission denied\nPane is dead (status 1)"
	got := chatExitReason("codex", pane, 1)
	if workerlaunch.OSConfinement && runtime.GOOS == "linux" {
		if !strings.HasPrefix(got, "The Marshal chat could not start: Codex could not start its own sandbox") || strings.Contains(got, "exit 1") {
			t.Fatalf("reason = %q", got)
		}
	} else if got != "Marshal chat failed (exit 1): bwrap: Failed to make / slave: Permission denied" {
		t.Fatalf("reason = %q", got)
	}
	if got := chatExitReason("codex", "Error: something else", 2); got != "Marshal chat failed (exit 2): Error: something else" {
		t.Fatalf("another failure = %q", got)
	}
}
