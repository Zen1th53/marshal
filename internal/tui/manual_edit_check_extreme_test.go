//go:build !governed

package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// manualEditCheckOrder places one Manual order (result.txt, checked with
// "test -f result.txt || exit 7") on the workspace's project and binds its
// run to the workspace's Marshal session. Its worker is a script that writes
// and commits result.txt, as in TestManualBuiltAlreadyChatBuild.
func manualEditCheckOrder(t *testing.T, w *Workspace, rt *app.Runtime) (context.Context, *app.MarshalService, app.ManualOrderResult) {
	t.Helper()
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	ctx, err := w.manualOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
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
	event, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "result": "Generated and committed result.txt."})
	if err != nil {
		t.Fatal(err)
	}
	work := "printf done > result.txt\ngit add result.txt\ngit -c commit.gpgsign=false commit -qm 'Worker result'\n"
	stubRoleModels(t, w, "claude")
	bin := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nset -eu\n"+work+"printf '%s\\n' '"+string(event)+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	service.Drivers["claude"] = driver.Claude(bin)
	order := app.ManualOrder{Title: "Generate result.txt", Instructions: "Write result.txt", Files: []string{"result.txt"}, Check: "test -f result.txt || exit 7"}
	result, err := rt.ManualOrder(ctx, service, app.CommandEnvelope{ProjectID: rt.ProjectIdentity(), SessionID: w.sessionID, TargetID: "GOAL-edit-check", IdempotencyKey: "GOAL-edit-check"}, "", "RUN-edit-check", order)
	if err != nil {
		t.Fatal(err)
	}
	m := w.marshalSession()
	m.mu.Lock()
	m.service, m.runID, m.provider = service, result.RunID, "claude"
	m.mu.Unlock()
	return ctx, service, result
}

// manualEditCheckTask is the order's task as the run holds it now; the run
// must still hold exactly that one task.
func manualEditCheckTask(t *testing.T, ctx context.Context, service *app.MarshalService, result app.ManualOrderResult) marshal.Task {
	t.Helper()
	run, err := service.Snapshot(ctx, result.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Tasks) != 1 || run.Tasks[0].PlanTaskID != result.TaskID {
		t.Fatalf("the run no longer holds only %s: %+v", result.TaskID, run.Tasks)
	}
	return run.Tasks[0]
}

// /marshal edit <task> check <command> on the Board changes the check of a
// task that is not merged, without making a replacement task.
func TestManualEditCheckBoardCommand(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "manual-edit-check-board")
	ctx, service, result := manualEditCheckOrder(t, w, rt)
	before := manualEditCheckTask(t, ctx, service, result)
	first, err := w.ExecuteCommand(ctx, "/marshal edit "+result.TaskID+" check test -s result.txt")
	if err != nil {
		t.Fatalf("/marshal edit %s check: %v", result.TaskID, err)
	}
	if strings.Count(first, checkCheckoutNote) != 1 || strings.Count(manualChatCommandsNote, checkCheckoutNote) != 1 {
		t.Fatalf("missing checkout guidance: %q", first)
	}
	after := manualEditCheckTask(t, ctx, service, result)
	if len(after.Checks) != 1 || after.Checks[0].Command != "test -s result.txt" {
		t.Fatalf("checks after the Board edit = %+v", after.Checks)
	}
	if after.State != before.State || after.Title != before.Title || after.Instructions != before.Instructions || strings.Join(after.Files, ",") != strings.Join(before.Files, ",") {
		t.Fatalf("the Board edit changed more than the check: %+v (was %+v)", after, before)
	}
	reply, err := w.manualEditCommand(ctx, "edit", []string{result.TaskID, "check", "test", "-f", "result.txt"})
	if err != nil || strings.Contains(reply, checkCheckoutNote) || !strings.Contains(reply, result.TaskID+" is now checked with: test -f result.txt") {
		t.Fatalf("edit reply = %q, %v", reply, err)
	}
	if got := manualEditCheckTask(t, ctx, service, result).Checks; len(got) != 1 || got[0].Command != "test -f result.txt" {
		t.Fatalf("checks after the second edit = %+v", got)
	}
	for _, args := range [][]string{{result.TaskID}, {result.TaskID, "check"}, {result.TaskID, "files", "a.txt"}} {
		if _, err := w.manualEditCommand(ctx, "edit", args); err == nil || !strings.Contains(err.Error(), "usage: /marshal edit <task> check <command>") {
			t.Fatalf("/marshal edit %v = %v, want its usage", args, err)
		}
	}
}

// The chat's stage edit with a check changes the same task's check, on the
// owner's own turn.
func TestManualEditCheckChatProposal(t *testing.T) {
	w, l := manualChatLease(t)
	ctx, service, result := manualEditCheckOrder(t, w, w.runtime)
	w.noteMarshalTurn("owner-turn", true)
	r := mustSubmitChat(t, w, l, `{"submission_id":"edit-check-1","proposal":{"action":"stage","stage":"edit","task_id":"`+result.TaskID+`","check":"test -s result.txt"}}`)
	if r.State != "applied" || !strings.Contains(r.Reason, result.TaskID+" is now checked with: test -s result.txt") {
		t.Fatalf("stage edit receipt = %+v", r)
	}
	after := manualEditCheckTask(t, ctx, service, result)
	if len(after.Checks) != 1 || after.Checks[0].Command != "test -s result.txt" || after.State != marshal.Queued {
		t.Fatalf("task after the chat edit: state %s, checks %+v", after.State, after.Checks)
	}
}

// A merged task's check can no longer change, from the Board or the chat's
// path into the same edit.
func TestManualEditCheckRefusedForMergedTask(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "manual-edit-check-merged")
	ctx, service, result := manualEditCheckOrder(t, w, rt)
	build, err := w.manualChatStage("build", result.TaskID, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := build(ctx); err != nil {
		t.Fatal(err)
	}
	orderWaitFor(t, "the build", func() bool { return strings.Contains(orderLastOutput(w), "changed result.txt") })
	if reply, err := w.manualRunCommand(ctx, "merge", []string{result.TaskID}); err != nil {
		t.Fatalf("merge = %q, %v", reply, err)
	}
	merged := manualEditCheckTask(t, ctx, service, result)
	if merged.State != marshal.Merged {
		t.Fatalf("task after its merge = %s", merged.State)
	}
	if reply, err := w.manualEditCommand(ctx, "edit", []string{result.TaskID, "check", "true"}); err == nil {
		t.Fatalf("Board edit of a merged task's check was taken: %q", reply)
	}
	if reply, err := w.manualEditTask(app.WithMarshalChatOrder(ctx), result.TaskID, app.ManualTaskEdit{Check: "true"}); err == nil {
		t.Fatalf("chat edit of a merged task's check was taken: %q", reply)
	}
	if got := manualEditCheckTask(t, ctx, service, result).Checks; len(got) != 1 || got[0].Command != "test -f result.txt || exit 7" {
		t.Fatalf("the merged task's checks changed: %+v", got)
	}
}
