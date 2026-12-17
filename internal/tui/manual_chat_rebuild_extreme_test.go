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
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// A chat "build <task>" on a hand-in nobody reviewed says it is already built
// and starts nothing; "again" builds as before.
func TestManualBuiltAlreadyChatBuild(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "manual-built-already")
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
	result, err := rt.ManualOrder(ctx, service, app.CommandEnvelope{ProjectID: rt.ProjectIdentity(), SessionID: w.sessionID, TargetID: "GOAL-built", IdempotencyKey: "GOAL-built"}, "", "RUN-built", order)
	if err != nil {
		t.Fatal(err)
	}
	m := w.marshalSession()
	m.mu.Lock()
	m.service, m.runID, m.provider = service, result.RunID, "claude"
	m.mu.Unlock()

	dispatched := func() int {
		t.Helper()
		decisions, err := service.Store.MarshalDecisions(ctx, result.RunID)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range decisions {
			if e.Type == events.EventTypeMarshalTaskDispatched {
				n++
			}
		}
		return n
	}
	run := func(value string) string {
		t.Helper()
		stage, err := w.manualChatStage("build", result.TaskID, value)
		if err != nil {
			t.Fatal(err)
		}
		reply, err := stage(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	run("")
	orderWaitFor(t, "the first build", func() bool { return strings.Contains(orderLastOutput(w), "changed result.txt") })
	before := dispatched()

	reply := run("")
	if !strings.Contains(reply, "already built") || strings.Contains(reply, "A worker is building") {
		t.Fatalf("second build reply = %q", reply)
	}
	snap, err := service.Snapshot(ctx, result.RunID)
	if err != nil || snap.Tasks[0].State != marshal.HandedIn || len(snap.Tasks[0].ReturnsByAgent) != 0 || dispatched() != before {
		t.Fatalf("after the second build: state %s returns %v dispatched %d/%d, %v", snap.Tasks[0].State, snap.Tasks[0].ReturnsByAgent, dispatched(), before, err)
	}

	if _, err := w.manualRunCommand(ctx, "accept-unreviewed", []string{result.TaskID}); err != nil {
		t.Fatal(err)
	}
	returnTask, err := w.manualChatStage("return", result.TaskID, "Use the revised format")
	if err != nil {
		t.Fatal(err)
	}
	if reply, err := returnTask(ctx); err != nil || !strings.Contains(reply, "was returned") {
		t.Fatalf("chat return of an accepted hand-in = %q, %v", reply, err)
	}
	// Since v0.8.17 a task sent back with a note from the chat is built
	// again at once: it is Returned, or already dispatched again, and
	// carries the owner's note either way.
	snap, err = service.Snapshot(ctx, result.RunID)
	if err != nil || (snap.Tasks[0].State != marshal.Returned && snap.Tasks[0].State != marshal.Dispatched) || len(snap.Tasks[0].OwnerReworkRequirements) != 1 {
		t.Fatalf("after chat return: tasks=%+v, %v", snap.Tasks, err)
	}
	orderWaitFor(t, "the rebuild", func() bool { return dispatched() > before })
}
