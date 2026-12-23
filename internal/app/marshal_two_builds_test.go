//go:build !governed

package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// twoBuildsAtOnce orders a second task while the first one builds, lets both
// supervised workers exit before either result is collected, and returns the
// two answers. before runs under the run's writer, when both have exited.
func twoBuildsAtOnce(t *testing.T, before func(m manualParallelRun, first, second string)) (m manualParallelRun, first, second, gotFirst, gotSecond string) {
	t.Helper()
	ctx, r, service, order := manualOrderFixture(t, func() bool { return true })
	first, second = order.TaskID, "order-2"
	m = manualParallelRun{t, ctx, r, service, order.RunID}
	dir := t.TempDir()
	host := &launchHost{boot: "boot-1"}
	journal := &crashJournal{FileLaunchJournal: driver.FileLaunchJournal{Dir: filepath.Join(t.TempDir(), "launches")}}
	service.Drivers = map[string]driver.Driver{"codex": &heldWorker{host: host, journal: journal, inner: driver.Native{
		Provider: "codex", Binary: "sh", Parse: func([]byte) []marshal.CommandRecord { return nil },
		Args: func(req driver.Request) []string {
			id := req.Task.PlanTaskID
			return []string{"-c", fmt.Sprintf("while [ ! -f '%s' ]; do sleep 0.02; done; echo done > %s.txt", filepath.Join(dir, id), id)}
		}}}}
	service.LaunchSupervisor = &driver.LaunchSupervisor{Journal: journal, Processes: host}

	running := func(id string) MarshalDispatch {
		t.Helper()
		deadline := time.Now().Add(manualParallelStep)
		for {
			if d, ok := service.liveDispatches().Load(service.marshalLiveKey(m.runID, id)); ok {
				run, err := service.Snapshot(ctx, m.runID)
				if err != nil {
					t.Fatal(err)
				}
				j := run.SlotIndex(m.task(id).LaunchKey)
				if _, ok := d.(MarshalDispatch).Handle.LaunchReceipt(); !ok || j < 0 || run.Slots[j].State != marshal.SlotRunning {
					t.Fatalf("%s was launched without a receipt and a slot: %+v", id, run.Slots)
				}
				return d.(MarshalDispatch)
			}
			if time.Now().After(deadline) {
				t.Fatalf("the worker of %s did not start", id)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	builtFirst := m.start("build", first)
	one := running(first)
	waitManualBuildSetup(t, service, m.runID)
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "GOAL-order"}
	if added, err := r.ManualOrder(ctx, service, envelope, m.runID, "RUN-order-2", manualOrderFor(second)); err != nil || added.TaskID != second || added.RunID != m.runID {
		t.Fatalf("second order = %+v, %v", added, err)
	}
	builtSecond := m.start("build", second)
	two := running(second)
	waitManualBuildSetup(t, service, m.runID)

	writer := service.runWriter(m.runID)
	writer.mu.Lock()
	for _, build := range []struct {
		id string
		d  MarshalDispatch
	}{{first, one}, {second, two}} {
		if err := os.WriteFile(filepath.Join(dir, build.id), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		<-build.d.Handle.Done()
		if receipt, ok := build.d.Handle.LaunchReceipt(); ok {
			_ = host.Stop(receipt.Process)
		}
		time.Sleep(30 * time.Millisecond) // the first one waits for the writer first
	}
	if before != nil {
		before(m, first, second)
	}
	writer.mu.Unlock()
	return m, first, second, manualAnswer(t, "build of "+first, builtFirst), manualAnswer(t, "build of "+second, builtSecond)
}

func expectTwoBuildsKept(t *testing.T, m manualParallelRun, id, got string) {
	t.Helper()
	if !strings.Contains(got, "Build finished") || !strings.HasSuffix(got, "|<nil>") {
		t.Errorf("build of %s = %q", id, got)
	}
	if task := m.task(id); task.State != marshal.HandedIn || task.ResultCommit == "" {
		t.Errorf("%s = %s with result %q, want its finished work", id, task.State, task.ResultCommit)
	}
}

// An order given while another one builds changes the plan's version. The
// worker that was already running keeps its place, and both results are kept.
func TestTwoSupervisedBuildsThatEndTogetherAreBothKept(t *testing.T) {
	m, first, second, one, two := twoBuildsAtOnce(t, nil)
	expectTwoBuildsKept(t, m, first, one)
	expectTwoBuildsKept(t, m, second, two)
}

// A result that really cannot be matched is held; clearing up after it never
// frees the slot of a neighbour whose finished result is about to be read.
func TestHeldBuildLeavesTheNeighboursResult(t *testing.T) {
	m, _, second, one, two := twoBuildsAtOnce(t, func(m manualParallelRun, first, _ string) {
		run, rev, err := m.service.load(m.ctx, m.runID)
		if err != nil {
			t.Fatal(err)
		}
		run.Slots[run.SlotIndex(run.Tasks[taskIndex(run, first)].LaunchKey)].Attempt = 7
		if err := m.service.save(m.ctx, m.runID, run, rev); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(one, "held for inspection") {
		t.Errorf("the mismatched result was not held: %q", one)
	}
	expectTwoBuildsKept(t, m, second, two)
}

// The sentence appears only when both reviews are known to have run on one
// engine and model, and a model's own answer cannot name that model.
func TestSameReviewModelIsSaid(t *testing.T) {
	review := func(reviewer, model string) marshal.Review { return marshal.Review{Reviewer: reviewer, Model: model} }
	want := "Both reviews ran on the same engine and model (Codex, gpt-6.3-astra), each in a new session."
	if got := sameReviewModelNote(review("marshal:codex", "gpt-6.3-astra"), review("cross-review:codex", "gpt-6.3-astra")); got != want {
		t.Fatalf("note = %q", got)
	}
	for _, other := range []marshal.Review{review("cross-review:claude", "gpt-6.3-astra"), review("cross-review:codex", "gpt-6.2-sol"), review("cross-review:codex", "")} {
		if got := sameReviewModelNote(review("marshal:codex", "gpt-6.3-astra"), other); got != "" {
			t.Fatalf("note for %+v = %q", other, got)
		}
	}
	var claimed marshal.Review
	if err := json.Unmarshal([]byte(`{"Verdict":"accept","Model":"other"}`), &claimed); err != nil || claimed.Model != "" {
		t.Fatalf("a model named its own model: %q, %v", claimed.Model, err)
	}
}

// A reviewer turn may read the project's knowledge without an approval. No
// other tool of Marshal's server is approved with it.
func TestCodexReviewerMayReadProjectKnowledge(t *testing.T) {
	ctx, r, service, _ := manualOrderFixture(t, func() bool { return true })
	args, _, cleanup, err := service.ConfigureKnowledgeMCP(ctx, "codex", r.ProjectRoot(), []string{"exec", "--json", "-s", "read-only", "-"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	var approved []string
	for _, arg := range args {
		if name, ok := strings.CutPrefix(arg, "mcp_servers.marshal.tools."); ok {
			approved = append(approved, name)
		} else if strings.Contains(arg, "approval") {
			t.Fatalf("the launch carries another approval: %q", arg)
		}
	}
	var want []string
	for _, name := range []string{"project_context", "project_overview", "find_symbol", "references", "related_files", "project_search"} {
		want = append(want, name+`.approval_mode="approve"`)
	}
	if !slices.Equal(approved, want) || args[len(args)-1] != "-" || !slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "mcp_servers.marshal.command=") }) {
		t.Fatalf("reviewer launch = %q", args)
	}
}

func TestPlainHandInModelNote(t *testing.T) {
	if got := reviewNoteText("HandIn.Model is empty, so the worker's native model identity is UNKNOWN; binding.Model is only the requested model."); !strings.Contains(got, "did not report") || strings.Contains(got, "binding.Model") {
		t.Fatal(got)
	}
}
