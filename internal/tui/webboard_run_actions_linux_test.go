//go:build linux

package tui

import (
	"os/exec"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestWebStopStopsWorkersAcrossRuns(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "browser-stop-workers")
	seedMarshalRunForReceiptTest(t, w, "work", marshal.Run{State: marshal.Dispatching, Tasks: []marshal.Task{{PlanTaskID: "one", Worker: "codex", State: marshal.Dispatched}, {PlanTaskID: "two", Worker: "claude", State: marshal.Dispatched}}})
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
	oneRef := start()
	twoRef := start()
	otherRef := start()
	time.Sleep(50 * time.Millisecond)
	for _, record := range []app.NativeAgentRecord{
		{AttemptID: "ATTEMPT-synthetic-one", Role: "task", RunID: "work", TaskID: "one", Supervisor: oneRef},
		{AttemptID: "ATTEMPT-synthetic-two", Role: "task", RunID: "work", TaskID: "two", Supervisor: twoRef},
		{AttemptID: "ATTEMPT-synthetic-other", Role: "task", RunID: "elsewhere", TaskID: "x", Supervisor: otherRef},
	} {
		if err := app.SaveWorkerAttempt(w.providerRoot(), record); err != nil {
			t.Fatal(err)
		}
	}
	a := runTestAction(t, w, mustRunCapability(t, w, "run/stop"), "90112233445566778899aabbccddeeff", webboard.SettingPayload{})
	if r := w.webWorkCommand(a); r.Status != "done" {
		t.Fatalf("stop-workers: %+v", r)
	}
	for name, ref := range map[string]processgroup.Reference{"one": oneRef, "two": twoRef, "other": otherRef} {
		if alive, err := processgroup.RunningReference(ref); err != nil || alive {
			t.Fatalf("%s did not exit: %v %v", name, alive, err)
		}
	}
	if r := runReceipt(t, w, a); r.Status != "applied" {
		t.Fatalf("receipt: %+v", r)
	}
}
