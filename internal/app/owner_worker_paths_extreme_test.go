//go:build !governed

package app

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/usage"
)

// The agy launch names the model admission checked. The task's model on agy
// is not known (agy was never checked, the plan routes the task elsewhere),
// so admission reads the Gemini group; the worker is then started with that
// model, not on the default its CLI is configured with.
func TestAgyLaunchNamesTheModelAdmissionChecked(t *testing.T) {
	ctx, r, service, result, launches := ownerWorkerProject(t)
	ownerAgyReaders(service, ownerAgyQuota(36))
	read := service.ModelQuotaLeft
	var mu sync.Mutex
	var asked []string
	service.ModelQuotaLeft = func(provider, model string) (int, bool, bool) {
		if provider == "agy" {
			mu.Lock()
			asked = append(asked, model)
			mu.Unlock()
		}
		return read(provider, model)
	}
	ownerReassign(t, ctx, r, service, result.RunID, result.TaskID, "agy")
	run, err := service.Snapshot(ctx, result.RunID)
	if err != nil {
		t.Fatal(err)
	}
	task := run.Tasks[taskIndex(run, result.TaskID)]
	checked := usedModel(task.Worker, service.dispatchModel(ctx, run, task, run.Settings, service.clock()).model)
	if checked == "" || checked != usage.MarshalFamilyModel("agy") {
		t.Fatalf("model admission checks for agy = %q; want the Gemini model of the group Marshal uses there", checked)
	}
	mu.Lock()
	asked = nil
	mu.Unlock()
	reply, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID)
	if err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build = %q, %v", reply, err)
	}
	models := launches.modelsOf("agy")
	if len(models) != 1 || models[0] != checked {
		t.Fatalf("agy was launched with models %q; want one launch on %q, the model admission checked", models, checked)
	}
	mu.Lock()
	read36 := slices.Contains(asked, models[0])
	mu.Unlock()
	if !read36 {
		t.Fatalf("agy was launched on %q, a model whose limit admission did not read (it read %q)", models[0], asked)
	}
	// A provider whose limits are not per model group launches on the model
	// admission checked for it, too: since 0.9.13 Marshal names the strong
	// model it picked for the builder ("When Marshal picks a reviewer or
	// builder itself, it never uses a free, flash or mini model").
	task.Worker = "codex"
	codexChecked := service.dispatchModel(ctx, run, task, run.Settings, service.clock()).model
	got := service.taskModel(ctx, run, task, service.clock())
	if got == "" || providers.StrongModelRejection(providers.Model{ID: got}) != "" || codexChecked != "" && got != codexChecked {
		t.Fatalf("launch model for codex with no route model = %q (admission checked %q); want the strong model admission checked", got, codexChecked)
	}
}

// The Board shows agy as not signed in from agy's own limits report. The
// first build on it is refused with that reason before a worker starts and
// before any notice says agy builds; a signed-out provider is not offered
// as a choice either. Signed in again, the task builds on agy.
func TestSignedOutEvidenceRefusesTheBuild(t *testing.T) {
	ctx, r, service, result, launches := ownerWorkerProject(t)
	ownerAgyReaders(service, ownerAgyQuota(36))
	ownerReassign(t, ctx, r, service, result.RunID, result.TaskID, "agy")
	service.SignedOut = func(provider string) bool {
		name := providerHealthKey(provider)
		return name == "agy" || name == "codex"
	}
	var notes []string
	hooked := WithManualBuildHooks(ctx, nil, func(note string) { notes = append(notes, note) })
	reply, err := manualStageAt(t, hooked, r, service, result.RunID, "build", result.TaskID)
	var refusal *OwnerWorkerError
	if err == nil || !errors.As(err, &refusal) {
		t.Fatalf("build on a signed-out provider = %q, %v; want the owner's-choice refusal", reply, err)
	}
	if !strings.Contains(refusal.Reason, "is not signed in") || !strings.Contains(err.Error(), "agy is not signed in") || !strings.Contains(err.Error(), "did not move it") {
		t.Fatalf("refusal %q does not say agy is not signed in", err.Error())
	}
	if len(refusal.Choices) != 1 || refusal.Choices[0] != "claude" {
		t.Fatalf("choices = %v; want claude only (codex is signed out too)", refusal.Choices)
	}
	if n := launches.of("agy") + launches.of("claude") + launches.of("codex"); n != 0 {
		t.Fatalf("%d worker(s) started although the Board shows agy signed out", n)
	}
	if len(notes) != 0 {
		t.Fatalf("a notice was given for a build admission refused: %q", notes)
	}
	if task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID); task.Worker != "agy" || task.OwnerWorker != "agy" || task.State != marshal.Queued {
		t.Fatalf("after the refusal worker=%q owner's choice=%q state=%s", task.Worker, task.OwnerWorker, task.State)
	}

	service.SignedOut = func(string) bool { return false }
	reply, err = manualStageAt(t, hooked, r, service, result.RunID, "build", result.TaskID)
	if err != nil || !strings.Contains(reply, "Build finished") || launches.of("agy") != 1 {
		t.Fatalf("build after signing in = %q, %v (agy builds: %d)", reply, err, launches.of("agy"))
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "builds with agy") {
		t.Fatalf("notices = %q; want the one notice for the build that started on agy", notes)
	}
}

// The not-checked notice is given only after the limits admission of the
// same dispatch: a task nobody pinned that is moved off a spent provider is
// never announced as building there, and the one notice names the provider
// it was moved to.
func TestNotCheckedNoticeFollowsQuotaAdmission(t *testing.T) {
	ctx, r, service, result, launches := ownerWorkerProject(t)
	// agy's Gemini group, the one Marshal would use, is spent.
	ownerAgyReaders(service, ownerAgyQuota(0))
	run, rev, err := service.load(ctx, result.RunID)
	if err != nil {
		t.Fatal(err)
	}
	// Planned on agy; nobody chose it.
	run.Tasks[taskIndex(run, result.TaskID)].Worker = "agy"
	if err := service.saveMarshalState(ctx, result.RunID, run, rev, nil, nil, 0); err != nil {
		t.Fatal(err)
	}
	var notes []string
	hooked := WithManualBuildHooks(ctx, nil, func(note string) { notes = append(notes, note) })
	reply, err := manualStageAt(t, hooked, r, service, result.RunID, "build", result.TaskID)
	if err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build of the moved task = %q, %v", reply, err)
	}
	task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID)
	moved := providerHealthKey(task.Worker)
	if moved == "agy" || launches.of("agy") != 0 || launches.of(task.Worker) != 1 {
		t.Fatalf("worker after the build = %q (agy builds %d); want the task moved off spent agy and built once", task.Worker, launches.of("agy"))
	}
	for _, note := range notes {
		if strings.Contains(note, "builds with agy") {
			t.Fatalf("a notice said agy builds before admission moved the task: %q", note)
		}
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "builds with "+moved) || !strings.Contains(notes[0], "type /provider check "+moved) {
		t.Fatalf("notices = %q; want one notice naming %s, the provider that builds", notes, moved)
	}
}

// A provider-wide cooldown (agy reported a limit) does not override a
// positive reading of the group the task would use taken after it: agy with
// Gemini read at 36% after the limit still builds a Gemini task. A reading
// from before the limit keeps the cooldown, and the spent group stays out.
func TestProviderCooldownYieldsToFreshGroupQuota(t *testing.T) {
	ctx, r, service, result, launches := ownerWorkerProject(t)
	ownerAgyReaders(service, ownerAgyQuota(36))
	ownerReassign(t, ctx, r, service, result.RunID, result.TaskID, "agy")
	policy := service.projectSettingsSnapshot(ctx, marshal.DefaultSettings())
	const gemini, claude = "gemini-4-neon-high", "claude-opus-5-5-high"

	markProviderUnavailable("agy", time.Now().Add(time.Hour))
	limitAt := providerHealth.MarkedAt("agy")
	if limitAt.IsZero() {
		t.Fatal("the cooldown has no time it was recorded at")
	}
	reading := ownerAgyQuota(36)
	room := func(provider, model string, since time.Time) bool {
		return providerHealthKey(provider) == "agy" && usage.FamilyRoomAfter(reading, model, since, time.Now())
	}
	service.ModelRoomSince = room
	r.SetModelRoomReader(room)
	r.SetQuotaReader(service.QuotaLeft)
	r.SetModelQuotaReader(service.ModelQuotaLeft)

	// The reading is older than the limit: the cooldown stands.
	reading.AsOf = limitAt.Add(-time.Minute)
	if why := service.workerCannotRun(ctx, "agy", gemini, policy, service.clock()); !strings.Contains(why, "reached its limit") {
		t.Fatalf("agy with a reading from before its limit: %q; want the cooldown to stand", why)
	}
	if !r.workerOutOfLimitFor("agy", gemini, time.Now()) {
		t.Fatal("the tasks stage would assign agy during its cooldown on a reading from before the limit")
	}
	_, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID)
	var refusal *OwnerWorkerError
	if !errors.As(err, &refusal) || launches.of("agy") != 0 {
		t.Fatalf("build during the cooldown = %v (agy builds %d); want it refused", err, launches.of("agy"))
	}

	// The reading was taken after the limit and shows Gemini at 36%.
	reading.AsOf = limitAt.Add(time.Second)
	if why := service.workerCannotRun(ctx, "agy", gemini, policy, service.clock()); why != "" {
		t.Fatalf("agy with Gemini read at 36%% after the limit cannot run a Gemini task: %q", why)
	}
	if r.workerOutOfLimitFor("agy", gemini, time.Now()) || r.workerOutOfLimit("agy", time.Now()) {
		t.Fatal("the tasks stage calls agy out of limit although its Gemini group was read with limit left after the limit")
	}
	if why := service.workerCannotRun(ctx, "agy", claude, policy, service.clock()); !strings.Contains(why, "has no limit left for "+claude) {
		t.Fatalf("a task on agy's spent Claude and GPT group: %q; want it out of limit", why)
	}
	if !r.workerOutOfLimitFor("agy", claude, time.Now()) {
		t.Fatal("the tasks stage would route a task to agy's spent Claude and GPT group")
	}
	reply, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID)
	if err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build with Gemini read at 36%% after the limit = %q, %v", reply, err)
	}
	if launches.of("agy") != 1 || launches.of("claude")+launches.of("codex") != 0 {
		t.Fatalf("builds: agy %d, claude %d, codex %d; want the one build on agy", launches.of("agy"), launches.of("claude"), launches.of("codex"))
	}
}

// agy's reading reports only its spent Claude and GPT group. With the
// readers wired as the Board wires them, the missing Gemini reading is
// unknown, not 0%: a task that would run on Gemini stays on agy, agy is not
// marked as cooling, and nothing says it cannot run.
func TestMissingGeminiReadingKeepsAgyUsable(t *testing.T) {
	fx, run, rev := agyRouteFixture(t, "")
	q := usage.Quota{Provider: "agy", Known: true, AsOf: time.Now(), Windows: []usage.Window{
		{Label: "Claude and GPT wk", LeftPercent: 0, ResetsAt: time.Now().Add(96 * time.Hour)},
	}}
	fx.QuotaLeft = func(provider string) (int, bool) {
		if provider != "agy" {
			return 50, true
		}
		return q.UsedLeft("", time.Now())
	}
	fx.ModelQuotaLeft = func(provider, model string) (int, bool, bool) {
		if provider != "agy" {
			return 50, true, false
		}
		w, ok := q.ModelBindingAt(model, time.Now())
		if !ok {
			return 0, false, q.HasModelSpecificWindows(model)
		}
		return 100 - w.UsedShown(), true, q.HasModelSpecificWindows(model)
	}
	if left, known := fx.QuotaLeft("agy"); known {
		t.Fatalf("agy's limit left read as %d%%, known, from a reading without its Gemini group", left)
	}
	if _, _, err := fx.admitProviderDispatch(t.Context(), "run", &run, rev, 0, "brief"); err != nil {
		t.Fatalf("admitProviderDispatch: %v", err)
	}
	if run.Tasks[0].Worker != "agy" || isProviderUnavailable("agy", fx.clock()) {
		t.Fatalf("worker = %s; a missing Gemini reading moved the task or marked agy as out of limit", run.Tasks[0].Worker)
	}
	policy := fx.projectSettingsSnapshot(t.Context(), run.Settings)
	if why := fx.workerCannotRun(t.Context(), "agy", usedModel("agy", ""), policy, fx.clock()); why != "" {
		t.Fatalf("agy cannot run on a missing Gemini reading: %q", why)
	}
	// The group that is reported and spent still refuses a task routed to it.
	if why := fx.workerCannotRun(t.Context(), "agy", "claude-opus-5-5-high", policy, fx.clock()); !strings.Contains(why, "has no limit left for claude-opus-5-5-high") {
		t.Fatalf("a task on the reported spent group: %q", why)
	}
}

// The tasks stage judges each task on the model its own route names: a task
// routed to agy's spent Claude and GPT group is moved although agy has limit
// left for the Gemini model it would otherwise use, and its neighbours on
// agy stay.
func TestTasksStageMovesASpentExplicitRoute(t *testing.T) {
	ResetProviderCooldowns()
	t.Cleanup(ResetProviderCooldowns)
	defer func(old []string) { workerFallbackOrder = old }(workerFallbackOrder)
	workerFallbackOrder = []string{"agy", "codex", "claude"}
	const spentModel = "claude-opus-5-5-high"
	q := ownerAgyQuota(36)
	now := time.Now()
	r := &Runtime{}
	r.SetQuotaReader(func(provider string) (int, bool) {
		if provider != "agy" {
			return 50, true
		}
		return q.UsedLeft("", now)
	})
	r.SetModelQuotaReader(func(provider, model string) (int, bool, bool) {
		if provider != "agy" {
			return 0, false, false
		}
		w, ok := q.ModelBindingAt(model, now)
		if !ok {
			return 0, false, q.HasModelSpecificWindows(model)
		}
		return 100 - w.UsedShown(), true, true
	})
	if r.workerOutOfLimit("agy", now) {
		t.Fatal("agy with Gemini at 36% is out of limit for the model it would use")
	}
	if !r.workerOutOfLimitFor("agy", spentModel, now) {
		t.Fatal("agy is not out of limit for a model of its spent Claude and GPT group")
	}
	draft := MarshalDraft{Tasks: []marshal.Task{
		{PlanTaskID: "routed", Worker: "agy"},
		{PlanTaskID: "plain", Worker: "agy"},
		{PlanTaskID: "gemini", Worker: "agy"},
	}}
	draft.Plan.Routes = map[string]plan.Route{
		"routed": {Provider: "agy", Model: spentModel},
		"gemini": {Provider: "agy", Model: "gemini-4-neon-high"},
	}
	moves, err := moveUnusableDraftWorkers(&draft, nil, func(provider, model string) bool { return r.workerOutOfLimitFor(provider, model, now) }, func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if draft.Tasks[0].Worker != "codex" || draft.Tasks[1].Worker != "agy" || draft.Tasks[2].Worker != "agy" {
		t.Fatalf("workers = %s, %s, %s; want only the task routed to the spent group moved to codex", draft.Tasks[0].Worker, draft.Tasks[1].Worker, draft.Tasks[2].Worker)
	}
	if len(moves) != 1 || !strings.Contains(moves[0], "routed goes to codex (agy has no limit left for "+spentModel+")") {
		t.Fatalf("moves = %q; want the one move with its model", moves)
	}
	if route := draft.Plan.Routes["routed"]; route.Provider != "codex" || route.Model != "" {
		t.Fatalf("route of the moved task = %+v; want codex with no model of agy", route)
	}
	if route := draft.Plan.Routes["gemini"]; route.Provider != "agy" || route.Model != "gemini-4-neon-high" {
		t.Fatalf("route of a task that stayed = %+v", route)
	}
}

// A refused rebuild leaves the hand-in as it is, and the choices it offers
// work for a handed-in task: the merge of that hand-in, never a
// reassignment (which a handed-in task refuses).
func TestRefusedRebuildOfOwnerTaskOffersNoReassign(t *testing.T) {
	ctx, r, service, result, launches := ownerWorkerProject(t)
	ownerAgyReaders(service, ownerAgyQuota(36))
	ownerReassign(t, ctx, r, service, result.RunID, result.TaskID, "agy")
	if reply, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build = %q, %v", reply, err)
	}
	before := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID)
	if before.State != marshal.HandedIn || before.ResultCommit == "" {
		t.Fatalf("after the build the task is %s with result %q", before.State, before.ResultCommit)
	}
	// The group the rebuild would use is spent now.
	ownerAgyReaders(service, ownerAgyQuota(0))
	_, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID)
	var refusal *OwnerWorkerError
	if err == nil || !errors.As(err, &refusal) {
		t.Fatalf("rebuild on spent agy = %v; want the owner's-choice refusal", err)
	}
	if refusal.Fixed != marshal.HandedIn {
		t.Fatalf("refusal names the task as %q; want handed in", refusal.Fixed)
	}
	text := err.Error()
	for _, want := range []string{"rebuild of " + result.TaskID + " did not start", "agy has no limit left for gemini-4-neon-high", "MARSHAL did not move it", "/marshal merge " + result.TaskID} {
		if !strings.Contains(text, want) {
			t.Fatalf("rebuild refusal %q lacks %q", text, want)
		}
	}
	if strings.Contains(text, "/marshal reassign") {
		t.Fatalf("rebuild refusal %q offers /marshal reassign, which the kept hand-in makes invalid", text)
	}
	after := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID)
	if after.State != marshal.HandedIn || after.Worker != "agy" || after.OwnerWorker != "agy" || after.ResultCommit != before.ResultCommit {
		t.Fatalf("after the refused rebuild: state %s worker %q owner's choice %q result %q", after.State, after.Worker, after.OwnerWorker, after.ResultCommit)
	}
	if launches.of("agy") != 1 || launches.of("claude")+launches.of("codex") != 0 {
		t.Fatalf("builds: agy %d, claude %d, codex %d; want only the first build", launches.of("agy"), launches.of("claude"), launches.of("codex"))
	}
}

// A rebuild the owner orders after a review keeps his worker: the second
// build runs on agy again, on the model admission checked.
func TestOwnerWorkerKeptThroughRebuild(t *testing.T) {
	ctx, r, service, result, launches := ownerWorkerProject(t)
	ownerAgyReaders(service, ownerAgyQuota(36))
	ownerReassign(t, ctx, r, service, result.RunID, result.TaskID, "agy")
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatal(err)
	}
	manualReviewStubVerdict(t, launches.calls, "return", "write it again")
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "review", result.TaskID); err != nil {
		t.Fatalf("review: %v", err)
	}
	if task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID); task.Worker != "agy" || task.OwnerWorker != "agy" {
		t.Fatalf("after the review worker=%q owner's choice=%q", task.Worker, task.OwnerWorker)
	}
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID)
	if task.State != marshal.HandedIn || task.Worker != "agy" || task.OwnerWorker != "agy" {
		t.Fatalf("after the rebuild: state %s worker %q owner's choice %q", task.State, task.Worker, task.OwnerWorker)
	}
	if launches.of("agy") != 2 || launches.of("claude")+launches.of("codex") != 0 {
		t.Fatalf("builds: agy %d, claude %d, codex %d; want both builds on agy", launches.of("agy"), launches.of("claude"), launches.of("codex"))
	}
	for _, model := range launches.modelsOf("agy") {
		if model != usage.MarshalFamilyModel("agy") {
			t.Fatalf("agy launches named the models %q; want the model admission checked each time", launches.modelsOf("agy"))
		}
	}
}

// A build that ran out of time keeps its work and its worker: the next
// build continues that work on the provider the owner chose.
func TestOwnerWorkerKeptThroughKeptWorkContinuation(t *testing.T) {
	ctx, r, service, result, launches := ownerWorkerProject(t)
	ownerAgyReaders(service, ownerAgyQuota(36))
	ownerReassign(t, ctx, r, service, result.RunID, result.TaskID, "agy")
	t.Setenv(marshalRoleTurnTimeoutEnv, "2s")
	base := service.Drivers["agy"].(manualTestWorker).Governed
	held := base
	attempt := 0
	var firstTree, secondTree string
	held.Run = func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		attempt++
		if attempt == 1 {
			firstTree = req.Worktree
			if err := os.WriteFile(filepath.Join(req.Worktree, "order-1.txt"), []byte("half done\n"), 0o600); err != nil {
				return nil, err
			}
			<-ctx.Done()
			return nil, ctx.Err()
		}
		secondTree = req.Worktree
		return base.Run(ctx, req)
	}
	drivers := maps.Clone(service.Drivers)
	drivers["agy"] = manualTestWorker{held}
	service.Drivers = drivers

	_, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID)
	var timeout *ManualBuildTimeoutError
	if !errors.As(err, &timeout) {
		t.Fatalf("build past its limit = %v, want a ManualBuildTimeoutError", err)
	}
	task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID)
	if task.State != marshal.Queued || task.KeptWork == "" || task.Worker != "agy" || task.OwnerWorker != "agy" {
		t.Fatalf("after the timeout: state %s kept %q worker %q owner's choice %q", task.State, task.KeptWork, task.Worker, task.OwnerWorker)
	}
	t.Setenv(marshalRoleTurnTimeoutEnv, "5m")
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatalf("continuation: %v", err)
	}
	if attempt != 2 || secondTree != firstTree {
		t.Fatalf("agy ran %d attempt(s), the second in %q; want it to continue in the kept worktree %q", attempt, secondTree, firstTree)
	}
	task = ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID)
	if task.State != marshal.HandedIn || task.Worker != "agy" || task.OwnerWorker != "agy" {
		t.Fatalf("after the continuation: state %s worker %q owner's choice %q", task.State, task.Worker, task.OwnerWorker)
	}
	if launches.of("claude")+launches.of("codex") != 0 {
		t.Fatalf("builds on other providers: claude %d, codex %d", launches.of("claude"), launches.of("codex"))
	}
}

// ownerCountingDriver counts the launches of a fixture worker.
type ownerCountingDriver struct {
	extremeMockDriver
	launched int
}

func (d *ownerCountingDriver) Launch(ctx context.Context, req driver.Request) (*driver.Handle, error) {
	d.launched++
	return d.extremeMockDriver.Launch(ctx, req)
}

// The worker the owner chose reaches its limit during the build: the task
// stops for the owner on that worker, with the reason and the choice, and
// nothing is moved. A retry keeps the worker; while it is still limited the
// rework is refused, not moved, and offers no command a returned task
// refuses; once the limit is over the rework is admitted on the same worker.
func TestOwnerWorkerKeptThroughLimitRetryAndRework(t *testing.T) {
	ResetProviderCooldowns()
	t.Cleanup(ResetProviderCooldowns)
	ctx := t.Context()
	s, _ := marshalFixture(t, 1)
	startIntegrityRun(t, s, marshal.Budget{})
	run, rev, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	run.Tasks[0].Worker, run.Tasks[0].OwnerWorker, run.Tasks[0].Mode = "codex", "codex", marshal.Governed
	if err := s.save(ctx, "run", run, rev); err != nil {
		t.Fatal(err)
	}
	limited := &ownerCountingDriver{extremeMockDriver: extremeMockDriver{mode: marshal.Governed, errMsg: "rate limit exceeded: retry after 60s"}}
	spare := &ownerCountingDriver{extremeMockDriver: extremeMockDriver{mode: marshal.Governed}}
	s.GovernedDrivers = map[string]driver.Driver{"codex": limited, "agy": spare}
	s.Drivers = s.GovernedDrivers

	dispatch, err := s.Dispatch(ctx, "run", "a", "implement feature")
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	_, err = s.CollectHandIn(ctx, "run", dispatch)
	var refusal *OwnerWorkerError
	if err == nil || !errors.As(err, &refusal) {
		t.Fatalf("hand-in after the limit = %v; want the task stopped for the owner", err)
	}
	if !strings.Contains(refusal.Reason, "reached its limit") || len(refusal.Choices) != 1 || refusal.Choices[0] != "agy" || refusal.Fixed != "" {
		t.Fatalf("refusal = %+v; want the limit as the reason and agy as the choice", refusal)
	}
	after, _, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	if task := after.Tasks[0]; task.Worker != "codex" || task.OwnerWorker != "codex" || task.State != marshal.Escalated {
		t.Fatalf("after the limit: worker %q owner's choice %q state %s; want the task stopped on codex", task.Worker, task.OwnerWorker, task.State)
	}
	assertProviderLimitPause(t, after)
	if !strings.Contains(after.Pause.Detail, "MARSHAL did not move it") || !strings.Contains(after.Pause.Detail, "/marshal reassign a agy") {
		t.Fatalf("pause = %+v; want the reason and the choice", after.Pause)
	}
	if limited.launched != 1 || spare.launched != 0 {
		t.Fatalf("launches: codex %d, agy %d; want no launch on another provider", limited.launched, spare.launched)
	}

	// The owner retries: the worker and the record of his choice stay.
	if err := s.RetryTask(ctx, "run", "a", true); err != nil {
		t.Fatalf("retry: %v", err)
	}
	after, rev, err = s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	if task := after.Tasks[0]; task.Worker != "codex" || task.OwnerWorker != "codex" || task.State != marshal.Returned {
		t.Fatalf("after the retry: worker %q owner's choice %q state %s", task.Worker, task.OwnerWorker, task.State)
	}
	// Still limited: the rework is refused, the task is not moved.
	_, _, err = s.admitProviderDispatch(ctx, "run", &after, rev, 0, "brief")
	refusal = nil
	if !errors.As(err, &refusal) {
		t.Fatalf("rework during the limit = %v; want the owner's-choice refusal", err)
	}
	if refusal.Fixed != marshal.Returned || strings.Contains(err.Error(), "/marshal reassign") || !strings.Contains(err.Error(), "Fix that, then build again.") {
		t.Fatalf("refusal for the returned task = %q (%+v); want no reassignment offered", err.Error(), refusal)
	}
	if task := after.Tasks[0]; task.Worker != "codex" || task.State != marshal.Returned {
		t.Fatalf("the refused rework changed the task: worker %q state %s", task.Worker, task.State)
	}
	// The limit is over: the rework is admitted on the owner's worker.
	ResetProviderCooldowns()
	if _, _, err := s.admitProviderDispatch(ctx, "run", &after, rev, 0, "brief"); err != nil {
		t.Fatalf("rework after the limit: %v", err)
	}
	if task := after.Tasks[0]; task.Worker != "codex" || task.OwnerWorker != "codex" || task.State != marshal.Returned {
		t.Fatalf("after admission: worker %q owner's choice %q state %s", task.Worker, task.OwnerWorker, task.State)
	}
	if spare.launched != 0 {
		t.Fatalf("agy was launched %d time(s)", spare.launched)
	}
}

// The upgrade path through the real commands: the owner's reassignment was
// accepted by a build that did not store the choice on the task. The run is
// loaded with its pin, and the spent provider refuses the build instead of
// being replaced.
func TestReassignmentFromBeforeUpgradeIsNotReplaced(t *testing.T) {
	ctx, r, service, result, launches := ownerWorkerProject(t)
	service.ProbeWorker = func(context.Context, string) error { return nil }
	ownerAgyReaders(service, ownerAgyQuota(36))
	ownerReassign(t, ctx, r, service, result.RunID, result.TaskID, "agy")
	// The run as the older build stored it: no choice on the task.
	run, rev, err := service.load(ctx, result.RunID)
	if err != nil {
		t.Fatal(err)
	}
	i := taskIndex(run, result.TaskID)
	run.Tasks[i].OwnerWorker = ""
	if err := service.saveMarshalState(ctx, result.RunID, run, rev, nil, nil, 0); err != nil {
		t.Fatal(err)
	}
	stored, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), result.RunID)
	if err != nil || stored.Value.Tasks[i].OwnerWorker != "" || stored.Value.Tasks[i].Worker != "agy" {
		t.Fatalf("stored fixture task: worker %q choice %q, %v", stored.Value.Tasks[i].Worker, stored.Value.Tasks[i].OwnerWorker, err)
	}
	if task := ownerWorkerTask(t, ctx, service, result.RunID, result.TaskID); task.OwnerWorker != "agy" || !ownerChoseWorker(task) {
		t.Fatalf("the run loaded with worker %q and owner's choice %q; want the recorded reassignment to pin it", task.Worker, task.OwnerWorker)
	}
	// agy's group is spent now: refused with the reason, not moved.
	ownerAgyReaders(service, ownerAgyQuota(0))
	_, err = manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID)
	var refusal *OwnerWorkerError
	if !errors.As(err, &refusal) {
		t.Fatalf("build = %v; want the owner's-choice refusal", err)
	}
	if n := launches.of("agy") + launches.of("claude") + launches.of("codex"); n != 0 {
		t.Fatalf("%d worker(s) started; the reassignment from before the upgrade was replaced", n)
	}
	// With limit left it builds on agy, and the choice is stored. agy cannot
	// list its models here (as in this fixture before ce86789f gave it a
	// strong catalog), so the owner's worker builds with the warning that no
	// strong model was confirmed: the choice is respected and flagged.
	var warnings []string
	service.RecordActivity = func(line string) { warnings = append(warnings, line) }
	service.WorkerModels = nil
	ownerAgyReaders(service, ownerAgyQuota(36))
	if reply, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build = %q, %v", reply, err)
	}
	if launches.of("agy") != 1 || launches.of("claude")+launches.of("codex") != 0 {
		t.Fatalf("builds: agy %d, claude %d, codex %d", launches.of("agy"), launches.of("claude"), launches.of("codex"))
	}
	if !slices.ContainsFunc(warnings, func(line string) bool { return strings.Contains(line, "Warning") && strings.Contains(line, "agy") }) {
		t.Fatalf("missing worker strength warning: %v", warnings)
	}
	if stored, err = r.Store().GetMarshalRun(ctx, r.ProjectID(), result.RunID); err != nil || stored.Value.Tasks[i].OwnerWorker != "agy" {
		t.Fatalf("stored after the build: owner's choice %q, %v", stored.Value.Tasks[i].OwnerWorker, err)
	}
}
