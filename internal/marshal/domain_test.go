package marshal

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestStateTransitions(t *testing.T) {
	for from := range taskMoves {
		for _, to := range []TaskState{Queued, Dispatched, HandedIn, Accepted, Returned, Reassigned, Escalated, Merged, Cancelled, "invalid"} {
			err := TransitionTask(from, to)
			if (err == nil) != slices.Contains(taskMoves[from], to) {
				t.Fatalf("task %s -> %s", from, to)
			}
		}
	}
}
func TestReworkPolicy(t *testing.T) {
	for n, want := range map[int]Verdict{1: VerdictReturn, 2: VerdictReturn, 3: VerdictReassign} {
		task := Task{Worker: "a", ReturnsByAgent: map[string]int{"a": n}}
		if got := NextAfterReturn(task, 2); got != want {
			t.Fatalf("%d: %s", n, got)
		}
	}
	task := Task{Worker: "b", ReturnsByAgent: map[string]int{"a": 3, "b": 0}}
	if NextAfterReturn(task, 2) != VerdictReturn {
		t.Fatal("reassigned worker has not failed")
	}
	task.ReturnsByAgent["b"] = 1
	if NextAfterReturn(task, 2) != VerdictEscalate {
		t.Fatal("expected escalation")
	}
}
func TestFailedCheckIsValidHandIn(t *testing.T) {
	task := fixture().Tasks[0]
	h := HandIn{ResultCommit: "abc", CheckResults: []CheckResult{{Command: "go test", Criteria: []string{"one", "two"}, ResultCommit: "abc", Passed: false}}}
	if err := ValidateHandIn(task, h); err != nil {
		t.Fatal(err)
	}
	met, total, failing := CriteriaMet(task, h)
	if met != 0 || total != 2 || !slices.Equal(failing, []string{"one", "two"}) {
		t.Fatalf("met=%d total=%d failing=%v", met, total, failing)
	}
	h.CheckResults = nil
	if ValidateHandIn(task, h) == nil {
		t.Fatal("missing result must be invalid")
	}
}
func fixture() Run {
	return Run{GoalBinding: "g", ApprovalScopeDigest: "d", Tasks: []Task{{PlanTaskID: "a", Mode: Native, Files: []string{"a.go", "b.go"}, Criteria: []string{"one", "two"}, Checks: []Check{{Command: "go test", Criteria: []string{"one", "two"}}}}, {PlanTaskID: "b", Mode: Native, Files: []string{"c.go"}, Criteria: []string{"three"}, DependsOn: []string{"a"}, Checks: []Check{{Command: "go vet", Criteria: []string{"three"}}}}}}
}
func TestHandInScopeAndEvidence(t *testing.T) {
	task := fixture().Tasks[0]
	h := HandIn{ResultCommit: "abc", FilesTouched: []string{"a.go"}, CheckResults: []CheckResult{{Command: "go test", Criteria: []string{"one", "two"}, Passed: true, ResultCommit: "abc"}}}
	if ValidateHandIn(task, h) != nil {
		t.Fatal("valid hand-in")
	}
	h.FilesTouched = append(h.FilesTouched, "outside.go")
	if ValidateHandIn(task, h) == nil {
		t.Fatal("out of scope")
	}
	h.FilesTouched = nil
	h.ResultCommit = ""
	if ValidateHandIn(task, h) == nil {
		t.Fatal("missing commit")
	}
	h.ResultCommit = "abc"
	h.CheckResults = nil
	if ValidateHandIn(task, h) == nil {
		t.Fatal("missing check")
	}
}
func TestSettingsDefaultsAndEnums(t *testing.T) {
	d := DefaultSettings()
	if d.ReworkLimit != 2 || d.Validate() != nil {
		t.Fatal(d)
	}
	d.ExecutionRights = "unknown"
	if d.Validate() == nil {
		t.Fatal("rights")
	}
	d = DefaultSettings()
	d.AcceptanceMode = "unknown"
	if d.Validate() == nil {
		t.Fatal("mode")
	}
}
func TestBudgetUnknownAndCeilings(t *testing.T) {
	b := Budget{Tokens: Ceiling{10, 20}, WallTime: Ceiling{10, 20}, Money: Ceiling{10, 20}}
	task := Charge{Tokens: Amount{Known: false}, WallTime: 11 * time.Second, Money: Amount{11, true}}
	plan := Charge{Tokens: Amount{21, true}, WallTime: 21 * time.Second, Money: Amount{21, true}}
	r := CheckBudget(b, task, plan)
	if !slices.Contains(r.Unknown, "tokens") || slices.Contains(r.TaskExceeded, "tokens") || !slices.Contains(r.PlanExceeded, "tokens") || len(r.TaskExceeded) != 2 || len(r.PlanExceeded) != 3 {
		t.Fatal(r)
	}
}
func TestBudgetWallTimeBoundary(t *testing.T) {
	b := Budget{WallTime: Ceiling{Task: 10, Plan: 20}}
	task := Charge{WallTime: 10 * time.Second}
	plan := Charge{WallTime: 20 * time.Second}
	if r := CheckBudget(b, task, plan); len(r.TaskExceeded) != 0 || len(r.PlanExceeded) != 0 {
		t.Fatal(r)
	}
	task.WallTime = 11 * time.Second
	plan.WallTime = 21 * time.Second
	if r := CheckBudget(b, task, plan); !slices.Contains(r.TaskExceeded, "wall_time") || !slices.Contains(r.PlanExceeded, "wall_time") {
		t.Fatal(r)
	}
}
func TestCloseAuthorizationDigest(t *testing.T) {
	r := fixture()
	r.Repository, r.BaseCommit, r.TargetRef = "repo", "base", "refs/heads/main"
	r.CloseAuthorization = &CloseAuthorization{User: "user", ApprovalScopeDigest: "d", Repository: "repo", BaseCommit: "base", TargetRef: "refs/heads/main"}
	if !r.ValidCloseAuthorization() {
		t.Fatal("valid")
	}
	r.ApprovalScopeDigest = "new"
	if r.ValidCloseAuthorization() {
		t.Fatal("stale")
	}
	r.ApprovalScopeDigest = "d"
	r.CloseAuthorization.Voided = true
	if r.ValidCloseAuthorization() {
		t.Fatal("voided")
	}
}

func TestCloseAuthorizationRequiresExactDeliveryBinding(t *testing.T) {
	r := Run{Repository: "repo", BaseCommit: "base", TargetRef: "refs/heads/main", ApprovalScopeDigest: "scope", CloseAuthorization: &CloseAuthorization{User: "user", Repository: "repo", BaseCommit: "base", TargetRef: "refs/heads/main", ApprovalScopeDigest: "scope"}}
	if !r.ValidCloseAuthorization() {
		t.Fatal("valid delivery refused")
	}
	for _, field := range []string{"repository", "base", "target", "missing"} {
		changed := r
		switch field {
		case "repository":
			changed.Repository = "other"
		case "base":
			changed.BaseCommit = "other"
		case "target":
			changed.TargetRef = "refs/heads/other"
		case "missing":
			changed.Repository = ""
		}
		if changed.ValidCloseAuthorization() {
			t.Fatalf("%s change retained consent", field)
		}
	}
	if (Run{ApprovalScopeDigest: "scope", CloseAuthorization: &CloseAuthorization{User: "user", ApprovalScopeDigest: "scope"}}).ValidCloseAuthorization() {
		t.Fatal("unbound legacy authority accepted")
	}
}

func TestRunTaskControl(t *testing.T) {
	for _, tc := range []struct {
		runControl, taskControl, want Control
	}{
		{ControlFree, "", ControlFree},
		{ControlFree, ControlFree, ControlFree},
		{ControlFree, ControlStrict, ControlStrict},
		{"", "", ControlFree},
		{"", ControlStrict, ControlStrict},
		{ControlStrict, "", ControlStrict},
		{ControlStrict, ControlFree, ControlStrict},
		{ControlStrict, ControlStrict, ControlStrict},
	} {
		r := Run{Settings: Settings{Control: tc.runControl}}
		if got := r.TaskControl(Task{Control: tc.taskControl}); got != tc.want {
			t.Fatalf("run=%q task=%q: got %q, want %q", tc.runControl, tc.taskControl, got, tc.want)
		}
	}
}

// A per-task control the runtime does not know is never read as free.
func TestTaskControlUnknownFailsClosed(t *testing.T) {
	run := Run{Settings: Settings{Control: ControlFree}}
	if got := run.TaskControl(Task{Control: "streect"}); got != ControlStrict {
		t.Fatalf("unknown task control read as %q", got)
	}
	if got := run.TaskControl(Task{}); got != ControlFree {
		t.Fatalf("empty task control read as %q", got)
	}
	for _, c := range []Control{"", ControlFree, ControlStrict} {
		if !c.ValidTaskControl() {
			t.Fatalf("%q refused", c)
		}
	}
	for _, c := range []Control{"streect", "Strict", " free"} {
		if c.ValidTaskControl() {
			t.Fatalf("%q accepted", c)
		}
	}
}

func TestSettingsWorkModeLegacyAndValidation(t *testing.T) {
	var settings Settings
	if err := json.Unmarshal([]byte(`{"ExecutionRights":"read-only","AcceptanceMode":"marshal","UltraConcurrency":1}`), &settings); err != nil {
		t.Fatal(err)
	}
	if settings.WorkMode != WorkModeUnset || settings.EffectiveWorkMode() != WorkModeAuto || settings.Validate() != nil {
		t.Fatalf("legacy settings did not resolve to auto: %+v", settings)
	}
	if _, cap := EffectiveWorkerLimits(settings); settings.UltraConcurrency != 1 || cap != defaultGlobalWorkerCap {
		t.Fatalf("legacy concurrency = %d, effective cap = %d", settings.UltraConcurrency, cap)
	}
	settings.WorkMode = WorkModeManual
	if err := settings.Validate(); err != nil {
		t.Fatalf("manual domain value: %v", err)
	}
	settings.WorkMode = "automatic"
	if err := settings.Validate(); err == nil {
		t.Fatal("accepted an invalid work mode")
	}
}
