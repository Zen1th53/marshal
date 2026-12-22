//go:build linux

package tui

import (
	"os/exec"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestLaneRestartStopsOnlyTheBoundProcess(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "browser-pane")
	service, _ := seedMarshalRunForReceiptTest(t, w, "work", marshal.Run{State: marshal.Dispatching, Tasks: []marshal.Task{{PlanTaskID: "one", Worker: "codex", State: marshal.Escalated, EscalationReason: "worker interrupted"}, {PlanTaskID: "sibling", Worker: "claude", State: marshal.Dispatched}}})
	start := func() processgroup.Reference {
		t.Helper()
		cmd := exec.Command("sleep", "60")
		if err := processgroup.Wrap(cmd); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		ref, err := processgroup.Identify(cmd)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		t.Cleanup(func() { _ = processgroup.StopReference(ref); <-done })
		return ref
	}
	selectedRef := start()
	siblingRef := start()
	chatRef := start()
	time.Sleep(50 * time.Millisecond)
	shim := tmuxshim.Install(t)
	t.Cleanup(shim.AssertNoCalls)
	w.tmuxActiveWins = map[string]*activeTmuxAgent{"selected": {id: "selected", role: "task", runID: "work", taskID: "one", supervisor: selectedRef, state: "working", readOnly: true}}
	for _, c := range w.webWorkCapabilities(t.Context()) {
		if c.Op == "lane/nudge" {
			t.Fatal("a worker without input is offered a status request")
		}
	}
	cap := workTestCapability(t, w, "lane/restart")
	a := workTestAction(t, w, cap, webboard.SettingPayload{})
	if result := w.webWorkCommand(a); result.Status != "done" {
		t.Fatalf("restart: %+v", result)
	}
	for name, ref := range map[string]processgroup.Reference{"sibling": siblingRef, "chat": chatRef} {
		if alive, err := processgroup.RunningReference(ref); err != nil || !alive {
			t.Fatalf("%s was touched: %v %v", name, alive, err)
		}
	}
	if alive, err := processgroup.RunningReference(selectedRef); err != nil || alive {
		t.Fatalf("selected worker did not exit: %v %v", alive, err)
	}
	run, _ := service.Snapshot(t.Context(), "work")
	if run.Tasks[0].FreshSessionRetries != 1 || run.Tasks[1].State != marshal.Dispatched || len(run.Commands) != 1 || run.Commands[0].State != "applied" {
		t.Fatalf("restart retry: %+v", run)
	}
	// A replay must neither stop a replacement nor perform a second retry.
	_ = w.webWorkCommand(a)
	run, _ = service.Snapshot(t.Context(), "work")
	if run.Tasks[0].FreshSessionRetries != 1 {
		t.Fatal("restart replayed")
	}
}
