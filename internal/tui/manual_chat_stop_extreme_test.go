//go:build !governed

package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

func startManualChatStopTest(t *testing.T) (*Workspace, *proposalMCPLease) {
	t.Helper()
	w, lease := manualChatLease(t)
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	w.noteMarshalTurn("owner-stop-turn", true)
	return w, lease
}

func startManualChatStopTestBuild(t *testing.T, w *Workspace) (string, string, func(string)) {
	t.Helper()
	ctx, err := w.manualOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	rt := w.runtime
	service, err := rt.MarshalWired(app.MarshalWiring{Provider: "claude", Approver: func(context.Context, string, string) (string, error) {
		return "owner", nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	service.GateState = func(context.Context, string, string) (constitution.RuntimeState, error) {
		return constitution.RuntimeState{AuthorizedActor: true, HarnessGovernance: constitution.GovernanceUnverified}, nil
	}
	service.ProjectContext = nil
	stubRoleModels(t, w, "claude")
	bin := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexec sleep 60\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	service.Drivers["claude"] = driver.Claude(bin)
	result, err := rt.ManualOrder(ctx, service, app.CommandEnvelope{ProjectID: rt.ProjectIdentity(), SessionID: w.sessionID,
		TargetID: "GOAL-stop-chat", IdempotencyKey: "build"}, "", "RUN-stop-chat",
		app.ManualOrder{Title: "Write a file", Instructions: "Write result.txt", Files: []string{"result.txt"}, Check: "test -f result.txt"})
	if err != nil {
		t.Fatal(err)
	}
	runID, taskID := result.RunID, result.TaskID
	start := func(request string) {
		t.Helper()
		row, err := w.store.GetMarshalRun(ctx, service.ProjectID, runID)
		if err != nil {
			t.Fatal(err)
		}
		w.setMarshalPanel(newMarshalPanel(runID, "claude", row.Value, ""))
		m := w.marshalSession()
		m.mu.Lock()
		m.service, m.runID, m.provider = service, runID, "claude"
		m.mu.Unlock()
		finished := make(chan error, 1)
		if !w.startBackground(app.WithManualAttemptRequest(ctx, request), func(bg context.Context) {
			_, err := rt.ManualRunStage(bg, service, runID, row.Revision, "build", taskID)
			finished <- err
		}) {
			t.Fatal("could not start the test build")
		}
		orderWaitFor(t, "the fake worker's running build", func() bool {
			for _, a := range w.manualAttempts(ctx, runID) {
				if a.RequestID == request && a.Finished.IsZero() && a.Phase == "collecting worker result" {
					return true
				}
			}
			select {
			case err := <-finished:
				t.Fatalf("build ended before it could be stopped: %v", err)
			default:
			}
			return false
		})
	}
	return runID, taskID, start
}

func submitManualChatStop(t *testing.T, w *Workspace, lease *proposalMCPLease, taskID string) proposalMCPReceipt {
	t.Helper()
	return mustSubmitChat(t, w, lease, fmt.Sprintf(`{"submission_id":"stop","proposal":{"action":"stage","stage":"stop","task_id":%q}}`, taskID))
}

func TestManualChatStopBuildMatchesBoard(t *testing.T) {
	w, lease := startManualChatStopTest(t)
	runID, taskID, start := startManualChatStopTestBuild(t, w)
	start("board-build")
	if _, err := w.ExecuteCommand(t.Context(), "/marshal stop "+taskID); err != nil {
		t.Fatal(err)
	}
	board := waitManualAttempt(t, w, runID, "board-build", "stopped by owner")
	start("chat-build")
	t.Run("run-qualified build outside the Board run", func(t *testing.T) {
		const otherRun = "RUN-other"
		settings := marshal.DefaultSettings()
		settings.WorkMode = marshal.WorkModeManual
		w.setMarshalPanel(newMarshalPanel(otherRun, "claude", marshal.Run{
			State: marshal.Dispatching, Settings: settings,
			Tasks: []marshal.Task{{PlanTaskID: taskID, State: marshal.Queued}},
		}, ""))
		wrong := mustSubmitChat(t, w, lease, fmt.Sprintf(`{"submission_id":"wrong-run","proposal":{"action":"stage","stage":"stop","task_id":%q}}`, otherRun+"/"+taskID))
		if wrong.State != "applied" || wrong.Reason != "Nothing is building for that task." {
			t.Fatalf("stop for the idle run = %+v", wrong)
		}
		if reply := submitManualChatStop(t, w, lease, runID+"/"+taskID); reply.State != "applied" || !strings.Contains(reply.Reason, "Stop requested for the build of "+taskID) {
			t.Fatalf("qualified chat stop receipt = %+v", reply)
		}
	})
	waitManualAttempt(t, w, runID, "chat-build", board.Outcome)
	run, err := w.runtime.Marshal().Snapshot(t.Context(), runID)
	if err != nil || run.Operation != nil || run.Pause != nil || run.Tasks[0].State != marshal.Queued {
		t.Fatalf("stopped chat build is not retryable: %+v, %v", run, err)
	}
}

func TestManualChatStopRecordsOwnerOrder(t *testing.T) {
	w, lease := startManualChatStopTest(t)
	runID, taskID, start := startManualChatStopTestBuild(t, w)
	start("chat-order-build")
	reply := submitManualChatStop(t, w, lease, taskID)
	waitManualAttempt(t, w, runID, "chat-order-build", "stopped by owner")
	saved, err := w.store.MCPProposal(t.Context(), w.projectID, reply.OccurrenceID)
	if err != nil || saved.Owner != lease.owner || saved.State != "applied" ||
		!strings.Contains(saved.Payload, fmt.Sprintf(`"task_id":%q`, taskID)) ||
		saved.Reason != "Stop requested for the build of "+taskID+" on the owner's chat order." {
		t.Fatalf("saved chat order = %+v, %v", saved, err)
	}
}

func TestManualChatStopPlanning(t *testing.T) {
	w, lease := startManualChatStopTest(t)
	ctx, release, refusal := w.beginManualStage(t.Context(), "tasks", nil)
	defer release()
	if refusal != "" {
		t.Fatal(refusal)
	}
	reply := mustSubmitChat(t, w, lease, `{"submission_id":"stop","proposal":{"action":"stage","stage":"stop"}}`)
	if reply.State != "applied" || reply.Reason != "Stopped planning the tasks; nothing from it is saved. Give your next order." || ctx.Err() == nil {
		t.Fatalf("planning stop = %+v, planning context = %v", reply, ctx.Err())
	}
}

func TestManualChatStopTaskWithoutBuild(t *testing.T) {
	w, lease := manualChatLease(t)
	w.noteMarshalTurn("owner-stop-turn", true)
	raw := `{"submission_id":"stop","proposal":{"action":"stage","stage":"stop","task_id":"order-5"}}`
	if _, err := submitChat(t, w, lease, raw); err == nil || !strings.Contains(strings.ToLower(err.Error()), "manual") {
		t.Fatalf("Auto named stop should be refused in the same way as other Manual stages: %v", err)
	}
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	seedMarshalRunForReceiptTest(t, w, "RUN-idle-task", marshal.Run{
		State: marshal.Dispatching, Settings: settings,
		Tasks: []marshal.Task{{PlanTaskID: "order-5", State: marshal.Queued}},
	})
	ctx, release, refusal := w.beginManualStage(t.Context(), "tasks", nil)
	defer release()
	if refusal != "" {
		t.Fatal(refusal)
	}
	reply := mustSubmitChat(t, w, lease, raw)
	const noBuild = "Nothing is building for that task."
	if reply.State != "applied" || reply.Reason != noBuild || ctx.Err() != nil {
		t.Fatalf("named stop = %+v, planning context = %v", reply, ctx.Err())
	}
	for name, taskID := range map[string]string{
		"email":     "owner@example.invalid",
		"home-path": "/home/example/private-task",
	} {
		t.Run(name, func(t *testing.T) {
			raw := fmt.Sprintf(`{"submission_id":%q,"proposal":{"action":"stage","stage":"stop","task_id":%q}}`, name, taskID)
			reply := mustSubmitChat(t, w, lease, raw)
			if reply.State != "applied" || reply.Reason != noBuild {
				t.Fatalf("no-match receipt = %+v", reply)
			}
			if activity := orderLastOutput(w); !strings.HasSuffix(activity, noBuild) || strings.Contains(activity, taskID) {
				t.Fatal("Board Activity did not report the no-match result safely")
			}
			audit, err := w.store.ListEvents(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, event := range audit {
				if event.ID == reply.OccurrenceID+"-applied" && event.Type == "MARSHAL_MCP_PROPOSAL" && event.Data["reason"] == noBuild {
					return
				}
			}
			t.Fatal("durable audit did not contain the safe no-match reason")
		})
	}
}
