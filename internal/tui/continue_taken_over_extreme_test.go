//go:build !governed

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

// Two builds were stopped and the owner took over one of the tasks. Continue
// builds the other one to its hand-in and leaves the owner's task as it is.
func TestContinueBuildsTheTaskTheOwnerDidNotTake(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	standInProvider(t, func(string) (chattransport.Transport, error) { return newFakeChatTransport(), nil })
	w, rt := receiptTestWorkspace(t, "continue-builds")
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
	stubRoleModels(t, w, "claude")
	event, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "result": "Generated and committed result.txt."})
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "claude")
	script := "#!/bin/sh\nset -eu\nprintf done > result.txt\ngit add result.txt\ngit -c commit.gpgsign=false commit -qm 'Worker result'\nprintf '%s\\n' '" + string(event) + "'\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	service.Drivers["claude"] = driver.Claude(bin)

	host, err := app.NewExecutionHost(rt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
	// The host opens its conversations when somebody first asks for them.
	if _, err := host.EarlierConversation(t.Context(), "none"); !errors.Is(err, model.ErrNotFound) {
		t.Fatal(err)
	}

	var stopped []marshal.ManualAttempt
	for _, file := range []string{"mine.txt", "result.txt"} {
		order, err := rt.ManualOrder(ctx, service, app.CommandEnvelope{ProjectID: rt.ProjectIdentity(), SessionID: w.sessionID, TargetID: "GOAL-continue", IdempotencyKey: "GOAL-" + file},
			"", "RUN-continue", app.ManualOrder{Title: "Generate " + file, Instructions: "Write " + file, Files: []string{file}, Check: "test -f " + file})
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		a := marshal.ManualAttempt{RequestID: "stopped-" + file, RunID: order.RunID, TaskID: order.TaskID, Stage: "build", Phase: "build", Started: now, Deadline: now.Add(time.Hour)}
		if err := errors.Join(w.store.StartManualAttempt(ctx, rt.ProjectID(), a), w.store.FinishManualAttempt(ctx, rt.ProjectID(), a.RequestID, "stopped by owner", now)); err != nil {
			t.Fatal(err)
		}
		stopped = append(stopped, a)
	}
	mine, other := stopped[0], stopped[1]
	if mine.RunID != other.RunID || mine.TaskID == other.TaskID {
		t.Fatalf("two orders of one run: %+v", stopped)
	}
	m := w.marshalSession()
	m.mu.Lock()
	m.service, m.runID, m.provider = service, mine.RunID, "claude"
	m.mu.Unlock()
	if _, err := host.Sessions().Launch(t.Context(), app.HostLaunch{Role: app.HostRoleSession, Provider: "claude", Binary: "/provider", RunID: mine.RunID, TaskID: mine.TaskID}); err != nil {
		t.Fatal(err)
	}

	h := w.cmd
	h.workControlMu.Lock()
	h.stoppedManual = stopped
	_, err = h.continueManualWork(t.Context())
	h.workControlMu.Unlock()
	if err == nil || !strings.Contains(err.Error(), mine.TaskID+": finish or close your conversation with Claude") {
		t.Errorf("Continue says %v", err)
	}
	state := func(id string) marshal.TaskState {
		run, err := service.Snapshot(ctx, mine.RunID)
		if err != nil {
			t.Fatal(err)
		}
		return run.Tasks[manualTaskIndex(run, id)].State
	}
	orderWaitFor(t, "the hand-in of the other task", func() bool { return state(other.TaskID) == marshal.HandedIn })
	if got := state(mine.TaskID); got != marshal.Queued {
		t.Errorf("the owner's task is %s", got)
	}
}
