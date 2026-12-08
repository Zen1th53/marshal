//go:build linux

package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/tui"
	"github.com/Zen1th53/marshal/internal/verification"
	"github.com/Zen1th53/marshal/internal/webboard"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

type serveAcceptanceModel struct{ draft app.MarshalDraft }

func (m serveAcceptanceModel) Draft(context.Context, string) (app.MarshalDraft, error) {
	return m.draft, nil
}
func (m serveAcceptanceModel) Amend(context.Context, marshal.Run, string) (app.MarshalDraft, error) {
	return m.draft, nil
}
func (m serveAcceptanceModel) Review(context.Context, marshal.Task, marshal.HandIn, marshal.Control) (marshal.Review, error) {
	return marshal.Review{Verdict: marshal.VerdictAccept, Reviewer: "reviewer"}, nil
}

type serveAcceptanceInput struct {
	io.Reader
	once    sync.Once
	entered chan struct{}
}

func (r *serveAcceptanceInput) Read(b []byte) (int, error) {
	r.once.Do(func() { close(r.entered) })
	return r.Reader.Read(b)
}

// Exercise the actual serve composition, operator socket, terminal client and
// browser HTTP protocol. Only the model and task body are deterministic fixtures;
// the confinement proof, host admission, checks, Git merge and delivery are real.
func TestServeDetachedBoardDelivery(t *testing.T) {
	root := initProject(t)
	home, err := os.MkdirTemp("", "op-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("HOME", home)
	t.Setenv("MARSHAL_TEST_TUI_PROCESS", "1")
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	ready := make(chan *app.MarshalService, 1)
	done := make(chan error, 1)
	go func() {
		done <- app.ServeHost(ctx, root, app.HostAdapters{
			StartBoard: func(ctx context.Context, r *app.Runtime, h *app.ExecutionHost) (app.HostBoard, error) {
				s := &app.MarshalService{Store: r.Store(), ProjectID: r.Marshal().ProjectID, Repository: root, Worktrees: filepath.Join(home, "worktrees"), Reviewer: "reviewer", ModelProvider: "model"}
				task := plan.Task{ID: "write", Title: "write result", Criteria: []string{"result exists"}, Paths: []string{"result.txt"}, Mutating: true, Weight: 1}
				graph, err := plan.BuildGraph([]plan.Task{task})
				if err != nil {
					return nil, err
				}
				s.Model = serveAcceptanceModel{app.MarshalDraft{Plan: plan.ExecutionPlan{ID: "delivery-plan", ProjectID: s.CanonicalPlanProjectID(), Goal: plan.GoalBinding{GoalID: "delivery-goal", Revision: 1}, Version: 1, State: plan.StateReady, Mode: plan.ModeStandard, ConstitutionVersion: constitution.Current, Tasks: []plan.Task{task}, Checks: map[string][]string{"write": {"test -f result.txt"}}, Graph: graph}, Tasks: []marshal.Task{{PlanTaskID: "write", Worker: "worker", Mode: marshal.Governed, Files: []string{"result.txt"}, Criteria: []string{"result exists"}, Checks: []marshal.Check{{Command: "test -f result.txt", Criteria: []string{"result exists"}}}}}}}
				s.Drivers = map[string]driver.Driver{"worker": driver.Governed{Provider: "test", Run: func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
					close(started)
					select {
					case <-release:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
					cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "printf 'delivered\\n' > result.txt")
					cmd.Dir = req.Worktree
					return nil, workerlaunch.Run(cmd)
				}}}
				s.GovernedCheck = func(ctx context.Context, runID, taskID, provider, worktree, command string) marshal.CommandRecord {
					cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
					cmd.Dir = worktree
					output, err := workerlaunch.CombinedOutput(cmd)
					code := 0
					if err != nil {
						code = 1
					}
					return marshal.CommandRecord{Command: command, ExitCode: code, Output: string(output)}
				}
				s.GateState = func(context.Context, string, string) (constitution.RuntimeState, error) {
					return constitution.RuntimeState{SandboxAvailable: true, NetworkEnforced: true, AuthorizedActor: true, EvidencePresent: true, EvidenceFresh: true, HarnessGovernance: constitution.GovernanceVerified}, nil
				}
				s.CrossReview = func(_ context.Context, _ marshal.Task, hand marshal.HandIn, _ marshal.Control) (marshal.Review, string, error) {
					return marshal.Review{ArchitectureVerdict: "conforms", Verdict: marshal.VerdictAccept, Reviewer: "cross-review", FreshSession: true, SessionID: "independent-review", EvidenceRefs: []string{"result:" + hand.ResultCommit}}, "other", nil
				}
				s.VerifierProvider = func(context.Context, marshal.Run) (string, error) { return "verifier", nil }
				s.Verify = func(_ context.Context, run marshal.Run, head string) (verification.Session, verification.Binding, error) {
					binding := verification.Binding{ProjectID: s.ProjectID, GoalID: "delivery-goal", PlanID: run.PlanID, RunID: "delivery-run", GoalRevision: 1, PlanVersion: run.PlanVersion, RunVersion: 1, TreeDigest: head, EnvironmentDigest: "test"}
					now := time.Now().UTC()
					return verification.Session{ID: "verification", Version: 1, Binding: binding, RequiredChecks: map[string]verification.Status{"integration": verification.StatusPass}, CreatedAt: now, UpdatedAt: now}, binding, nil
				}
				s.IndependentVerify = func(_ context.Context, run marshal.Run, head string, session verification.Session) (marshal.VerifierEvidence, error) {
					input, _ := json.Marshal(struct {
						Stage, Head, Goal string
						Tasks             []marshal.Task
						Session           verification.Session
					}{"pre_delivery", head, run.GoalBinding, run.Tasks, session})
					sum := sha256.Sum256(input)
					return marshal.VerifierEvidence{SessionID: "fresh-verifier", FreshSession: true, Reviewer: "verifier", Provider: "verifier", Commit: head, Verdict: "pass", InputDigest: "sha256:" + hex.EncodeToString(sum[:])}, nil
				}
				settings, err := s.Store.GetMarshalSettings(ctx, s.ProjectID)
				if err != nil {
					return nil, err
				}
				settings.Value.AcceptanceMode = marshal.AcceptMarshalThenUser
				if _, err := s.Store.SetMarshalSettings(ctx, s.ProjectID, settings.Value, settings.Revision); err != nil {
					return nil, err
				}
				if err := h.BindMarshal("delivery-run", s); err != nil {
					return nil, err
				}
				board, err := tui.StartHostBoard(ctx, r, h)
				if err == nil {
					ready <- s
				}
				return board, err
			},
			ServeRuntime: func(ctx context.Context, r *app.Runtime, path string) error { return api.NewServer(r).Serve(ctx, path) },
			ServeOperator: func(ctx context.Context, r *app.Runtime, h *app.ExecutionHost, c *workerlaunch.Credential, b app.HostBoard, path string) error {
				if !c.MutationsEnabled() {
					return fmt.Errorf("socket proof failed: %s", c.ExclusionReason())
				}
				return api.NewConfinedOperatorServer(r, h, c).WithBoardLinks(b.Link, b.LinkReused).Serve(ctx, path)
			},
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("serve shutdown timed out")
		}
	})
	var service *app.MarshalService
	select {
	case service = <-ready:
	case err := <-done:
		done <- err
		t.Fatalf("serve startup: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	layout, err := project.Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	client, err := api.NewOperatorClient(layout.RuntimeDir)
	if err != nil {
		t.Fatal(err)
	}
	defer client.HTTP().CloseIdleConnections()
	terminalProjectID := ""
	for {
		if version, err := client.OperatorVersion(ctx); err == nil {
			terminalProjectID = version.ProjectID
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	submit := func(op string, rev int64, approval control.MarshalApprove) {
		t.Helper()
		_, err := client.OperatorSubmit(ctx, api.OperatorCommand{RequestID: op, IdempotencyKey: op, ProjectID: terminalProjectID, TargetID: "delivery-run", Operation: op, ExpectedRevision: rev, Plan: control.MarshalPlan{Goal: "write result"}, PlanApproval: approval})
		if err != nil {
			t.Fatal(err)
		}
	}
	await := func(state marshal.RunState) control.MarshalExecutionState {
		t.Helper()
		for {
			snapshot, err := client.OperatorMarshalExecution(ctx, "delivery-run")
			if err == nil && !snapshot.Running {
				if snapshot.Error != "" {
					t.Fatalf("host execution: %+v", snapshot)
				}
				if snapshot.Run.State == state {
					return snapshot
				}
			}
			select {
			case <-ctx.Done():
				t.Fatalf("waiting for %s: %v", state, ctx.Err())
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	terminalRuntime, err := openWorkspaceRuntime(ctx, root, []string{"--serve-host"})
	if err != nil {
		t.Fatal(err)
	}
	if terminalRuntime.IsLifecycleOwner() {
		t.Fatal("terminal acquired ownership")
	}
	input, write := io.Pipe()
	defer input.Close()
	defer write.Close()
	reader := &serveAcceptanceInput{Reader: input, entered: make(chan struct{})}
	terminalDone := make(chan error, 1)
	go func() {
		terminalDone <- (&command{root: root, stdin: reader, stdout: io.Discard, stderr: io.Discard}).runWorkspace(ctx, terminalRuntime, []string{"--execution-host"})
	}()
	select {
	case <-reader.entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	submit("marshal/plan", 0, control.MarshalApprove{})
	await(marshal.Drafting)
	approval, err := service.PlanApprovalSnapshot(ctx, "delivery-run")
	if err != nil {
		t.Fatal(err)
	}
	submit("marshal/approve", 0, control.MarshalApprove{Reviewed: approval})
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := io.WriteString(write, "/quit\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-terminalDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	terminalRuntime.Close()
	releaseOnce.Do(func() { close(release) })
	await(marshal.Verifying)
	link, err := client.OperatorBoardLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + u.Host
	browser := &http.Client{Timeout: 15 * time.Second}
	defer browser.CloseIdleConnections()
	request := func(method, path, token string, body any, out any) {
		t.Helper()
		var data []byte
		if body != nil {
			data, _ = json.Marshal(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", base)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		response, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		raw, _ := io.ReadAll(response.Body)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, response.StatusCode, raw)
		}
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var session struct{ Session string }
	request("POST", "/api/session", u.Query().Get("t"), nil, &session)
	var frame webboard.Frame
	var capability webboard.SettingCapability
	for capability.Token == "" {
		request("GET", "/api/board", session.Session, nil, &frame)
		if frame.SettingsActions != nil {
			for _, c := range frame.SettingsActions.Capabilities {
				if c.Op == "run/close" {
					capability = c
					break
				}
			}
		}
		if capability.Token == "" {
			select {
			case <-ctx.Done():
				t.Fatalf("delivery control unavailable: %+v", frame)
			case <-time.After(30 * time.Millisecond):
			}
		}
	}
	command := webboard.Command{RequestID: "a0112233445566778899aabbccddeeff", ProjectID: frame.SettingsActions.ProjectID, Target: capability.Target, Op: capability.Op, RunID: capability.RunID, Revision: capability.Revision, AttemptID: capability.AttemptID, Preview: true}
	var preview struct {
		Confirmation webboard.Confirmation `json:"confirmation"`
	}
	request("POST", "/api/act", session.Session, struct {
		webboard.Command
		Action string `json:"action"`
		Token  string `json:"token"`
	}{command, "cmd", capability.Token}, &preview)
	if preview.Confirmation.Nonce == "" {
		t.Fatal("delivery did not require confirmation")
	}
	request("GET", "/api/board", session.Session, nil, &frame)
	for _, c := range frame.SettingsActions.Capabilities {
		if c.Op == "run/close" {
			capability = c
		}
	}
	command.Preview = false
	command.Confirmation = &preview.Confirmation
	var result struct {
		Status string `json:"status"`
		Text   string `json:"text"`
	}
	request("POST", "/api/act", session.Session, struct {
		webboard.Command
		Action string `json:"action"`
		Token  string `json:"token"`
	}{command, "cmd", capability.Token}, &result)
	if result.Status != "done" && result.Status != "applied" {
		t.Fatalf("Board decision: %+v", result)
	}
	final := await(marshal.Closed)
	if len(final.Run.Tasks) != 1 || final.Run.Tasks[0].State != marshal.Merged {
		t.Fatalf("unmerged final run: %+v", final)
	}
	data, err := os.ReadFile(filepath.Join(root, "result.txt"))
	if err != nil || string(data) != "delivered\n" {
		t.Fatalf("target merge: %q %v", data, err)
	}
	reattached, err := openWorkspaceRuntime(ctx, root, []string{"--serve-host"})
	if err != nil {
		t.Fatal(err)
	}
	defer reattached.Close()
	var output bytes.Buffer
	terminal := commandForServeAcceptance(root, &output)
	if err := terminal.runWorkspace(ctx, reattached, []string{"--execution-host"}); err != nil {
		t.Fatal(err)
	}
	stored, err := reattached.Store().GetMarshalRun(ctx, service.ProjectID, "delivery-run")
	if err != nil || stored.Value.State != marshal.Closed {
		t.Fatalf("reattached final state: %+v %v", stored, err)
	}
	if !strings.Contains(strings.ToLower(output.String()), "closed") {
		t.Fatalf("terminal did not show final state: %s", output.String())
	}
}
func commandForServeAcceptance(root string, out io.Writer) *command {
	return &command{root: root, stdin: strings.NewReader("/marshal status\n/quit\n"), stdout: out, stderr: out}
}
