//go:build linux

package tui

import (
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The owner restarts a worker from the page a third time. The default edition
// builds the task again, though its own restarts are used up; the governed one
// keeps its number of attempts and says so.
func TestThirdRestartOfATaskFromThePage(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "third-restart")
	service, _ := seedMarshalRunForReceiptTest(t, w, "work", marshal.Run{State: marshal.Dispatching, Tasks: []marshal.Task{
		{PlanTaskID: "one", Worker: "codex", State: marshal.Dispatched, FreshSessionRetries: 2, AutomaticFreshRetries: 2}}})
	cmd := exec.Command("sleep", "60")
	if err := processgroup.Wrap(cmd); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ended) }()
	ref, err := processgroup.Identify(cmd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = processgroup.StopReference(ref); <-ended })
	time.Sleep(50 * time.Millisecond)
	w.live.byID = map[string]*runningWorker{"selected": {ID: "selected", RunID: "work", TaskID: "one", Supervisor: ref, State: "working"}}

	// The run learns of the worker's end and settles its attempt.
	settled := make(chan bool, 1)
	go func() {
		<-ended
		record, err := service.Store.GetMarshalRun(t.Context(), service.ProjectID, "work")
		if err != nil {
			t.Error(err)
			settled <- false
			return
		}
		run := record.Value
		allowed := run.Tasks[0].OwnerRetryCredit
		run.Tasks[0].State, run.Tasks[0].EscalationReason = marshal.Escalated, "worker interrupted"
		if _, err := service.Store.SetMarshalRun(t.Context(), service.ProjectID, "work", run, record.Revision); err != nil {
			t.Error(err)
		}
		settled <- allowed
	}()
	result := w.webWorkCommand(workTestAction(t, w, workTestCapability(t, w, "lane/restart"), webboard.SettingPayload{}))
	if allowed := <-settled; allowed != editionExtreme {
		t.Errorf("the owner's restart was recorded before the worker ended: %v", allowed)
	}
	run, err := service.Snapshot(t.Context(), "work")
	if err != nil {
		t.Fatal(err)
	}
	if editionExtreme {
		if result.Status != "done" || run.Tasks[0].FreshSessionRetries != 3 || run.Tasks[0].State != marshal.Returned {
			t.Fatalf("restart = %+v, task = %+v", result, run.Tasks[0])
		}
		return
	}
	if result.Status == "done" || !strings.Contains(result.Text, "retries") || run.Tasks[0].FreshSessionRetries != 2 {
		t.Fatalf("restart = %+v, task = %+v", result, run.Tasks[0])
	}
}
