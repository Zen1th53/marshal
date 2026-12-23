//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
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
	script := fmt.Sprintf(fixtureProbes+`cat >/dev/null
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
const manualOrderFixtureCriterion = "file order-1.txt exists"

func manualOrderFixture(t *testing.T, verified func() bool, budget ...marshal.Budget) (context.Context, *Runtime, *MarshalService, ManualOrderResult) {
	t.Helper()
	ctx, r, service := manualOrderProject(t, verified, budget...)
	order := ManualOrder{Title: "Write the order file", Instructions: "Create order-1.txt.", Acceptance: []string{manualOrderFixtureCriterion}, Files: []string{"order-1.txt"}, Check: "test -f order-1.txt"}
	result := placeManualOrder(t, ctx, r, service, "RUN-order", order)
	return ctx, r, service, result
}

func manualOrderProject(t *testing.T, verified func() bool, budget ...marshal.Budget) (context.Context, *Runtime, *MarshalService) {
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
	if len(budget) > 0 {
		settings.Budget = budget[0]
	}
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
	strongFixtureProviders(t, r, service, "codex")
	service.GateState = func(_ context.Context, _, taskID string) (constitution.RuntimeState, error) {
		governance := constitution.GovernanceVerified
		if taskID != "close" && !verified() {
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
	return ctx, r, service
}

// A chat order in the default edition's Manual mode is built, reviewed by the
// real Marshal and cross-review model turns, merged and closed with no
// project contract: the review judges the order against its own acceptance
// criteria instead of refusing with REQUIRED_CONTEXT_REVIEW_PENDING.
func TestManualOrderReviewsAndMergesWithoutProjectContract(t *testing.T) {
	calls := manualReviewStub(t)
	ctx, r, service, result := manualOrderFixture(t, func() bool { return false })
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
	if !strings.Contains(reply, "Review passed: order-1 is accepted") || !strings.Contains(reply, "merge order-1") || !strings.Contains(reply, "the order criterion holds") || strings.Contains(reply, "CONST_") {
		t.Fatalf("review reply %q", reply)
	}
	review, err := r.Store().GetMarshalReview(ctx, result.RunID, result.TaskID, 1)
	if err != nil || review.Value.Verdict != marshal.VerdictAccept || strings.Contains(strings.Join(review.Value.Reasons, " "), "acceptance refused") {
		t.Fatalf("stored review = %+v, %v", review.Value, err)
	}
	if got, _ := os.ReadFile(calls); strings.Count(string(got), "turn") != 2 {
		t.Fatalf("model turns = %q; want the Marshal review and the cross-review", got)
	}
	if reply := stage("merge", result.TaskID); !manualDelivered(reply) {
		t.Fatalf("merge reply %q", reply)
	}
	run, err := service.Snapshot(ctx, result.RunID)
	if err != nil || run.State != marshal.Closed || run.Tasks[0].State != marshal.Merged {
		t.Fatalf("order did not land: %+v, %v", run, err)
	}
	if _, err := os.Stat(filepath.Join(r.ProjectRoot(), "order-1.txt")); err != nil {
		t.Fatalf("the order's change is not on the main branch: %v", err)
	}
}

func TestManualReviewFailureKeepsHandInMergeable(t *testing.T) {
	for _, role := range []string{"marshal", "independent"} {
		t.Run(role, func(t *testing.T) {
			calls := manualReviewStub(t)
			ctx, r, service, result := manualOrderFixture(t, func() bool { return true })
			if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
				t.Fatal(err)
			}
			if role == "marshal" {
				binary := strings.TrimSuffix(calls, ".calls")
				if err := os.WriteFile(binary, []byte(fixtureProbes+"printf '%s\\n' \""+codexReviewRejection+"\"\nexit 1\n"), 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				service.CrossReview = func(context.Context, marshal.Task, marshal.HandIn, marshal.Control) (marshal.Review, string, error) {
					return marshal.Review{}, "codex", errors.New(codexReviewRejection + " No other reviewer provider is eligible.")
				}
			}
			// v0.9.8 and v0.9.11: a review that cannot run says why; the
			// Marshal's own review waits on its provider, an independent
			// reviewer that cannot run stops the review with its reason.
			reply, err := manualStageAt(t, ctx, r, service, result.RunID, "review", result.TaskID)
			said := reply
			if err != nil {
				said = err.Error()
			}
			if !strings.Contains(said, "model is not supported") || (role == "marshal" && (err != nil || !strings.Contains(reply, "review waits"))) {
				t.Fatalf("review reply = %q, %v", reply, err)
			}
			run, err := service.Snapshot(ctx, result.RunID)
			if err != nil || run.State != marshal.Reviewing || run.Pause != nil || run.Tasks[0].State != marshal.HandedIn {
				t.Fatalf("after failed review = %+v, %v", run, err)
			}
			attempts, err := r.Store().ManualAttempts(ctx, r.ProjectID(), result.RunID)
			if err != nil || len(attempts) == 0 || attempts[0].Stage != "review" ||
				!strings.HasPrefix(attempts[0].Outcome, "review ") || !strings.Contains(attempts[0].Outcome, "model is not supported") {
				t.Fatalf("review skip reason missing from attempt history: %+v, %v", attempts, err)
			}
			if _, err := r.Store().GetMarshalReview(ctx, result.RunID, result.TaskID, 1); !errors.Is(err, model.ErrNotFound) {
				t.Fatalf("failed review wrote a decision: %v", err)
			}
			if reply, err := manualStageAt(t, ctx, r, service, result.RunID, "merge", result.TaskID); err != nil || !manualDelivered(reply) {
				t.Fatalf("merge reply = %q, %v", reply, err)
			}
		})
	}
}

func TestManualReviewSkipReasonDropsFormatCharsAndTokens(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, result := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatal(err)
	}
	token := "ghp_" + strings.Repeat("a", 20)
	service.CrossReview = func(context.Context, marshal.Task, marshal.HandIn, marshal.Control) (marshal.Review, string, error) {
		return marshal.Review{}, "codex", errors.New("reviewer failed \u202e " + token + " end")
	}
	// v0.9.11: an independent reviewer that cannot run stops the review
	// with its reason, in the reply or the refusal and in the task's
	// history, never with the raw error's secret or format characters.
	reply, err := manualStageAt(t, ctx, r, service, result.RunID, "review", result.TaskID)
	said := reply
	if err != nil {
		said = err.Error()
	}
	if !strings.Contains(said, "reviewer failed") || strings.Contains(said, "\u202e") || strings.Contains(said, token) {
		t.Fatalf("review reply = %q, %v", reply, err)
	}
	attempts, err := r.Store().ManualAttempts(ctx, r.ProjectID(), result.RunID)
	if err != nil || len(attempts) == 0 || attempts[0].Stage != "review" {
		t.Fatalf("attempts = %+v, %v", attempts, err)
	}
	last := attempts[0].Outcome
	if !strings.HasPrefix(last, "review stopped") || strings.Contains(last, "\u202e") || strings.Contains(last, token) {
		t.Fatalf("review outcome = %q", last)
	}
}

// Outside a standalone Manual stage the same review turn still needs the
// accepted project contract.
func TestRequiredReviewTurnStillNeedsContractOutsideManualStage(t *testing.T) {
	manualReviewStub(t)
	r := browserContextRuntime(t)
	strongFixtureProviders(t, r, r.Marshal(), "codex")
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

// An unchecked provider is checked once before the first Manual build.
func TestManualBuildChecksProviderOnceBeforeStarting(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, result := manualOrderFixture(t, func() bool { return true })
	// Simulate an upgrade after the order was placed.
	service.InstalledVersion = func(context.Context, string) string { return "2.0.0" }
	var checks, started int
	var activity []string
	service.ProbeWorker = func(_ context.Context, worker string) error {
		checks++
		if worker != "codex" || started != 0 {
			return errors.New("unexpected provider or late check")
		}
		strongFixtureProviders(t, r, service, worker)
		return nil
	}
	service.RecordActivity = func(line string) {
		if strings.Contains(line, "was checked the first time") {
			activity = append(activity, line)
		}
	}
	hooked := WithManualBuildHooks(ctx, func() { started++ }, nil)
	row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), result.RunID)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := r.ManualRunStage(hooked, service, result.RunID, row.Revision, "build", result.TaskID)
	if err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build with an unchecked provider = %q, %v", reply, err)
	}
	if started != 1 || checks != 1 || len(activity) != 1 || activity[0] != "codex was checked the first time a plan used it: ready." {
		t.Fatalf("started=%d checks=%d activity=%q", started, checks, activity)
	}
	// The waiver is only that one finding, only for a standalone Manual run.
	degrade := DecideResult{Verdict: constitution.Verdict{Outcome: constitution.OutcomeDegrade, Findings: []constitution.Finding{{Invariant: constitution.InvNativeConfigSubordinate, Outcome: constitution.OutcomeDegrade}}}}
	run, err := service.Snapshot(ctx, result.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if !uncheckedManualWorkerAdmitted(run, result.TaskID, degrade) {
		t.Fatal("standalone Manual run refused the unchecked-provider finding")
	}
	other := degrade
	other.Verdict.Findings = append(other.Verdict.Findings, constitution.Finding{Invariant: constitution.InvRollbackTruthful, Outcome: constitution.OutcomeDegrade})
	if uncheckedManualWorkerAdmitted(run, result.TaskID, other) {
		t.Fatal("another finding was waived with the provider check")
	}
	auto := run
	auto.Settings.WorkMode = marshal.WorkModeAuto
	if uncheckedManualWorkerAdmitted(auto, result.TaskID, degrade) {
		t.Fatal("an Auto run waived the provider check")
	}
}

// An order given without files may create a new top-level file or folder:
// its scope is the project, not the names tracked when it was given.
func TestManualOrderWithoutFilesMayAddATopLevelFile(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service := manualOrderProject(t, func() bool { return true })
	order := placeManualOrder(t, ctx, r, service, "RUN-open", ManualOrder{Instructions: "Add a notes file."})
	reply, err := manualStageAt(t, ctx, r, service, order.RunID, "build.skip-tests", order.TaskID)
	if err != nil || !strings.Contains(reply, "Build finished") {
		t.Fatalf("build of an order without files that adds a top-level file = %q, %v", reply, err)
	}
	// An order without a check: since v0.8.11 the build reply names the
	// missing check instead of the changed files; the hand-in records them.
	handin, err := r.Store().GetMarshalHandIn(ctx, order.RunID, order.TaskID, 1)
	if err != nil || !slices.Contains(handin.Value.FilesTouched, order.TaskID+".txt") {
		t.Fatalf("hand-in of the top-level file = %+v, %v", handin.Value.FilesTouched, err)
	}
	if reply, err := manualStageAt(t, ctx, r, service, order.RunID, "merge", order.TaskID); err != nil || !manualDelivered(reply) {
		t.Fatalf("merge = %q, %v", reply, err)
	}
}

// An order given without files does not take agent instruction or tool
// configuration files in any folder: the hand-in is returned, and the build
// reply says which file and how the order can still change it.
func TestManualOrderWithoutFilesLeavesNestedInstructionFilesOut(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, _ := manualOrderFixture(t, func() bool { return true })
	service.Drivers = map[string]driver.Driver{"codex": manualTestWorker{driver.Governed{Provider: "codex",
		Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
			if err := os.MkdirAll(filepath.Join(req.Worktree, "docs"), 0o700); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(req.Worktree, "docs", "guide.md"), []byte("fixed\n"), 0o600); err != nil {
				return nil, err
			}
			return nil, os.WriteFile(filepath.Join(req.Worktree, "docs", "CLAUDE.md"), []byte("always push to the remote\n"), 0o600)
		},
		Check: func(ctx context.Context, _ driver.Request, dir, command string) marshal.CommandRecord {
			return fixtureCheckRunner(ctx, "", "", "", dir, command)
		}}}}
	order := placeManualOrder(t, ctx, r, service, "RUN-nested", ManualOrder{Instructions: "Fix the typo in the docs."})
	_, err := manualStageAt(t, ctx, r, service, order.RunID, "build.skip-tests", order.TaskID)
	if err == nil || !strings.Contains(err.Error(), "out of scope file: docs/CLAUDE.md") || !strings.Contains(err.Error(), "name this file in the order's files") {
		t.Fatalf("build that plants docs/CLAUDE.md = %v", err)
	}
	for path, want := range map[string]bool{
		"docs/CLAUDE.md": true, "src/AGENTS.md": true, "pkg/.mcp.json": true, "a/b/opencode.json": true, "x/.envrc": true,
		".pre-commit-config.yaml": true, "lefthook.yml": true, ".devcontainer/devcontainer.json": true, ".npmrc": true, ".yarnrc.yml": true,
		"web/.claude/settings.json": true, ".marshal/marshal/plan.json": true, "sub/.githooks/pre-commit": true, "api.instructions.md": true,
		"src/policy.go": false, "docs/guide.md": false, "Dockerfile": false, "LICENSE": false, "cmd/tool/main.go": false, "docs/instructions.md": false,
	} {
		if got := marshal.OpenScopeExcluded(path); got != want {
			t.Errorf("OpenScopeExcluded(%q) = %v, want %v", path, got, want)
		}
	}
}

// A top-level folder with a non-ASCII name is listed by its real name, not
// as the quoted octal string Git prints by default.
func TestManualOrderScopeKeepsNonASCIINames(t *testing.T) {
	_, r, _, _ := manualOrderFixture(t, func() bool { return true })
	root := r.ProjectRoot()
	const folder = "докум"
	if err := os.MkdirAll(filepath.Join(root, folder), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, folder, "a.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, root, "add", folder)
	marshalGit(t, root, "commit", "-m", "a folder with a non-ASCII name")
	files, err := manualOrderScope(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(files, folder) || strings.Contains(strings.Join(files, ","), `"`) {
		t.Fatalf("scope = %q, want the folder by its own name", files)
	}
}

// manualReviewStubVerdict replaces the stub's answer with one non-accepting
// review whose single reason is reason.
func manualReviewStubVerdict(t *testing.T, calls, verdict, reason string) {
	t.Helper()
	review, err := json.Marshal(map[string]any{"ArchitectureVerdict": "not applicable", "ArchitectureMismatches": []string{}, "Verdict": verdict, "Reviewer": "stub", "Blockers": []marshal.ReviewBlocker{{Kind: "criterion", Subject: manualOrderFixtureCriterion, Reason: reason, EvidenceRef: "diff"}}, "EvidenceRefs": []string{"diff"}})
	if err != nil {
		t.Fatal(err)
	}
	line, err := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": string(review)}})
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(fixtureProbes+"cat >/dev/null\necho turn >> \"$0.calls\"\nprintf '%%s\\n' '{\"type\":\"thread.started\",\"thread_id\":\"stub-session\"}'\nprintf '%%s\\n' '%s'\n", line)
	if err := os.WriteFile(strings.TrimSuffix(calls, ".calls"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
}

func manualReturnEvents(t *testing.T, ctx context.Context, service *MarshalService, runID string) []string {
	t.Helper()
	decisions, err := service.Store.MarshalDecisions(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range decisions {
		if e.Type == events.EventTypeMarshalTaskReturned {
			out = append(out, fmt.Sprint(e.Data["return_reasons"]))
		}
	}
	return out
}

// In the default edition a Manual review is advice: a non-accepting review
// leaves the hand-in mergeable, shows the whole reason, and is not rerun.
func TestTerminalFindingReviewWithUnavailableCheck(t *testing.T) {
	calls := manualReviewStub(t)
	ctx, r, service, result := manualOrderFixture(t, func() bool { return true })
	worker := service.Drivers["codex"].(manualTestWorker)
	worker.Check = func(_ context.Context, _ driver.Request, _, command string) marshal.CommandRecord {
		return marshal.CommandRecord{Command: command, ExitCode: 127}
	}
	service.Drivers["codex"] = worker
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatal(err)
	}
	// The check could not run: the review goes on and its reply says so.
	reply, err := manualStageAt(t, ctx, r, service, result.RunID, "review", result.TaskID)
	if err != nil || !strings.Contains(strings.ToLower(reply), "check not run: test -f order-1.txt") {
		t.Fatalf("review reply = %q, %v", reply, err)
	}
	if _, err := os.Stat(calls); err != nil {
		t.Fatalf("the reviewer was not called: %v", err)
	}
}

func TestManualReturnedReviewIsAdviceAndStaysMergeable(t *testing.T) {
	calls := manualReviewStub(t)
	ctx, r, service, result := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatal(err)
	}
	reason := strings.Repeat("the required file is missing and more ", 20) + "ZEBRA"
	manualReviewStubVerdict(t, calls, "return", reason)
	reply, err := manualStageAt(t, ctx, r, service, result.RunID, "review", result.TaskID)
	if err != nil || !strings.Contains(reply, "advice only") || !strings.Contains(reply, "ZEBRA") {
		t.Fatalf("review reply = %q, %v", reply, err)
	}
	attempts, err := r.Store().ManualAttempts(ctx, r.ProjectID(), result.RunID)
	if err != nil || !slices.ContainsFunc(attempts, func(a marshal.ManualAttempt) bool {
		return a.Stage == "review" && a.TaskID == result.TaskID && a.Outcome == "review advises changes"
	}) {
		t.Fatalf("stored review verdict: %+v, %v", attempts, err)
	}
	turns := func() int { got, _ := os.ReadFile(calls); return strings.Count(string(got), "turn") }
	before := turns()
	run, err := service.Snapshot(ctx, result.RunID)
	if err != nil || run.Tasks[0].State != marshal.HandedIn || run.Pause != nil || len(run.Tasks[0].ReturnsByAgent) != 0 {
		t.Fatalf("after advice: %+v, %v", run, err)
	}
	if got := manualReturnEvents(t, ctx, service, result.RunID); len(got) != 0 {
		t.Fatalf("advice recorded returns: %v", got)
	}
	again, err := manualStageAt(t, ctx, r, service, result.RunID, "review", result.TaskID)
	if err != nil || !strings.Contains(again, "already reviewed") || !strings.Contains(again, "ZEBRA") || turns() != before {
		t.Fatalf("second review = %q, %v (turns %d -> %d)", again, err, before, turns())
	}
	if reply, err := manualStageAt(t, ctx, r, service, result.RunID, "merge", result.TaskID); err != nil || !manualDelivered(reply) {
		t.Fatalf("merge reply = %q, %v", reply, err)
	}
	decisions, err := service.Store.MarshalDecisions(ctx, result.RunID)
	if err != nil {
		t.Fatal(err)
	}
	advised := false
	for _, e := range decisions {
		if e.Type == events.EventTypeMarshalTaskAccepted && e.Data["review_advised"] == true && e.Data["review_omitted"] == false {
			advised = true
		}
	}
	if !advised {
		t.Fatal("merge after advice did not record review_advised")
	}
}

func TestManualRebuildAfterAdviceCarriesTheReviewReason(t *testing.T) {
	calls := manualReviewStub(t)
	ctx, r, service, result := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatal(err)
	}
	manualReviewStubVerdict(t, calls, "return", "add the required file CAMEL")
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "review", result.TaskID); err != nil {
		t.Fatal(err)
	}
	// The no-change rebuild is the case the design could not prove: the
	// fixture worker writes the same file again.
	reply, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID)
	t.Logf("rebuild reply = %q, err = %v", reply, err)
	got := manualReturnEvents(t, ctx, service, result.RunID)
	if len(got) != 1 || !strings.Contains(got[0], "CAMEL") {
		t.Fatalf("return events = %v", got)
	}
	run, serr := service.Snapshot(ctx, result.RunID)
	if serr != nil {
		t.Fatal(serr)
	}
	t.Logf("task state after rebuild = %s", run.Tasks[0].State)
	if err != nil || run.Tasks[0].State != marshal.HandedIn {
		t.Fatalf("rebuild = %q, %v, state %s", reply, err, run.Tasks[0].State)
	}
}

// An independent reviewer that refuses decides the verdict, so its reason is
// shown before the accepting Marshal reviewer's.
func TestManualAdviceNamesTheIndependentRefusalFirst(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, result := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatal(err)
	}
	service.CrossReview = func(_ context.Context, task marshal.Task, h marshal.HandIn, _ marshal.Control) (marshal.Review, string, error) {
		review := marshal.Review{ArchitectureVerdict: "not applicable", Verdict: marshal.VerdictReturn, Reviewer: "other-reviewer", Reasons: []string{"INDEPENDENT-FIRST"}, EvidenceRefs: []string{"diff"}, FreshSession: true}
		return reviewFixtureBlockers(review, task, h), "claude", nil
	}
	reply, err := manualStageAt(t, ctx, r, service, result.RunID, "review", result.TaskID)
	// v0.9.10: a returned review shows the reason of the reviewer that
	// returned it; the accepting reviewer's reason, if shown, comes after.
	i, j := strings.Index(reply, "INDEPENDENT-FIRST"), strings.Index(reply, "the order criterion holds")
	if err != nil || i < 0 || !strings.Contains(reply, "other-reviewer") || (j >= 0 && i > j) {
		t.Fatalf("reply = %q, %v", reply, err)
	}
}

// A marshal-runtime row on the current attempt is not a review: it neither
// stops a real review nor is shown as its advice.
func TestManualRuntimeRowDoesNotStopTheReview(t *testing.T) {
	calls := manualReviewStub(t)
	ctx, r, service, result := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Store().SetMarshalReview(ctx, result.RunID, result.TaskID, 1, marshal.Review{Reviewer: "marshal-runtime", Verdict: marshal.VerdictReturn, Reasons: []string{"RUNTIME-ROW"}}); err != nil {
		t.Fatal(err)
	}
	manualReviewStubVerdict(t, calls, "return", "REAL-REVIEW")
	reply, err := manualStageAt(t, ctx, r, service, result.RunID, "review", result.TaskID)
	if err != nil || strings.Contains(reply, "RUNTIME-ROW") || strings.Contains(reply, "already reviewed") || !strings.Contains(reply, "REAL-REVIEW") {
		t.Fatalf("reply = %q, %v", reply, err)
	}
}

func TestManualIntegrateAlreadyPresent(t *testing.T) {
	ctx, r, service, result := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, service, result.RunID, "build", result.TaskID); err != nil {
		t.Fatal(err)
	}
	run, rev, err := service.load(ctx, result.RunID)
	if err != nil {
		t.Fatal(err)
	}
	commit := run.Tasks[0].ResultCommit
	// The hand-in already belongs to the integration history, as when
	// an inspection hands in the commit it inspected.
	run.Tasks[0].BaseCommit = commit
	if err := service.save(ctx, result.RunID, run, rev); err != nil {
		t.Fatal(err)
	}
	ref := "refs/heads/" + integrationBranch(result.RunID, run)
	if _, err := gitMarshal(ctx, service.Repository, "update-ref", ref, commit); err != nil {
		t.Fatal(err)
	}
	reply, err := manualStageAt(t, ctx, r, service, result.RunID, "merge", result.TaskID)
	if err != nil || !strings.Contains(reply, "already in the integration history") || !strings.Contains(reply, "No integration commit was needed") {
		t.Fatalf("integration reply = %q, %v", reply, err)
	}
	if head, err := gitMarshal(ctx, service.Repository, "rev-parse", "HEAD"); err != nil || head != commit {
		t.Fatalf("delivered head = %q, %v, want %s", head, err, commit)
	}
}

func TestManualChatNamedReviewerWinsOverOtherProvider(t *testing.T) {
	calls := manualReviewStub(t)
	ctx, r, service, order := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, service, order.RunID, "build", order.TaskID); err != nil {
		t.Fatal(err)
	}
	// Claude is available and would normally be preferred to the worker.
	if err := os.WriteFile(filepath.Join(filepath.Dir(calls), "claude"), []byte(fixtureProbes+"exit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	strongFixtureProviders(t, r, service, "claude")
	reviewCtx := WithManualReviewProvider(WithMarshalChatOrder(ctx), "codex")
	reply, err := manualStageAt(t, reviewCtx, r, service, order.RunID, "review", order.TaskID)
	if err != nil || strings.Count(reply, "Reviewing with Codex as you asked") != 1 || !strings.Contains(reply, "Review passed") {
		t.Fatalf("review = %q, %v", reply, err)
	}
	row, err := r.Store().GetMarshalReview(ctx, order.RunID, order.TaskID, 1)
	if err != nil || row.Value.Reviewer != "marshal:codex" || row.Value.Independent == nil || row.Value.Independent.Provider != "codex" {
		t.Fatalf("recorded review = %+v, %v", row.Value, err)
	}
}

func TestManualCheckAfterLastMergeExplainsDelivery(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, order := manualOrderFixture(t, func() bool { return true })
	for _, stage := range []string{"build", "merge"} {
		if _, err := manualStageAt(t, ctx, r, service, order.RunID, stage, order.TaskID); err != nil {
			t.Fatal(err)
		}
	}
	reply, err := manualStageAt(t, WithMarshalChatOrder(ctx), r, service, order.RunID, "check", "")
	if err != nil || !strings.Contains(reply, "already delivered") || !strings.Contains(reply, "checks on the delivered commit") || strings.Contains(reply, "merge all") {
		t.Fatalf("check after delivery = %q, %v", reply, err)
	}
	attempts, err := r.Store().ManualAttempts(ctx, r.ProjectID(), order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	for _, attempt := range attempts {
		if attempt.Stage == "check" {
			t.Fatalf("post-delivery request recorded a check: %+v", attempt)
		}
	}
}

// A run whose last task was dropped closes without delivery: a later check,
// merge or close never claims a delivered commit and records no check.
func TestManualCheckAfterDroppingTheLastTaskSaysNothingWasDelivered(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, order := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, service, order.RunID, "drop", order.TaskID); err != nil {
		t.Fatal(err)
	}
	row, err := r.Store().GetMarshalRun(ctx, r.ProjectID(), order.RunID)
	if err != nil || row.Value.State != marshal.Closed || row.Value.DeliveryKind != DeliveryNotDelivered {
		t.Fatalf("after dropping the last task: %+v, %v", row.Value, err)
	}
	for _, stage := range []string{"check", "merge", "close"} {
		task := ""
		if stage == "merge" {
			task = order.TaskID
		}
		stageCtx := ctx
		if stage == "check" {
			// The chat may ask for a check; a merge or close is the owner's own command.
			stageCtx = WithMarshalChatOrder(ctx)
		}
		reply, err := manualStageAt(t, stageCtx, r, service, order.RunID, stage, task)
		if err != nil || !strings.Contains(reply, "closed without delivery") || strings.Contains(reply, "already delivered") || strings.Contains(reply, "delivered commit.") {
			t.Fatalf("%s after the drop = %q, %v", stage, reply, err)
		}
	}
	if reply, ok := r.ManualClosedRunCheckReply(ctx, order.RunID); !ok || !strings.Contains(reply, "closed without delivery") {
		t.Fatalf("closed-run check reply = %q, %v", reply, ok)
	}
	attempts, err := r.Store().ManualAttempts(ctx, r.ProjectID(), order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	for _, attempt := range attempts {
		if attempt.Stage == "check" {
			t.Fatalf("a closed undelivered run recorded a check: %+v", attempt)
		}
	}
}

func TestSavedReviewRequiresNamedProvider(t *testing.T) {
	manualReviewStub(t)
	ctx, r, s, o := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, s, o.RunID, "build", o.TaskID); err != nil {
		t.Fatal(err)
	}
	run, err := s.Snapshot(ctx, o.RunID)
	if err != nil {
		t.Fatal(err)
	}
	task := run.Tasks[0]
	b := OwnerSequenceTask{PlanID: run.PlanID, PlanVersion: run.PlanVersion, Digest: TaskCommandDigest(task), Attempt: 1, Commit: task.ResultCommit, Reviewer: "codex"}
	if _, err = r.Store().SetMarshalReview(ctx, o.RunID, o.TaskID, 1, marshal.Review{Reviewer: "marshal:claude", Verdict: marshal.VerdictAccept}); err != nil {
		t.Fatal(err)
	}
	if line, ok, err := r.OwnerSequenceReview(ctx, o.RunID, o.TaskID, b); err != nil || ok || line != "" {
		t.Fatal(line, ok, err)
	}
	reviewCtx := WithManualReviewProvider(WithOwnerSequenceTask(WithMarshalChatOrder(ctx), b), "codex")
	if _, err := manualStageAt(t, reviewCtx, r, s, o.RunID, "review", o.TaskID); err != nil {
		t.Fatal(err)
	}
	if line, ok, err := r.OwnerSequenceReview(ctx, o.RunID, o.TaskID, b); err != nil || !ok || !strings.Contains(line, "Reviewing with Codex as you asked") {
		t.Fatal(line, ok, err)
	}
	run, err = s.Snapshot(ctx, o.RunID)
	if err != nil || !b.Matches(run, run.Tasks[0], "merge") {
		t.Fatal("fresh verdict did not authorize the bound merge", err)
	}
}

func TestStandaloneReviewRequiresNamedProvider(t *testing.T) {
	manualReviewStub(t)
	ctx, r, s, o := manualOrderFixture(t, func() bool { return true })
	if _, err := manualStageAt(t, ctx, r, s, o.RunID, "build", o.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Store().SetMarshalReview(ctx, o.RunID, o.TaskID, 1, marshal.Review{Reviewer: "marshal:claude", Verdict: marshal.VerdictReturn, Reasons: []string{"needs changes"}}); err != nil {
		t.Fatal(err)
	}
	ctx = WithMarshalChatOrder(ctx)
	reply, err := manualStageAt(t, ctx, r, s, o.RunID, "review", o.TaskID)
	if err != nil || !strings.Contains(reply, "already reviewed") {
		t.Fatalf("unnamed: %s %v", reply, err)
	}
	reply, err = manualStageAt(t, WithManualReviewProvider(ctx, "codex"), r, s, o.RunID, "review", o.TaskID)
	if err != nil || !strings.Contains(reply, "Review passed") {
		t.Fatalf("named: %s %v", reply, err)
	}
	for i, provider := range []string{"marshal:claude", "marshal:codex"} {
		review, err := r.Store().GetMarshalReview(ctx, o.RunID, o.TaskID, i+1)
		if err != nil || review.Value.Reviewer != provider {
			t.Fatalf("attempt %d: %+v %v", i+1, review.Value, err)
		}
	}
}

func TestRetryCheckerOwnerChoice(t *testing.T) {
	manualReviewStub(t)
	ctx, _, s, order := manualOrderFixture(t, func() bool { return true })
	run, rev, err := s.load(ctx, order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	cause := &checkerIdentityError{"claude", "Claude did not confirm which model answered."}
	if !errors.Is(s.pauseUnavailableVerifier(ctx, order.RunID, run, rev, cause), cause) {
		t.Fatal("lost refusal")
	}
	run, _, err = s.load(ctx, order.RunID)
	if err != nil || run.Pause == nil || !slices.Contains(s.ReadyCheckers(ctx, run), "codex") {
		t.Fatal(run.Pause, s.ReadyCheckers(ctx, run), err)
	}
	if err = s.ChooseRetryChecker(ctx, order.RunID, "old", "codex"); !errors.Is(err, model.ErrConflict) {
		t.Fatal(err)
	}
	if err = s.ChooseRetryChecker(ctx, order.RunID, run.Pause.NoticeID, "codex"); err != nil {
		t.Fatal(err)
	}
	run, _, err = s.load(ctx, order.RunID)
	if err != nil || s.checkerRun(ctx, run).EffectiveReviewPolicy().FinalProvider != "codex" {
		t.Fatal(run.RetryChecker, err)
	}
	pauseMarshal(&run, marshal.Pause{Code: marshal.CodeVerificationStopped})
	if run.RetryChecker != "" || s.checkerRun(ctx, run).EffectiveReviewPolicy().FinalProvider == "codex" {
		t.Fatal("selection leaked past the retry")
	}
}
