package tui

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The host goes on with the context of the press: Continue on the page and on
// the paused card carries the owner, so the reviews that follow know who it is.
// The terminal's /continue does so in the default edition only: the governed one
// adds no owner to a command (marshalOperationOwnerContext).
func TestContinuePressedByTheOwnerCarriesTheOwner(t *testing.T) {
	const runID = "RUN-continued"
	paused := &marshal.Pause{Code: marshal.CodeMergeFailed, Action: marshal.PauseResume, ResumeState: marshal.Merging, NoticeID: "notice"}
	for name, tc := range map[string]struct {
		state marshal.RunState
		pause *marshal.Pause
		press func(*testing.T, *Workspace)
	}{
		// Marshal ended during the work: no card asks, and nothing drives the run.
		"the page's Continue": {marshal.Merging, nil, func(t *testing.T, w *Workspace) {
			action := runTestAction(t, w, mustRunCapability(t, w, "run/resume"), "20112233445566778899aabbccddeeff", webboard.SettingPayload{})
			if reply := w.webWorkCommand(action); reply.Status != "done" {
				t.Errorf("Continue: %+v", reply)
			}
		}},
		"/continue in the terminal": {marshal.Dispatching, nil, func(t *testing.T, w *Workspace) {
			if out, err := w.ExecuteCommand(t.Context(), "/continue"); err != nil {
				t.Errorf("/continue: %q, %v", out, err)
			}
		}},
		"the paused card": {marshal.AwaitingUser, paused, func(t *testing.T, w *Workspace) {
			z, ok := w.v2PauseNow(time.Now())
			if !ok || z.runID != runID {
				t.Fatalf("no paused card: %+v", z)
			}
			if !w.runPauseAction("pause/continue", z) {
				t.Error("the card's choice is unknown")
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w, rt := receiptTestWorkspace(t, "continue-owner")
			settings := marshal.DefaultSettings()
			settings.WorkMode = marshal.WorkModeAuto
			service, _ := seedMarshalRunForReceiptTest(t, w, runID, marshal.Run{State: tc.state, Settings: settings, Pause: tc.pause,
				Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Accepted, ResultCommit: "0123456789"}}})
			run, err := service.Snapshot(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			w.setMarshalPanel(newMarshalPanel(runID, "claude", run, ""))
			host, err := app.NewExecutionHost(rt)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
			client := &authorityClient{owner: make(chan bool, 1), byItself: make(chan bool, 1)}
			w.executionHost, w.executionClient = host, client
			tc.press(t, w)
			select {
			case owner := <-client.owner:
				if owned := marshal.ManualSafeguardsOptional || name != "/continue in the terminal"; owner != owned {
					t.Errorf("the press reached the host with its owner: %v", owner)
				}
				if <-client.byItself {
					t.Error("the press is marked as Marshal's own step")
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("the press did not reach the host: %s", w.GetUIState().LastOutput)
			}
		})
	}
}
