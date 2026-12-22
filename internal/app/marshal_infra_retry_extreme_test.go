//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

// infraFailures are the failures seen in run RUN-1793898762273028817: none
// of them rejects delivered work.
var infraFailures = []string{
	"run failed: one or more tasks failed: OpenCode execution did not complete successfully",
	"codex: error: Exceeded skills context budget",
	"process 05: failed task was not limited by its provider",
	"stream: unexpected end of JSON input (malformed tool output)",
}

func failingLaneDriver(t *testing.T, failures func(id string, launch int) error) (driver.Driver, func(string) int) {
	t.Helper()
	var mu sync.Mutex
	launches := map[string]int{}
	d := driver.Governed{Provider: "test", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		id := req.Task.PlanTaskID
		mu.Lock()
		launches[id]++
		n := launches[id]
		mu.Unlock()
		if err := failures(id, n); err != nil {
			return nil, err
		}
		return nil, os.WriteFile(filepath.Join(req.Worktree, id+".txt"), []byte("done\n"), 0600)
	}}
	return d, func(id string) int { mu.Lock(); defer mu.Unlock(); return launches[id] }
}

func executeUntil(t *testing.T, s *MarshalService, runID string, done func(marshal.Run) bool) marshal.Run {
	t.Helper()
	brief := func(marshal.Task, BriefContext) string { return "brief" }
	// Execute errors are expected while attempts fail; the stored run decides.
	run, _ := s.Execute(t.Context(), runID, brief, nil)
	for i := 0; i < 20 && !done(run); i++ {
		run, _ = s.Execute(t.Context(), runID, brief, nil)
	}
	run, _, loadErr := s.load(t.Context(), runID)
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	return run
}

// Bug #23: worker failures that deliver nothing are retried outside the
// rework limit. More of them than the limit (2) still lets the task finish
// with its first worker and no rework spent.
func TestExtremeInfraFailuresDoNotSpendRework(t *testing.T) {
	ResetProviderCooldowns()
	t.Cleanup(ResetProviderCooldowns)
	s, _, _ := parallelWaitFixture(t, 2)
	// Since v0.9.2 the automatic fresh-session retry limit also caps infra
	// retries (owner decision D2): fail b only as often as Auto retries by
	// itself, so it still finishes with its first worker.
	stored, _, err := s.load(t.Context(), "par")
	if err != nil {
		t.Fatal(err)
	}
	failures := infraFailures[:min(len(infraFailures), freshRetryLimit(s.projectSettingsSnapshot(t.Context(), stored.Settings)))]
	d, launches := failingLaneDriver(t, func(id string, n int) error {
		if id == "b" && n <= len(failures) {
			return errors.New(failures[n-1])
		}
		return nil
	})
	s.Drivers["worker"] = d
	run := executeUntil(t, s, "par", func(run marshal.Run) bool {
		return run.Pause != nil || run.Tasks[taskIndex(run, "b")].State == marshal.Merged
	})
	b := run.Tasks[taskIndex(run, "b")]
	if b.State != marshal.Merged {
		t.Fatalf("task ended %s (%q), pause %+v", b.State, b.EscalationReason, run.Pause)
	}
	if b.Worker != "worker" {
		t.Fatalf("infra failures reassigned the task to %s", b.Worker)
	}
	if n := taskReturns(b) - b.LaneReworkBase; n != 0 {
		t.Fatalf("infra failures spent %d rework (%v)", n, b.ReturnsByAgent)
	}
	if b.InfraRetries != len(failures) || launches("b") != len(failures)+1 {
		t.Fatalf("infra retries %d, launches %d", b.InfraRetries, launches("b"))
	}
	decisions, err := s.Store.MarshalDecisions(t.Context(), "par")
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, event := range decisions {
		if event.TaskID == "b" && event.Type == events.EventTypeMarshalTaskReturned && event.Data["counted"] == false {
			kinds[event.Data["infra_failure"].(string)] = true
		}
	}
	for _, failure := range failures {
		if want, _ := classifyInfraFailure(failure); !kinds[want] {
			t.Errorf("no uncounted return classified %q: %v", want, kinds)
		}
	}
	// Every failure of the reference run is classified, none as rework.
	got := map[string]bool{}
	for _, failure := range infraFailures {
		kind, _ := classifyInfraFailure(failure)
		got[kind] = true
	}
	for _, want := range []string{"worker process failure", "harness context or tool output", "provider cooldown or failover refusal"} {
		if !got[want] {
			t.Errorf("no failure classified %q: %v", want, got)
		}
	}
}

// The infra retry budget is bounded: a provider that never works escalates
// the task with the precise last failure, and the operator can retry it even
// when that failure mentions a budget.
func TestExtremeInfraRetryLimitEscalatesWithReason(t *testing.T) {
	ResetProviderCooldowns()
	t.Cleanup(ResetProviderCooldowns)
	s, _, _ := parallelWaitFixture(t, 2)
	// Since v0.9.2 the fresh-session retry limit (2) also caps infra retries
	// (owner decision D2). Raise it past the infra limit so this test still
	// reaches the infra limit's own escalation.
	settings, err := s.Store.GetMarshalSettings(t.Context(), s.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	fresh := infraRetryLimit + 2
	settings.Value.FreshSessionRetryLimit = &fresh
	if _, err := s.Store.SetMarshalSettings(t.Context(), s.ProjectID, settings.Value, settings.Revision); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	broken := true
	d, launches := failingLaneDriver(t, func(id string, _ int) error {
		mu.Lock()
		defer mu.Unlock()
		if id == "b" && broken {
			return errors.New("codex: error: Exceeded skills context budget")
		}
		return nil
	})
	s.Drivers["worker"] = d
	run := executeUntil(t, s, "par", func(run marshal.Run) bool { return run.Pause != nil })
	b := run.Tasks[taskIndex(run, "b")]
	if b.State != marshal.Escalated || !strings.HasPrefix(b.EscalationReason, infraRetryEscalation) || !strings.Contains(b.EscalationReason, "Exceeded skills context budget") {
		t.Fatalf("task ended %s (%q)", b.State, b.EscalationReason)
	}
	if launches("b") != infraRetryLimit+1 {
		t.Fatalf("launched %d times, want %d", launches("b"), infraRetryLimit+1)
	}
	if n := taskReturns(b) - b.LaneReworkBase; n != 0 {
		t.Fatalf("infra failures spent %d rework", n)
	}
	// Unreleased CHANGELOG: "After a provider or network failure, Marshal
	// shows the exact build command to retry."
	if run.Pause == nil || run.Pause.Code != marshal.CodeRetriesUsed || run.Pause.Reason != "Automatic retries stopped after a provider failure, retry with /marshal build b" || !strings.HasPrefix(run.Pause.Detail, infraRetryEscalation+": "+fmt.Sprint(infraRetryLimit+1)+" attempts ended without a hand-in") || !strings.Contains(run.Pause.Detail, "Exceeded skills context budget") {
		t.Fatalf("run not paused for the exhausted infra retries: %+v", run.Pause)
	}
	mu.Lock()
	broken = false
	mu.Unlock()
	if err := s.RetryTask(t.Context(), "par", "b", true); err != nil {
		t.Fatalf("exhausted infra retries cannot be retried: %v", err)
	}
	run, _, _ = s.load(t.Context(), "par")
	if got := run.Tasks[taskIndex(run, "b")]; got.InfraRetries != 0 || got.InfraStreak != 0 {
		t.Fatalf("retry kept the infra budget: %d/%d", got.InfraRetries, got.InfraStreak)
	}
	run = executeUntil(t, s, "par", func(run marshal.Run) bool { return run.Tasks[taskIndex(run, "b")].State == marshal.Merged })
	if b := run.Tasks[taskIndex(run, "b")]; b.State != marshal.Merged {
		t.Fatalf("retried task ended %s", b.State)
	}
}

// A provider that fails the same task twice in a row cools down briefly, so
// the next attempt fails over through the cooldown admission path.
func TestExtremeInfraStreakCoolsProviderForFailover(t *testing.T) {
	ResetProviderCooldowns()
	t.Cleanup(ResetProviderCooldowns)
	s, _, _ := parallelWaitFixture(t, 1)
	d, _ := failingLaneDriver(t, func(string, int) error { return errors.New("dial tcp: connection refused") })
	s.Drivers["worker"] = d
	s.Drivers["other"] = d
	run, rev, err := s.load(t.Context(), "par")
	if err != nil {
		t.Fatal(err)
	}
	i := 0
	run, rev = advanceTaskFixture(t, s, "par", i, marshal.Dispatched)
	if err = s.returnInfraFailure(t.Context(), "par", run, rev, i, "worker failed: dial tcp: connection refused"); err != nil {
		t.Fatal(err)
	}
	if isProviderUnavailable("worker", s.clock()) {
		t.Fatal("one failure cooled the provider")
	}
	run, rev, _ = s.load(t.Context(), "par")
	run, rev = advanceTaskFixture(t, s, "par", i, marshal.Dispatched)
	if err = s.returnInfraFailure(t.Context(), "par", run, rev, i, "worker failed: dial tcp: connection refused"); err != nil {
		t.Fatal(err)
	}
	if !isProviderUnavailable("worker", s.clock()) {
		t.Fatal("a failure streak did not cool the provider for failover")
	}
	run, _, _ = s.load(t.Context(), "par")
	task := run.Tasks[i]
	if task.State != marshal.Returned || task.InfraRetries != 2 || taskReturns(task)-task.LaneReworkBase != 0 {
		t.Fatalf("task %s retries %d returns %v", task.State, task.InfraRetries, task.ReturnsByAgent)
	}
}

// A cooldown admission receipt justifies switching a task whose lane failed
// without naming a limit; without one the switch is still refused. Run
// RUN-1793898762273028817 returned the task twice on this refusal.
func TestFailedTaskFailoverAcceptsCooldownAdmission(t *testing.T) {
	current := execution.TaskExecution{TaskID: "t", State: execution.TaskFailed, LastFailureReason: "OpenCode execution did not complete successfully"}
	canonical := execution.ExecutionRun{Failures: []execution.RunFailure{{TaskID: "t", Stage: "EXECUTE", Reason: current.LastFailureReason}}}
	if err := failedTaskFailoverJustified(canonical, current, events.Event{Data: map[string]any{"failover": true, "admission": true}}); err != nil {
		t.Fatalf("cooldown admission refused: %v", err)
	}
	if err := failedTaskFailoverJustified(canonical, current, events.Event{Data: map[string]any{"failover": true}}); err == nil {
		t.Fatal("an unlimited failure without admission switched providers")
	}
	if err := failedTaskFailoverJustified(execution.ExecutionRun{}, current, events.Event{Data: map[string]any{"admission": true}}); err == nil {
		t.Fatal("a failover without a recorded execution failure was admitted")
	}
	limited := current
	limited.LastFailureReason = "Claude: You've hit your limit · resets 3pm"
	canonical.Failures[0].Reason = limited.LastFailureReason
	if err := failedTaskFailoverJustified(canonical, limited, events.Event{Data: map[string]any{"failover": true}}); err != nil {
		t.Fatalf("Claude 5-hour limit is not a provider limit: %v", err)
	}
}

// After a cooldown-admission failover the new worker gets the normal rework
// allowance: its first genuine review rejection spends one rework and the
// task goes back to it, instead of escalating as if a second worker had
// failed the task too.
func TestExtremeAdmissionFailoverKeepsReworkAllowance(t *testing.T) {
	ResetProviderCooldowns()
	t.Cleanup(ResetProviderCooldowns)
	s, _, _ := parallelWaitFixture(t, 1)
	d, launches := failingLaneDriver(t, func(string, int) error { return nil })
	s.Drivers = map[string]driver.Driver{"codex": d, "claude": d}
	var mu sync.Mutex
	reviews := 0
	accept := s.CrossReview
	s.CrossReview = func(ctx context.Context, task marshal.Task, h marshal.HandIn, c marshal.Control) (marshal.Review, string, error) {
		mu.Lock()
		reviews++
		first := reviews == 1
		mu.Unlock()
		review, provider, err := accept(ctx, task, h, c)
		if first {
			// v0.9.14: a review returns work only for a blocker the task's
			// own criteria, checks or requirements allow; name the criterion.
			review.Verdict = marshal.VerdictReturn
			review.Reasons = []string{"the change misses a criterion"}
			review.Blockers = []marshal.ReviewBlocker{{Kind: "criterion", Subject: task.Criteria[0], Reason: "the change misses a criterion", EvidenceRef: "result:" + h.ResultCommit}}
		}
		return review, provider, err
	}
	run, rev, err := s.load(t.Context(), "par")
	if err != nil {
		t.Fatal(err)
	}
	i := 0
	id := run.Tasks[i].PlanTaskID
	// codex already had one genuine return before it cooled down.
	run.Tasks[i].Worker = "codex"
	run.Tasks[i].ReturnsByAgent = map[string]int{"codex": 1}
	if err = s.save(t.Context(), "par", run, rev); err != nil {
		t.Fatal(err)
	}
	markProviderUnavailable("codex", s.clock().Add(time.Hour))
	run = executeUntil(t, s, "par", func(run marshal.Run) bool {
		return run.Pause != nil || run.Tasks[i].State == marshal.Merged
	})
	task := run.Tasks[i]
	if task.State != marshal.Merged || task.Worker != "claude" {
		t.Fatalf("task ended %s on %s (%q), pause %+v", task.State, task.Worker, task.EscalationReason, run.Pause)
	}
	if task.ReturnsByAgent["claude"] != 1 || len(task.ReturnsByAgent) != 1 {
		t.Fatalf("returns after failover %v, want claude 1/%d", task.ReturnsByAgent, run.Settings.ReworkLimit)
	}
	if launches(id) != 2 {
		t.Fatalf("launched %d times, want 2 (rework on the new worker)", launches(id))
	}
	decisions, err := s.Store.MarshalDecisions(t.Context(), "par")
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range decisions {
		if event.TaskID == id && event.Type == events.EventTypeMarshalEscalated {
			t.Fatalf("failover worker's first return escalated: %v", event.Data)
		}
	}
}

// A worker this computer cannot host (governed workers on macOS) stops the
// task at once with the real cause: no retry, no provider cooldown, and no
// "network problem". On a Mac every dispatch failed this way and the run
// ended as "waiting_on_quota" after cooling every provider.
func TestExtremePlatformRefusalStopsWithoutRetryOrCooldown(t *testing.T) {
	ResetProviderCooldowns()
	t.Cleanup(ResetProviderCooldowns)
	s, _, _ := parallelWaitFixture(t, 1)
	run, rev, err := s.load(t.Context(), "par")
	if err != nil {
		t.Fatal(err)
	}
	i := 0
	run, rev = advanceTaskFixture(t, s, "par", i, marshal.Dispatched)
	cause := "worker failed: run failed: one or more tasks failed: unavailable: probe Codex version failed: worker terminal transport unavailable on this platform"
	if err = s.returnInfraFailure(t.Context(), "par", run, rev, i, cause); err != nil {
		t.Fatal(err)
	}
	if isProviderUnavailable("worker", s.clock()) {
		t.Fatal("a platform refusal cooled the provider")
	}
	run, _, _ = s.load(t.Context(), "par")
	task := run.Tasks[i]
	if task.State != marshal.Escalated || task.InfraRetries != 1 {
		t.Fatalf("task %s after %d attempts; want escalated after the first", task.State, task.InfraRetries)
	}
	if run.Pause == nil || !strings.Contains(run.Pause.Reason, "cannot run") || !strings.Contains(run.Pause.Reason, "worker terminal transport unavailable") || strings.Contains(run.Pause.Reason, "network") {
		t.Fatalf("pause does not name the platform cause: %+v", run.Pause)
	}
	// The terminal transport is not a governed-confinement requirement, so
	// the pause must not send the owner to Linux amd64 for it.
	// The computer's own name (for example "Linux amd64" on a Linux
	// runner) is not a requirement; only "They need ..." would be one.
	if strings.Contains(run.Pause.Reason, "They need") || strings.Contains(run.Pause.Reason, "Governed workers need") || strings.Contains(strings.Join(run.Pause.Resolutions, " "), "amd64") {
		t.Fatalf("pause claims a Linux amd64 requirement the cause does not have: %+v", run.Pause)
	}
}

// Only a refusal that names its Linux requirement is worded as one.
func TestPlatformRefusalClaimsLinuxOnlyWhenTheCauseDoes(t *testing.T) {
	cases := []struct{ reason, want, resolution string }{
		{"socket confinement requires Linux amd64", "They need Linux amd64", "on a Linux amd64 machine"},
		{"private cell held start requires Linux supervision", "They need Linux;", "on a Linux machine"},
		{"worker terminal transport unavailable on this platform", "Marshal could not start them here", "Update Marshal"},
	}
	for _, c := range cases {
		plain, resolution := platformRefusal("macOS arm64", "governed", c.reason)
		if !strings.Contains(plain, c.want) || !strings.Contains(plain, c.reason) || !strings.Contains(plain, "macOS arm64") || !strings.Contains(resolution, c.resolution) {
			t.Fatalf("%q: plain=%q resolution=%q", c.reason, plain, resolution)
		}
		if c.want == "Marshal could not start them here" && strings.Contains(plain, "need Linux") {
			t.Fatalf("%q: claims a Linux requirement: %q", c.reason, plain)
		}
	}
}

func TestInfraRetriesExtendExecutionRoundAllowance(t *testing.T) {
	for _, limit := range []int{0, 100} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			ResetProviderCooldowns()
			t.Cleanup(ResetProviderCooldowns)
			s, _, _ := parallelWaitFixture(t, 1)
			run, rev, err := s.load(t.Context(), "par")
			if err != nil {
				t.Fatal(err)
			}
			run.Settings.InfraRetryLimit = &limit
			cap := freshRetryLimit(s.projectSettingsSnapshot(t.Context(), run.Settings))
			if err := s.save(t.Context(), "par", run, rev); err != nil {
				t.Fatal(err)
			}
			d, launches := failingLaneDriver(t, func(_ string, n int) error {
				return errors.New("provider unavailable: network connection reset")
			})
			s.Drivers["worker"] = d
			run, err = s.Execute(t.Context(), "par", marshalBrief, nil)
			want := "provider failure, retry with /marshal build " + run.Tasks[0].PlanTaskID
			if err == nil || !strings.Contains(err.Error(), want) || run.Pause == nil || run.Pause.Code != marshal.CodeRetriesUsed || !strings.Contains(run.Pause.DisplayReason(), want) {
				t.Fatalf("expected provider retry guidance, got %+v, %v", run.Pause, err)
			}
			if run.Tasks[0].State != marshal.Returned || run.Tasks[0].AutomaticFreshRetries != cap || launches(run.Tasks[0].PlanTaskID) != cap+1 {
				t.Fatalf("state %s pause %+v launches %d", run.Tasks[0].State, run.Pause, launches(run.Tasks[0].PlanTaskID))
			}
		})
	}
}

// The fresh attempt is a new launch: under the key of the attempt that ended
// (a crash, or the owner's Stop) it would be refused as one that already ran.
// While the old worker's exit is not proven the key stays, and holds it.
func TestInfraRetryLaunchesUnderANewKey(t *testing.T) {
	for state, want := range map[marshal.SlotState]string{marshal.SlotReleased: "", marshal.SlotHeld: "launch-1"} {
		s, _, _ := parallelWaitFixture(t, 1)
		run, rev := advanceTaskFixture(t, s, "par", 0, marshal.Dispatched)
		run.Tasks[0].LaunchKey = "launch-1"
		run.Slots = []marshal.WorkerSlot{{LaunchKey: "launch-1", TaskID: run.Tasks[0].PlanTaskID, Attempt: 1, State: state,
			Exit: &marshal.StagedExit{Proof: marshal.ExitProofExited, ExitDigest: "exit-1"}}}
		if err := s.returnInfraFailure(t.Context(), "par", run, rev, 0, "worker failed: context canceled"); err != nil {
			t.Fatal(err)
		}
		run, _, err := s.load(t.Context(), "par")
		if err != nil {
			t.Fatal(err)
		}
		if got := run.Tasks[0]; got.State != marshal.Returned || got.LaunchKey != want {
			t.Errorf("slot %s: task %s keeps key %q, want %q", state, got.State, got.LaunchKey, want)
		}
	}
}
