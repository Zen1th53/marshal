//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// manualReviewStub puts a codex CLI on PATH that answers every model turn
// with an accepting review citing the hand-in's diff, and counts its turns.
// PATH holds only the stub and the system tools, so no installed provider is
// ever called.
func manualReviewStub(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	review, err := json.Marshal(map[string]any{"ArchitectureVerdict": "not applicable", "ArchitectureMismatches": []string{}, "Verdict": "accept", "Reviewer": "stub", "Reasons": []string{"the order criterion holds"}, "EvidenceRefs": []string{"diff"}})
	if err != nil {
		t.Fatal(err)
	}
	line, err := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": string(review)}})
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--version" ]; then printf 'codex-cli 1.0.0\n'; exit 0; fi
cat >/dev/null
echo turn >> "$0.calls"
printf '%%s\n' '{"type":"thread.started","thread_id":"stub-session"}'
printf '%%s\n' '%s'
`, line)
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
	return filepath.Join(dir, "codex.calls")
}

// manualOrderFixture is a default-edition Manual project with one chat
// order queued in its run, wired like production except for the worker
// (a fixture that writes the order's file) and the harness evidence, which
// verified says.
func manualOrderFixture(t *testing.T, verified func() bool) (context.Context, *Runtime, *MarshalService, ManualOrderResult) {
	t.Helper()
	ctx := t.Context()
	root := runtimeRepo(t).Path()
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("/"+statepath.DirName+"/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, root, "add", ".gitignore", "CAPABILITIES.yaml", "PACK-VERSION.yaml", "RUNTIME-VERSION.yaml")
	marshalGit(t, root, "commit", "-m", "Add fixture metadata")
	if _, err := Bootstrap(ctx, root); err != nil {
		t.Fatal(err)
	}
	r, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	local, err := r.OpenLocalControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ctx = local.Context(ctx)
	service, err := r.MarshalWired(MarshalWiring{Provider: "codex", Approver: func(context.Context, string, string) (string, error) { return "owner", nil }})
	if err != nil {
		t.Fatal(err)
	}
	service.GateState = func(context.Context, string, string) (constitution.RuntimeState, error) {
		governance := constitution.GovernanceVerified
		if !verified() {
			governance = constitution.GovernanceUnverified
		}
		return constitution.RuntimeState{SandboxAvailable: true, NetworkEnforced: true, AuthorizedActor: true, EvidencePresent: true, EvidenceFresh: true, HarnessGovernance: governance}, nil
	}
	service.Drivers = map[string]driver.Driver{"codex": manualTestWorker{driver.Governed{Provider: "codex",
		Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
			return nil, os.WriteFile(filepath.Join(req.Worktree, req.Task.PlanTaskID+".txt"), []byte("done\n"), 0o600)
		},
		Check: func(ctx context.Context, _ driver.Request, dir, command string) marshal.CommandRecord {
			return fixtureCheckRunner(ctx, "", "", "", dir, command)
		}}}}
	order := ManualOrder{Title: "Write the order file", Instructions: "Create order-1.txt.", Acceptance: []string{"file order-1.txt exists"}, Files: []string{"order-1.txt"}, Check: "test -f order-1.txt"}
	result, err := r.ManualOrder(ctx, service, CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "GOAL-order"}, "", "RUN-order", order)
	if err != nil {
		t.Fatal(err)
	}
	return ctx, r, service, result
}

// A chat order in the default edition's Manual mode is built, reviewed by the
// real Marshal and cross-review model turns, merged and closed with no
// project contract: the review judges the order against its own acceptance
// criteria instead of refusing with REQUIRED_CONTEXT_REVIEW_PENDING.
func TestManualOrderReviewsAndMergesWithoutProjectContract(t *testing.T) {
	calls := manualReviewStub(t)
	ctx, r, service, result := manualOrderFixture(t, func() bool { return true })
	if _, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding()); err == nil {
		t.Fatal("fixture has an accepted project contract; the test needs none")
	}
	stage := func(name, task string) string {
		t.Helper()
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), result.RunID)
		if err != nil {
			t.Fatal(err)
		}
		reply, err := r.ManualRunStage(ctx, service, result.RunID, row.Revision, name, task)
		if err != nil {
			t.Fatalf("%s %s: %v", name, task, err)
		}
		return reply
	}
	if reply := stage("build", result.TaskID); !strings.Contains(reply, "Build finished") {
		t.Fatalf("build reply %q", reply)
	}
	reply := stage("review", result.TaskID)
	if !strings.Contains(reply, "Review passed: order-1 is accepted") || !strings.Contains(reply, "merge order-1") {
		t.Fatalf("review reply %q", reply)
	}
	if got, _ := os.ReadFile(calls); strings.Count(string(got), "turn") != 2 {
		t.Fatalf("model turns = %q; want the Marshal review and the cross-review", got)
	}
	if reply := stage("merge", result.TaskID); !strings.Contains(reply, "order-1 is merged. Every task is merged. Next: close the run") {
		t.Fatalf("merge reply %q", reply)
	}
	if reply := stage("close", ""); !strings.Contains(reply, "the work is on your branch") {
		t.Fatalf("close reply %q", reply)
	}
	run, err := service.Snapshot(ctx, result.RunID)
	if err != nil || run.State != marshal.Closed || run.Tasks[0].State != marshal.Merged {
		t.Fatalf("order did not land: %+v, %v", run, err)
	}
	if _, err := os.Stat(filepath.Join(r.ProjectRoot(), "order-1.txt")); err != nil {
		t.Fatalf("the order's change is not on the main branch: %v", err)
	}
}

// Outside a standalone Manual stage the same review turn still needs the
// accepted project contract.
func TestRequiredReviewTurnStillNeedsContractOutsideManualStage(t *testing.T) {
	manualReviewStub(t)
	r := browserContextRuntime(t)
	local, err := r.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	m := &MarshalCLI{Provider: "codex", Dir: r.ProjectRoot(), ProjectID: r.ProjectIdentity(), runtime: r}
	ctx := context.WithValue(local.Context(t.Context()), localControlKey{}, r)
	var out marshal.Review
	if err := m.turn(ctx, "Review the hand-in", marshalReviewSchema, &out); !errors.Is(err, projectcontext.ErrReviewPending) {
		t.Fatalf("a review turn with no accepted project contract = %v", err)
	}
	if _, _, finish, err := m.prepareRequiredMarshalModelTurn(withStandaloneManualTurn(ctx), "Review the hand-in"); err != nil {
		t.Fatalf("standalone Manual review turn = %v", err)
	} else if finish == nil {
		t.Fatal("no finish for the standalone turn")
	}
}

// Trial: a chat order's build was refused because the worker provider had
// never been checked, and nothing ran the check. In the default edition the
// owner's order runs the one-call check itself; a check that fails is the
// build's refusal, naming the provider and the key that checks it again.
func TestManualBuildChecksTheWorkerProviderFirst(t *testing.T) {
	manualReviewStub(t)
	checked, fail := false, true
	ctx, r, service, result := manualOrderFixture(t, func() bool { return checked })
	var probes []string
	previous := manualWorkerCheck
	manualWorkerCheck = func(_ context.Context, _ *Runtime, provider string) error {
		probes = append(probes, provider)
		if fail {
			return errors.New("unavailable: failed to query models from codex (exit_code=1 timed_out=false)")
		}
		checked = true
		return nil
	}
	t.Cleanup(func() { manualWorkerCheck = previous })
	var started int
	var notes []string
	hooked := WithManualBuildHooks(ctx, func() { started++ }, func(note string) { notes = append(notes, note) })
	build := func() (string, error) {
		row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), result.RunID)
		if err != nil {
			t.Fatal(err)
		}
		return r.ManualRunStage(hooked, service, result.RunID, row.Revision, "build", result.TaskID)
	}
	_, err := build()
	var unchecked *ProviderNotCheckedError
	if !errors.As(err, &unchecked) || unchecked.Provider != "codex" || unchecked.CheckFailed == nil {
		t.Fatalf("failed check = %v", err)
	}
	if text := err.Error(); !strings.Contains(text, "codex could not be checked") || !strings.Contains(text, "failed to query models from codex") || !strings.Contains(text, "press y on Home") || strings.Contains(text, "exit_code") {
		t.Fatalf("refusal text %q", text)
	}
	if run, err := service.Snapshot(ctx, result.RunID); err != nil || run.Tasks[0].State != marshal.Queued || started != 0 {
		t.Fatalf("a refused build changed the task or started: %+v started=%d %v", run.Tasks[0].State, started, err)
	}
	fail = false
	reply, err := build()
	if err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build after the check = %q, %v", reply, err)
	}
	if started != 1 || len(probes) != 2 || !strings.Contains(strings.Join(notes, "\n"), "Checking codex before building order-1 (one model call).") {
		t.Fatalf("started=%d probes=%v notes=%q", started, probes, notes)
	}
}
