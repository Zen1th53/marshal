//go:build linux

package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/statepath"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/goalintake"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/projectid"
)

// The Process 05 entry point must be reachable through the shipped terminal
// binary and refuse execution until a canonical approved plan exists.
func TestPTYMarshalUsePlanRequiresApprovedPlan(t *testing.T) {
	s := startCommandTUI(t, 40, 160)
	s.sendLine("/marshal use-plan")
	s.mustSee("There is no approved plan to run yet.")
}

func TestPTYMarshalUsePlanReachesProcess05Approval(t *testing.T) {
	startApprovedProcess05PTY(t, "gpt-6.2-sol", "claude", true)
}

func startApprovedProcess05PTY(t *testing.T, modelName, reviewer string, fakeProviders bool) *ptySession {
	isolateRequiredFixtureProviders(t)
	t.Helper()
	bin := buildMarshalBinary(t)
	project := initProject(t, bin)
	ctx := context.Background()
	runtime, err := app.Open(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	binding, found := projectid.LoadBinding(filepath.Join(project, projectid.StateDirName))
	if !found {
		t.Fatal("initialized project has no durable identity")
	}
	projectID := binding.ID
	var binaryVersion string
	if fakeProviders {
		// The PTY binary carries a VCS stamp. Profiles from the test
		// process ("dev") would require a fresh sign-in probe.
		cmd := exec.Command(bin, "version")
		cmd.Dir = project
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Sscanf(string(out), "Marshal %s", &binaryVersion); err != nil {
			t.Fatalf("read binary version: %v (%q)", err, out)
		}
		dir := t.TempDir()
		for _, provider := range []string{"codex", reviewer} {
			if err := os.WriteFile(filepath.Join(dir, provider), []byte(roleCLI("1.0.0")+"exit 127\n"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
		reviewerProfile := checkedRoleProfile(reviewer, "1.0.0")
		reviewerProfile.MarshalVersion = binaryVersion
		if err := runtime.Store().SaveHarnessProfile(ctx, reviewerProfile); err != nil {
			t.Fatal(err)
		}
	}
	versionOutput, err := exec.Command("codex", "--version").Output()
	if err != nil {
		t.Skipf("Codex CLI unavailable: %v", err)
	}
	version := strings.TrimSpace(strings.SplitN(string(versionOutput), "\n", 2)[0])
	profile := model.HarnessProfile{Harness: "codex", InstalledVersion: version, SupportedModels: []string{modelName}, DefaultModel: modelName, ProbeEvidenceID: "pty-process05-probe", ProbedAt: time.Now().UTC()}
	if fakeProviders {
		profile.MarshalVersion = binaryVersion
		profile.ExpiresAt = time.Now().Add(time.Hour)
	}
	if err := runtime.Store().SaveHarnessProfile(ctx, profile); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.RegisterAgent(ctx, app.RegisterAgentRequest{Name: "pty governed codex", Role: model.RoleDeveloper, ModelProvider: "codex"}); err != nil {
		t.Fatal(err)
	}
	goal := model.GoalContract{ID: "GOAL-pty-process05", SessionID: "SESSION-pty-process05", ProjectID: string(projectID), Revision: 1,
		OriginalRequest: "Fix README.md", Confirmation: model.ConfirmationApproved, ConstitutionVersion: constitution.Current.String(),
		DesiredOutcome: "README.md contains fixed", ExpectedArtifact: "README.md", SuccessCriteria: []string{"README.md contains fixed"},
		Risk: model.R1, AuthoritySource: "operator"}
	if err := runtime.Store().SaveGoalContract(ctx, goal, 0); err != nil {
		t.Fatal(err)
	}
	capacity := goalintake.UnknownCapacity("codex", true)
	p, err := runtime.Plans().Create(ctx, app.CreatePlanRequest{SessionID: goal.SessionID, ProjectID: projectID,
		Tasks:             []plan.Task{{ID: "fix", Title: "Replace README.md contents with exactly fixed followed by a newline. Do not modify other files.", Mutating: true, Weight: 1, Paths: []string{"README.md"}, Criteria: goal.SuccessCriteria}},
		Candidates:        []goalintake.Candidate{{Provider: "codex", Model: modelName, Capacity: capacity, Governance: constitution.GovernanceVerified}},
		HarnessCandidates: []plan.HarnessCandidate{{Profile: profile, InstalledVersion: version, Provider: "codex", Capacity: capacity}},
	})
	if err != nil {
		t.Fatal(err)
	}
	p.Checks = map[string][]string{"fix": {"printf 'fixed\\n' | cmp - README.md"}}
	if err := runtime.Store().SavePlan(ctx, p, p.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.Plans().Approve(ctx, projectID); err != nil {
		t.Fatal(err)
	}
	if err := runtime.Close(); err != nil {
		t.Fatal(err)
	}

	s := startFrozenTUIInProject(t, 40, 160, bin, project, "tui")
	s.sendLine("/marshal model " + reviewer)
	s.mustSee("The Marshal is now " + marshalDisplayName(reviewer) + ".")
	s.sendLine("/marshal use-plan")
	if requiredLegacyFixtureRefusal && os.Getenv("MARSHAL_REAL_MODEL") != "1" {
		// The Board says the run stopped in plain words; the refusal code
		// goes to the TUI error log, written before the stop is shown.
		s.mustSee("The run stopped unexpectedly.")
		if logData, e := os.ReadFile(statepath.Path(project, "logs", "tui-errors.log")); e != nil || !strings.Contains(string(logData), "REQUIRED_CONTEXT_REVIEW_PENDING") {
			t.Fatalf("stop cause not logged: %v %q", e, logData)
		}
		state, e := readProcess05PTYState(project)
		if e != nil {
			t.Fatal(e)
		}
		if state.ApprovalID != "" || state.WorktreePath != "" || state.NativeTurn {
			t.Fatalf("unreviewed plan acquired execution effects: %+v", state)
		}
		return s
	}
	if editionExtreme {
		// Extreme records a durable orchestration pause instead of reporting
		// the canonical task approval as an execution error. A pending resume
		// exposes its exact recovery reason and must preserve the same approval.
		s.mustSee("awaiting_user")
		before, err := readProcess05PTYState(project)
		if err != nil || before.State != "NEEDS_APPROVAL" || before.TaskState != "NEEDS_APPROVAL" || before.ApprovalID == "" {
			t.Fatalf("private durable approval pause missing: %+v %v", before, err)
		}
		s.sendLine("/marshal resume")
		if !s.waitFor("process 05: approval "+before.ApprovalID+" required", 15*time.Second) {
			t.Fatalf("pending private resume did not show its exact approval: %s", tail(s.output(), 3000))
		}
		after, err := readProcess05PTYState(project)
		if err != nil || after.State != before.State || after.TaskState != before.TaskState || after.ApprovalID != before.ApprovalID {
			t.Fatalf("pending private resume changed canonical approval: before=%+v after=%+v %v", before, after, err)
		}
	}
	// The pause is read from the durable run, not from the screen: the
	// Board repaints over transient lines, and the approval ID it needs is
	// the one the store holds.
	paused := waitProcess05PTYApproval(t, s, project, ptyWait(15*time.Second))
	if !s.waitFor("process 05: approval", ptyWait(15*time.Second)) {
		t.Fatalf("Process 05 approval pause was not shown on the terminal: %s", tail(s.output(), 3000))
	}
	if match := regexp.MustCompile(`process 05: approval ([A-Za-z0-9-]+) required`).FindStringSubmatch(s.output()); len(match) != 2 || match[1] != paused.ApprovalID {
		t.Fatalf("terminal shows a different approval than the store's %q: %s", paused.ApprovalID, tail(s.output(), 3000))
	}
	const approved = "Task approved. Choose Ctrl+K Continue or use the Web Continue button."
	approvedCount := strings.Count(s.output(), approved)
	// An approve-task typed while use-plan (or resume) is still finishing
	// its refresh now queues behind it instead of being dropped.
	s.sendLine("/marshal approve-task " + paused.ApprovalID)
	// The approval is acknowledged durably first: deciding it moves the task
	// out of NEEDS_APPROVAL in the run file.
	waitProcess05PTYApprovalDecided(t, s, project, paused.ApprovalID, ptyWait(15*time.Second))
	if !s.waitForCount(approved, approvedCount+1, ptyWait(15*time.Second)) {
		t.Fatalf("task approval was not acknowledged: %s", tail(s.output(), 3000))
	}
	return s
}

// waitProcess05PTYApprovalDecided polls the durable run until the approval
// approvalID no longer holds the task.
func waitProcess05PTYApprovalDecided(t *testing.T, s *ptySession, project, approvalID string, wait time.Duration) {
	t.Helper()
	deadline := time.Now().Add(wait)
	var last process05PTYState
	var lastErr error
	for time.Now().Before(deadline) {
		last, lastErr = readProcess05PTYState(project)
		if lastErr == nil && (last.TaskState != "NEEDS_APPROVAL" || last.ApprovalID != approvalID) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("task approval was not acknowledged: state=%+v err=%v\n%s", last, lastErr, tail(s.output(), 3000))
}

// waitProcess05PTYApproval polls the durable Process 05 run until its task
// waits for an approval, and returns that state.
func waitProcess05PTYApproval(t *testing.T, s *ptySession, project string, wait time.Duration) process05PTYState {
	t.Helper()
	deadline := time.Now().Add(wait)
	var last process05PTYState
	var lastErr error
	for time.Now().Before(deadline) {
		last, lastErr = readProcess05PTYState(project)
		if lastErr == nil && last.TaskState == "NEEDS_APPROVAL" && last.ApprovalID != "" {
			return last
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("Process 05 did not reach its durable approval pause: state=%+v err=%v\n%s", last, lastErr, tail(s.output(), 3000))
	return last
}

func TestPTYMarshalLiveProviderCompletesAfterApproval(t *testing.T) {
	if os.Getenv("MARSHAL_REAL_MODEL") != "1" {
		t.Skip("set MARSHAL_REAL_MODEL=1 to run Codex worker and Antigravity reviewer")
	}
	s := startApprovedProcess05PTY(t, "gpt-6-sol", "agy", false)
	s.sendLine("/marshal resume")
	deadline := time.Now().Add(4 * time.Minute)
	approvals := 0
	lastApproval := ""
	lastState := ""
	lastProgress := time.Now()
	for time.Now().Before(deadline) {
		state, err := readProcess05PTYState(s.cmd.Dir)
		if err != nil {
			t.Fatal(err)
		}
		if marker := state.State + "/" + state.TaskState + "/" + state.ApprovalID; marker != lastState {
			lastState, lastProgress = marker, time.Now()
		}
		if state.TaskState == "COMPLETED_PENDING_VERIFY" {
			break
		}
		if state.TaskState == "FAILED" || state.State == "FAILED" || state.TaskState == "BLOCKED" || state.State == "BLOCKED" {
			t.Fatalf("live worker failed: %s", state.Reason)
		}
		if state.TaskState == "NEEDS_APPROVAL" && state.ApprovalID != "" && state.ApprovalID != lastApproval {
			approvals++
			if approvals > 30 {
				t.Fatalf("live provider repeated approvals: %+v", state)
			}
			if !state.NativeTurn {
				t.Fatalf("unexpected non-native approval after initial approval: %+v", state)
			}
			s.sendLine("/marshal approve-task " + state.ApprovalID)
			approvalDeadline := time.Now().Add(25 * time.Second)
			for time.Now().Before(approvalDeadline) {
				updated, err := readProcess05PTYState(s.cmd.Dir)
				if err != nil {
					t.Fatal(err)
				}
				if updated.ApprovalID != state.ApprovalID || updated.TaskState != "NEEDS_APPROVAL" {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if updated, err := readProcess05PTYState(s.cmd.Dir); err != nil {
				t.Fatal(err)
			} else if updated.ApprovalID == state.ApprovalID && updated.TaskState == "NEEDS_APPROVAL" {
				t.Fatalf("native approval was not consumed; state=%+v: %s", updated, tail(s.output(), 4000))
			}
			lastApproval = state.ApprovalID
			continue
		}
		if time.Since(lastProgress) > 2*time.Minute {
			t.Fatalf("live task made no durable progress for two minutes: %+v %s", state, tail(s.output(), 4000))
		}
		time.Sleep(250 * time.Millisecond)
	}
	state, err := readProcess05PTYState(s.cmd.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if state.TaskState != "COMPLETED_PENDING_VERIFY" {
		t.Fatalf("live provider did not complete: %+v %s", state, tail(s.output(), 1200))
	}
	// The fixture starts with "conformance\n"; require the intended edit itself,
	// not merely a successful provider turn or a substring match.
	result, err := os.ReadFile(filepath.Join(state.WorktreePath, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(result) != "fixed\n" {
		t.Fatalf("unexpected README.md in result worktree: %q", result)
	}
	s.sendLine("/marshal resume")
	if !s.waitFor("verified · /marshal close", 90*time.Second) {
		t.Fatalf("completed live task was not verified: %+v %s", state, tail(s.output(), 10000))
	}
}

type process05PTYState struct {
	State        string
	TaskState    string
	ApprovalID   string
	Reason       string
	NativeTurn   bool
	WorktreePath string
}

func readProcess05PTYState(project string) (process05PTYState, error) {
	paths, err := filepath.Glob(filepath.Join(project, statepath.DirName, "execution", "runs", "*.json"))
	if err != nil {
		return process05PTYState{}, err
	}
	if len(paths) == 0 {
		return process05PTYState{}, nil
	}
	if len(paths) != 1 {
		return process05PTYState{}, fmt.Errorf("expected one Process 05 run, found %d", len(paths))
	}
	data, err := os.ReadFile(paths[0])
	if err != nil {
		return process05PTYState{}, err
	}
	var run struct {
		State string `json:"state"`
		Tasks map[string]struct {
			State        string          `json:"state"`
			ApprovalID   string          `json:"approval_id"`
			Reason       string          `json:"last_failure_reason"`
			NativeTurn   json.RawMessage `json:"native_turn"`
			WorktreePath string          `json:"worktree_path"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(data, &run); err != nil {
		return process05PTYState{}, err
	}
	task, ok := run.Tasks["fix"]
	if !ok {
		return process05PTYState{}, fmt.Errorf("Process 05 run has no fix task: %s", paths[0])
	}
	return process05PTYState{State: run.State, TaskState: task.State, ApprovalID: task.ApprovalID, Reason: task.Reason, NativeTurn: len(task.NativeTurn) > 0 && string(task.NativeTurn) != "null", WorktreePath: task.WorktreePath}, nil
}
