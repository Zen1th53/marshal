package app

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
)

// The not-checked notice names the provider that builds the task (the
// task's worker in the run admission judged), says whose choice it is and
// how to check it. It promises nothing about the rest of the build, and it
// offers /marshal reassign only for a task that command applies to.
func TestNotCheckedNoticeNamesTheProviderThatBuilds(t *testing.T) {
	run := marshal.Run{Tasks: []marshal.Task{
		{PlanTaskID: "order-1", Worker: "agy", OwnerWorker: "agy", State: marshal.Reassigned},
		{PlanTaskID: "order-2", Worker: "claude-code", State: marshal.Returned},
	}}
	note := uncheckedManualWorkerNote(run, "order-1", constitution.RuntimeState{HarnessGovernance: constitution.GovernanceUnverified})
	for _, want := range []string{"order-1 builds with agy (the provider you gave this task)", "has not been checked by MARSHAL", "to check agy now, type /provider check agy", "/marshal reassign order-1 <provider>"} {
		if !strings.Contains(note, want) {
			t.Fatalf("notice %q lacks %q", note, want)
		}
	}
	if strings.Contains(note, "claude") || strings.Contains(note, "codex") {
		t.Fatalf("notice %q names a provider that does not build the task", note)
	}
	// Admission can still refuse the build after the notice: it does not
	// say the build needs nothing more.
	if strings.Contains(note, "needs nothing more") {
		t.Fatalf("notice %q promises that nothing more is needed", note)
	}
	// A worker nobody chose is named plainly, by its provider name; a task
	// returned for rework cannot be reassigned, so the command is not offered.
	note = uncheckedManualWorkerNote(run, "order-2", constitution.RuntimeState{HarnessGovernance: constitution.GovernanceDegraded})
	if !strings.Contains(note, "order-2 builds with claude, which was checked for another version or its check expired") ||
		!strings.Contains(note, "to check claude now, type /provider check claude") || strings.Contains(note, "you gave this task") || strings.Contains(note, "agy") {
		t.Fatalf("notice %q; want claude named as the builder, with no owner's choice", note)
	}
	if strings.Contains(note, "/marshal reassign") {
		t.Fatalf("notice %q offers /marshal reassign for a returned task, which that command refuses", note)
	}
}

// The refusal of a build whose provider the owner chose gives the reason,
// says the task was not moved, and names the providers that can run it.
func TestOwnerWorkerRefusalGivesTheReasonAndTheChoices(t *testing.T) {
	err := &OwnerWorkerError{Task: "order-1", Provider: "antigravity", Reason: "is not signed in", Choices: []string{"codex", "claude"}}
	text := err.Error()
	for _, want := range []string{"task order-1 was not started", "You gave task order-1 to agy, and agy is not signed in.", "MARSHAL did not move it.", "/marshal reassign order-1 codex", "also usable: claude"} {
		if !strings.Contains(text, want) {
			t.Fatalf("refusal %q lacks %q", text, want)
		}
	}
	none := &OwnerWorkerError{Task: "order-1", Provider: "agy", Reason: "has no limit left for gemini-4-neon-high"}
	if text := none.Error(); !strings.Contains(text, "agy has no limit left for gemini-4-neon-high.") || !strings.Contains(text, "No other provider can run it now.") || strings.Contains(text, "/marshal reassign") {
		t.Fatalf("refusal with no choice = %q", text)
	}
	if !ownerChoseWorker(marshal.Task{Worker: "agy", OwnerWorker: "agy"}) || ownerChoseWorker(marshal.Task{Worker: "claude", OwnerWorker: "agy"}) || ownerChoseWorker(marshal.Task{Worker: "agy"}) {
		t.Fatal("the owner's choice holds only while it names the task's worker")
	}
}

// The choices offered after a refused rebuild are commands that work: the
// stored task keeps its hand-in, /marshal reassign does not apply to it, so
// the refusal offers the merge of that hand-in and never the reassignment.
// A task returned for rework is told the same without the merge.
func TestRefusedRebuildOffersOnlyValidChoices(t *testing.T) {
	rebuild := &OwnerWorkerError{Task: "order-1", Provider: "agy", Reason: "has no limit left for gemini-4-neon-high", Choices: []string{"codex", "claude"}, Fixed: marshal.HandedIn}
	text := rebuild.Error()
	for _, want := range []string{"You gave task order-1 to agy, and agy has no limit left for gemini-4-neon-high.", "MARSHAL did not move it.", "Fix that, then build again", "/marshal merge order-1", "codex and claude can run now", "handed in"} {
		if !strings.Contains(text, want) {
			t.Fatalf("rebuild refusal %q lacks %q", text, want)
		}
	}
	if strings.Contains(text, "/marshal reassign") {
		t.Fatalf("rebuild refusal %q offers /marshal reassign, which a handed-in task refuses", text)
	}
	returned := &OwnerWorkerError{Task: "order-1", Provider: "agy", Reason: "is not signed in", Fixed: marshal.Returned}
	text = returned.Error()
	if !strings.Contains(text, "Fix that, then build again.") || strings.Contains(text, "/marshal reassign") || strings.Contains(text, "/marshal merge") {
		t.Fatalf("refusal for a returned task = %q", text)
	}
	// The predicate is the one reassign() applies.
	for state, want := range map[marshal.TaskState]bool{
		marshal.HandedIn: false, marshal.Returned: false, marshal.Reassigned: true, marshal.Escalated: true, marshal.Queued: governedProviderSwitchAllowed,
	} {
		if got := ownerCanReassign(marshal.Task{PlanTaskID: "order-1", State: state}); got != want {
			t.Fatalf("a %s task can be reassigned = %v, want %v", state, got, want)
		}
	}
	if ownerCanReassign(marshal.Task{State: marshal.Escalated, EscalationCode: marshal.CodeBudget}) {
		t.Fatal("a permanently escalated task was offered a reassignment")
	}
}

// The owner's recorded reassignment is read back from a run's decisions:
// the latest reassignment of a task counts when the operator made it, and a
// later reassignment by the runtime supersedes it. A run saved before the
// choice was stored on the task gets it on load; a task whose worker has
// changed since, or that is finished, does not.
func TestRecordedOperatorReassignmentRestoresOwnerWorker(t *testing.T) {
	reassigned := func(task, worker, actor string) events.Event {
		data := map[string]any{"worker": worker}
		if actor != "" {
			data["actor"] = actor
		}
		return events.Event{ID: "e-" + task + "-" + worker, Type: events.EventTypeMarshalTaskReassigned, TaskID: task, Data: data}
	}
	decisions := []events.Event{
		reassigned("kept", "codex", ""),
		reassigned("kept", "agy", "operator"),
		reassigned("moved", "agy", "operator"),
		reassigned("moved", "claude", ""),
		reassigned("changed", "agy", "operator"),
		reassigned("done", "agy", "operator"),
		{ID: "other", Type: events.EventTypeMarshalTaskReturned, TaskID: "kept", Data: map[string]any{"worker": "claude"}},
	}
	recorded := recordedOwnerWorkers(decisions)
	if len(recorded) != 3 || recorded["kept"] != "agy" || recorded["changed"] != "agy" || recorded["done"] != "agy" {
		t.Fatalf("recorded choices = %v; want kept, changed and done on agy and no entry for the task the runtime moved later", recorded)
	}
	run := marshal.Run{Tasks: []marshal.Task{
		{PlanTaskID: "kept", Worker: "agy", State: marshal.Queued},
		{PlanTaskID: "moved", Worker: "claude", State: marshal.Reassigned},
		{PlanTaskID: "changed", Worker: "codex", State: marshal.Queued},
		{PlanTaskID: "done", Worker: "agy", State: marshal.Merged},
		{PlanTaskID: "plain", Worker: "codex", State: marshal.Queued},
	}}
	if !restoreOwnerWorkers(&run, recorded) {
		t.Fatal("no task got its recorded choice")
	}
	for _, task := range run.Tasks {
		want := ""
		if task.PlanTaskID == "kept" {
			want = "agy"
		}
		if task.OwnerWorker != want {
			t.Fatalf("task %s: owner's choice = %q, want %q", task.PlanTaskID, task.OwnerWorker, want)
		}
	}
	if !ownerChoseWorker(run.Tasks[0]) {
		t.Fatal("the restored choice does not pin the task")
	}
	if restoreOwnerWorkers(&run, recorded) {
		t.Fatal("a run that already carries its choices was changed again")
	}
}

// An existing run, saved before the owner's choice was stored on the task,
// gets its pin when it is loaded: the operator's reassignment is in its
// decisions. A later reassignment by the runtime ends that choice.
func TestExistingRunGetsOwnerWorkerOnLoad(t *testing.T) {
	ctx := t.Context()
	s, _ := marshalFixture(t, 2)
	startIntegrityRun(t, s, marshal.Budget{})
	run, rev, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	// The run as an older build left it: the worker is the operator's, and
	// nothing on the task says so.
	run.Tasks[1].Worker = "chosen"
	if err := s.save(ctx, "run", run, rev); err != nil {
		t.Fatal(err)
	}
	if loaded, _, err := s.load(ctx, "run"); err != nil || loaded.Tasks[1].OwnerWorker != "" {
		t.Fatalf("a task nobody reassigned loaded with the choice %q, %v", loaded.Tasks[1].OwnerWorker, err)
	}
	if err := s.record(ctx, "run", "b", events.EventTypeMarshalTaskReassigned, map[string]any{"worker": "chosen", "actor": "operator", "previous_worker": "worker", "reason": "operator reassignment"}); err != nil {
		t.Fatal(err)
	}
	stored, err := s.Store.GetMarshalRun(ctx, s.ProjectID, "run")
	if err != nil || stored.Value.Tasks[1].OwnerWorker != "" {
		t.Fatalf("the fixture's stored run already carries the choice %q, %v", stored.Value.Tasks[1].OwnerWorker, err)
	}
	loaded, rev, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	if b := loaded.Tasks[1]; b.OwnerWorker != "chosen" || !ownerChoseWorker(b) {
		t.Fatalf("loaded task b: worker %q, owner's choice %q; want the recorded reassignment to pin it", b.Worker, b.OwnerWorker)
	}
	if a := loaded.Tasks[0]; a.OwnerWorker != "" {
		t.Fatalf("task a, which nobody reassigned, got the choice %q", a.OwnerWorker)
	}
	if snapshot, err := s.Snapshot(ctx, "run"); err != nil || snapshot.Tasks[1].OwnerWorker != "chosen" {
		t.Fatalf("snapshot: owner's choice %q, %v", snapshot.Tasks[1].OwnerWorker, err)
	}
	// The next save stores the choice with the run.
	if err := s.save(ctx, "run", loaded, rev); err != nil {
		t.Fatal(err)
	}
	if stored, err = s.Store.GetMarshalRun(ctx, s.ProjectID, "run"); err != nil || stored.Value.Tasks[1].OwnerWorker != "chosen" {
		t.Fatalf("stored after a save: owner's choice %q, %v", stored.Value.Tasks[1].OwnerWorker, err)
	}

	// A run whose latest reassignment of the task is the runtime's own
	// carries no choice of the owner.
	loaded, rev, err = s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	loaded.Tasks[1].OwnerWorker = ""
	if err := s.save(ctx, "run", loaded, rev); err != nil {
		t.Fatal(err)
	}
	if err := s.record(ctx, "run", "b", events.EventTypeMarshalTaskReassigned, map[string]any{"worker": "chosen", "failover": true}); err != nil {
		t.Fatal(err)
	}
	if loaded, _, err = s.load(ctx, "run"); err != nil || loaded.Tasks[1].OwnerWorker != "" {
		t.Fatalf("after the runtime's own reassignment the task loaded with the choice %q, %v", loaded.Tasks[1].OwnerWorker, err)
	}
}

// ownerPinnedAmendFixture is an approved two-task run whose task b the owner
// gave to the worker "chosen"; the model's drafts name "worker" for it.
func ownerPinnedAmendFixture(t *testing.T) (*MarshalService, marshalFakeModel) {
	t.Helper()
	s, _ := marshalFixture(t, 2)
	fake := s.Model.(marshalFakeModel)
	startIntegrityRun(t, s, marshal.Budget{})
	run, rev, err := s.load(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	run.Tasks[1].Worker, run.Tasks[1].OwnerWorker = "chosen", "chosen"
	if err := s.save(t.Context(), "run", run, rev); err != nil {
		t.Fatal(err)
	}
	return s, fake
}

func ownerPinKept(t *testing.T, run marshal.Run, path string) {
	t.Helper()
	b := run.Tasks[taskIndex(run, "b")]
	if b.Worker != "chosen" || b.OwnerWorker != "chosen" || !ownerChoseWorker(b) {
		t.Fatalf("%s amendment: task b has worker %q and owner's choice %q; want both to stay \"chosen\"", path, b.Worker, b.OwnerWorker)
	}
	if a := run.Tasks[taskIndex(run, "a")]; a.Worker != "worker" || a.OwnerWorker != "" {
		t.Fatalf("%s amendment: task a, which nobody reassigned, has worker %q and owner's choice %q", path, a.Worker, a.OwnerWorker)
	}
}

// An amendment that starts a new plan revision replaces the run's tasks
// with the model's: an unfinished task the owner reassigned keeps his
// worker and the record of his choice, also when the amendment changes
// another task only.
func TestMajorAmendmentKeepsOwnerWorker(t *testing.T) {
	ctx := t.Context()
	s, fake := ownerPinnedAmendFixture(t)
	changed := cloneMarshalDraft(fake.draft)
	changed.Tasks[0].Instructions = "write a.txt with the new wording"
	changed.Plan.Tasks[0].Instructions = changed.Tasks[0].Instructions
	if changed.Tasks[1].Worker != "worker" || changed.Tasks[1].OwnerWorker != "" {
		t.Fatalf("the model's amended task b = worker %q, choice %q; the fixture needs it without the owner's choice", changed.Tasks[1].Worker, changed.Tasks[1].OwnerWorker)
	}
	s.Model = marshalFakeModel{draft: fake.draft, review: fake.review, amend: changed}
	run, err := s.Amend(ctx, "run", "a reword the file")
	if err != nil {
		t.Fatal(err)
	}
	if run.State != marshal.Drafting {
		t.Fatalf("amendment was not a new plan revision: %s", run.State)
	}
	ownerPinKept(t, run, "major")
	stored, err := s.Snapshot(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	ownerPinKept(t, stored, "stored major")

	// The same when the amendment changes the pinned task itself.
	s, fake = ownerPinnedAmendFixture(t)
	changed = cloneMarshalDraft(fake.draft)
	changed.Tasks[1].Instructions = "write b.txt with the new wording"
	changed.Plan.Tasks[1].Instructions = changed.Tasks[1].Instructions
	s.Model = marshalFakeModel{draft: fake.draft, review: fake.review, amend: changed}
	if run, err = s.Amend(t.Context(), "run", "b reword the file"); err != nil {
		t.Fatal(err)
	}
	if run.State != marshal.Drafting || run.Tasks[1].Instructions != changed.Tasks[1].Instructions {
		t.Fatalf("task b was not amended: state %s, instructions %q", run.State, run.Tasks[1].Instructions)
	}
	ownerPinKept(t, run, "major (own task)")
}

// A scoped amendment (inside the approved scope, no new revision) also
// rebuilds the run's tasks from the model's: the owner's choice stays.
func TestScopedAmendmentKeepsOwnerWorker(t *testing.T) {
	ctx := t.Context()
	s, fake := ownerPinnedAmendFixture(t)
	before, err := s.Snapshot(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	approved, err := s.Store.GetPlan(ctx, before.PlanID, before.PlanVersion)
	if err != nil {
		t.Fatal(err)
	}
	draft := cloneMarshalDraft(fake.draft)
	draft.Plan = approved
	draft.Plan.State = plan.StateReady
	draft.Plan.Routes = map[string]plan.Route{
		"a": {Provider: "test", Governance: constitution.GovernanceVerified},
		"b": {Provider: "test", Governance: constitution.GovernanceVerified},
	}
	if draft.Tasks[1].Worker != "worker" || draft.Tasks[1].OwnerWorker != "" {
		t.Fatalf("the model's task b = worker %q, choice %q; the fixture needs it without the owner's choice", draft.Tasks[1].Worker, draft.Tasks[1].OwnerWorker)
	}
	after, err := s.ApplyAmendDraft(ctx, "run", "adjust tasks", draft)
	if err != nil {
		t.Fatal(err)
	}
	if after.State == marshal.Drafting {
		t.Fatalf("the amendment started a new plan revision; this test needs the scoped path (state %s)", after.State)
	}
	ownerPinKept(t, after, "scoped")
	stored, err := s.Snapshot(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	ownerPinKept(t, stored, "stored scoped")
}

// keepOwnerWorkers is the rule both amendment paths and a saved task list
// share: only an unfinished task the owner reassigned is touched.
func TestKeepOwnerWorkersCarriesOnlyALivePin(t *testing.T) {
	previous := []marshal.Task{
		{PlanTaskID: "pinned", Worker: "agy", OwnerWorker: "agy", State: marshal.Returned},
		{PlanTaskID: "merged", Worker: "agy", OwnerWorker: "agy", State: marshal.Merged},
		{PlanTaskID: "stale", Worker: "claude", OwnerWorker: "agy", State: marshal.Queued},
		{PlanTaskID: "plain", Worker: "codex", State: marshal.Queued},
	}
	next := []marshal.Task{
		{PlanTaskID: "pinned", Worker: "codex"},
		{PlanTaskID: "merged", Worker: "codex"},
		{PlanTaskID: "stale", Worker: "codex"},
		{PlanTaskID: "plain", Worker: "claude"},
		{PlanTaskID: "new", Worker: "codex"},
	}
	keepOwnerWorkers(previous, next)
	want := map[string][2]string{"pinned": {"agy", "agy"}, "merged": {"codex", ""}, "stale": {"codex", ""}, "plain": {"claude", ""}, "new": {"codex", ""}}
	for _, task := range next {
		if got := [2]string{task.Worker, task.OwnerWorker}; got != want[task.PlanTaskID] {
			t.Fatalf("task %s: worker and owner's choice = %v, want %v", task.PlanTaskID, got, want[task.PlanTaskID])
		}
	}
}

func TestSelfApprovedReassignCannotChangeProviderPin(t *testing.T) {
	s, _ := marshalFixture(t, 1)
	startIntegrityRun(t, s, marshal.Budget{})
	ctx := t.Context()
	run, rev, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	run.Tasks[0].State = marshal.Escalated
	run.Tasks[0].OwnerWorker = run.Tasks[0].Worker
	if err := s.save(ctx, "run", run, rev); err != nil {
		t.Fatal(err)
	}
	auto := context.WithValue(ctx, runCommandCommitKey{}, marshal.RunCommand{SelfApproved: true})
	want := "only the owner"
	if isExtremeBuild {
		want = marshal.SafetyPauseReason(marshal.CodeEscalated)
	}
	if err := s.ReassignByOperator(auto, "run", "a", "codex", "switch worker"); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("self-approved reassignment = %v", err)
	}
	after, err := s.Snapshot(ctx, "run")
	if err != nil || !after.Tasks[0].HasOwnerWorker() || after.Tasks[0].Worker != run.Tasks[0].Worker {
		t.Fatalf("provider pin changed: %+v, %v", after.Tasks, err)
	}
}

func TestOwnerWorkerCacheBoundsRememberedRuns(t *testing.T) {
	cache := &ownerWorkerRecord{}
	for i := 0; i <= ownerWorkerCacheLimit*2; i++ {
		cache.set(strconv.Itoa(i), map[string]string{"task": "agy"})
	}
	latest := strconv.Itoa(ownerWorkerCacheLimit * 2)
	got, found := cache.get(latest)
	if len(cache.runs) > ownerWorkerCacheLimit || !found || got["task"] != "agy" {
		t.Fatalf("cache has %d runs and latest entry %v", len(cache.runs), got)
	}
	cache.forget(latest)
	if _, found := cache.get(latest); found {
		t.Fatal("forgotten entry remains cached")
	}
}
