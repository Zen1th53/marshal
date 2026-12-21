package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/adapter/opencode"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

type openCodeErrorCase struct {
	name, message string
	delay         time.Duration
}

var openCodeErrorCases = []openCodeErrorCase{
	{"quota", "OpenCode Go usage limit reached", openCodeRetryDelay},
	{"auth", "401 unauthorized: sign in to check your quota", 0},
	{"other", "provider unavailable", 0},
}

const openCodeTestSecret = "sk-exampletestcredential1234567890"
const openCodeRetryDelay = 4*time.Hour + 123*time.Millisecond
const openCodeShortLimitMessage = "try again shortly"
const openCodeShortRetryDelay = 10 * time.Second

type openCodeErrorRunner string

func (r openCodeErrorRunner) stream() string {
	switch string(r) {
	case openCodeErrorCases[0].message:
		return fmt.Sprintf(`{"type":"error","sessionID":"ses-test","error":{"type":"provider.go-limit","message":%q,"status":429,"retryAfterMs":14400123,"response":{"body":"opaque-upstream-response"}}}`, string(r))
	case openCodeErrorCases[1].message:
		return fmt.Sprintf(`{"type":"error","sessionID":"ses-test","error":{"type":"provider.auth","message":%q,"status":401,"response":{"body":"opaque-upstream-response"}}}`, string(r)+" (token: "+openCodeTestSecret+")\nopaque-upstream-response")
	case openCodeShortLimitMessage:
		return fmt.Sprintf(`{"type":"error","sessionID":"ses-test","error":{"message":%q,"status":429,"retryAfterMs":%d}}`, string(r), openCodeShortRetryDelay.Milliseconds())
	default:
		return fmt.Sprintf(`{"type":"error","sessionID":"ses-test","error":{"name":"APIError","data":{"message":%q}}}`, string(r))
	}
}

func (r openCodeErrorRunner) Run(_ context.Context, cmd adapter.Command) (adapter.ProcessResult, error) {
	switch cmd.Args[len(cmd.Args)-1] {
	case "--version":
		return adapter.ProcessResult{Stdout: []byte("1.18.16")}, nil
	case "--help":
		return adapter.ProcessResult{Stdout: []byte("run --format json --model")}, nil
	}
	stderr := []byte("ERROR " + openCodeTestSecret + " opaque-upstream-response")
	if r == "" {
		return adapter.ProcessResult{ExitCode: 1, Stderr: stderr}, nil
	}
	return adapter.ProcessResult{Stdout: []byte(r.stream()), Stderr: stderr}, nil
}

func checkOpenCodeCooling(t *testing.T, want bool) {
	t.Helper()
	if reason, cooling := providerHealth.Cooling("opencode", time.Now()); cooling != want {
		t.Fatalf("OpenCode cooling = %v (%q), want %v", cooling, reason, want)
	}
}

func checkOpenCodeReset(t *testing.T, started time.Time, delay time.Duration) {
	t.Helper()
	until, _, ok := providerHealth.CooldownUntil("opencode")
	if !ok || until.Before(started.Add(delay)) || until.After(time.Now().Add(delay)) {
		t.Fatalf("OpenCode reset = %v, want %v after observation", until, delay)
	}
}

func checkSafeOpenCodeFailure(t *testing.T, detail string) {
	t.Helper()
	for _, leaked := range []string{"opaque-upstream-response", openCodeTestSecret} {
		if strings.Contains(detail, leaked) {
			t.Fatalf("OpenCode failure details contain %q", leaked)
		}
	}
}

func TestOpenCodeStructuredAdapterCooldown(t *testing.T) {
	providerHealth.Clear("opencode")
	t.Cleanup(func() { providerHealth.Clear("opencode") })
	ctx := t.Context()
	started := time.Now()
	a := opencode.NewWithRequiredVersion("/prepared/opencode", openCodeErrorRunner(openCodeErrorCases[0].message), "", "")
	result, err := a.Run(ctx, adapter.Request{TaskID: "task", Title: "write output", Worktree: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	p := observedTaskProvider{runtime: &Runtime{}, provider: "opencode"}
	p.noteOpenCodeLimit(result, nil)
	checkOpenCodeReset(t, started, openCodeRetryDelay)
}

func TestRuntimeOpenCodeExitZeroProviderFailure(t *testing.T) {
	cases := append(openCodeErrorCases[:len(openCodeErrorCases):len(openCodeErrorCases)], openCodeErrorCase{"no structured error", "", 0})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			providerHealth.Clear("opencode")
			t.Cleanup(func() { providerHealth.Clear("opencode") })
			r := runtimeForPlan(t)
			r.adapters = map[string]adapter.Adapter{"opencode": opencode.NewWithRequiredVersion("/prepared/opencode", openCodeErrorRunner(tc.message), "", "")}
			ctx := t.Context()
			agent, err := r.RegisterAgent(ctx, RegisterAgentRequest{Name: "worker", Role: model.RoleDeveloper, ModelProvider: "opencode"})
			if err != nil {
				t.Fatal(err)
			}
			task := model.Task{ID: "TASK-OPEN-ERROR", Title: "write output", Status: model.TaskReady, Risk: model.R1}
			if _, err := r.ImportTasks(ctx, []model.Task{task}); err != nil {
				t.Fatal(err)
			}
			started := time.Now()
			result, err := r.Run(ctx, RunRequest{TaskID: task.ID, AgentID: agent.ID, Adapter: "opencode"})
			if assertLegacyRunFixtureRefused(t, r, task, result, err) {
				checkOpenCodeCooling(t, false)
				return
			}
			wantExit, wantDetail := 0, tc.message
			if wantDetail == "" {
				wantExit, wantDetail = 1, openCodeFailureSummary
			}
			if err != nil || result.Status != "failed" || result.ExitStatus != wantExit || !strings.Contains(result.providerFailure, wantDetail) {
				t.Fatalf("expected a failure with safe provider detail, got %+v, %v", result, err)
			}
			checkSafeOpenCodeFailure(t, result.providerFailure)
			if tc.delay > 0 {
				checkOpenCodeReset(t, started, tc.delay)
			} else {
				checkOpenCodeCooling(t, false)
			}
		})
	}
}

func TestNativeOpenCodeExitZeroProviderFailure(t *testing.T) {
	for _, tc := range openCodeErrorCases {
		t.Run(tc.name, func(t *testing.T) {
			providerHealth.Clear("opencode")
			t.Cleanup(func() { providerHealth.Clear("opencode") })
			ctx := t.Context()
			started := time.Now()
			s, _ := marshalFixture(t, 1)
			var activity []string
			s.RecordActivity = func(text string) { activity = append(activity, text) }
			fake := s.Model.(marshalFakeModel)
			fake.draft.Tasks[0].Worker, fake.draft.Tasks[0].Mode = "opencode", marshal.Native
			s.Model = fake
			message := tc.message
			if tc.name == "other" {
				message += " \u202e " + runNoticeSecret
			}
			native := driver.OpenCode("/bin/sh")
			native.Args = func(req driver.Request) []string {
				if req.Brief == "continue with partial output" {
					return []string{"-c", "true"}
				}
				return []string{"-c", `printf '%s\n' partial > a.txt; printf '%s\n' "$1"`, "opencode", openCodeErrorRunner(message).stream()}
			}
			s.Drivers = map[string]driver.Driver{"opencode": native}
			startIntegrityRun(t, s, marshal.Budget{})
			dispatch, err := s.Dispatch(ctx, "run", "a", "write output")
			if err != nil {
				t.Fatal(err)
			}
			var handin marshal.HandIn
			var refilled bool
			if tc.name == "other" {
				err = s.collectBatchCommands(ctx, "run", []MarshalDispatch{dispatch}, nil, nil, true, func(ctx context.Context) ([]MarshalDispatch, error) {
					refilled = true
					stored, err := s.Store.GetMarshalHandIn(ctx, "run", "a", 1)
					handin = stored.Value
					return nil, err
				})
			} else {
				handin, err = s.CollectHandIn(ctx, "run", dispatch)
			}
			observed, streamErr, done := dispatch.Handle.Outcome()
			if !done || observed.ExitCode != 0 || streamErr == nil || !strings.Contains(streamErr.Error(), tc.message) {
				t.Fatalf("expected exit-zero stream failure, got %+v, %v (done=%v)", observed, streamErr, done)
			}
			checkSafeOpenCodeFailure(t, streamErr.Error()+"\n"+observed.Output)
			checkOpenCodeCooling(t, tc.delay > 0 && providerLimitFallback)
			if tc.delay > 0 {
				if limited, _, delay := classifyProviderLimitAt(streamErr, handin, dispatch.Handle, s.clock()); !limited || delay != tc.delay {
					t.Fatalf("OpenCode native classification = %v, %v", limited, delay)
				}
				if providerLimitFallback {
					checkOpenCodeReset(t, started, tc.delay)
				}
			}
			run, _, loadErr := s.load(ctx, "run")
			if loadErr != nil {
				t.Fatal(loadErr)
			}
			switch {
			case tc.delay > 0:
				wantCode := marshal.CodeProviderLimit
				if providerLimitFallback {
					// Since v0.9.2 (d705ce7c) a quota stop with no other
					// provider is the one provider-limit safety pause.
					wantCode = marshal.CodeSafetyProviderLimit
				}
				if handin.ResultCommit == "" || err == nil || run.Pause == nil || run.Pause.Code != wantCode {
					t.Fatalf("expected a hand-in and quota handling, got %+v, pause=%+v, %v", handin, run.Pause, err)
				}
			case tc.name == "auth":
				if run.Pause == nil || run.Pause.Code != marshal.CodeWorkerAuth {
					t.Fatalf("expected a sign-in pause, got %+v, %v", run.Pause, err)
				}
				checkSafeOpenCodeFailure(t, run.Pause.Reason+"\n"+run.Pause.Detail+"\n"+run.Tasks[0].EscalationReason+"\n"+strings.Join(activity, "\n"))
			default:
				if err != nil || !refilled || handin.ResultCommit == "" || run.Pause != nil {
					t.Fatalf("expected a returned partial hand-in and batch refill, got %+v, refilled=%v, pause=%+v, %v", handin, refilled, run.Pause, err)
				}
				history, listErr := s.Store.MarshalDecisions(ctx, "run")
				if listErr != nil {
					t.Fatal(listErr)
				}
				recorded := false
				for _, event := range history {
					if event.Type == events.EventTypeMarshalTaskReturned && strings.Contains(fmt.Sprint(event.Data["reason"]), tc.message) {
						reason := fmt.Sprint(event.Data["reason"])
						if strings.Contains(reason, runNoticeSecret) || strings.Contains(reason, "\u202e") {
							t.Fatalf("unsafe partial hand-in receipt: %q", reason)
						}
						recorded = true
					}
				}
				if !recorded {
					t.Fatalf("stream failure was not recorded on the returned event: %+v", history)
				}
				if handin.ResultCommit == handin.BaseCommit || run.Tasks[0].State != marshal.Returned || run.Tasks[0].ResultCommit != handin.ResultCommit {
					t.Fatalf("expected a returned task with its partial commit, got %+v", run.Tasks[0])
				}
				retry, err := s.Dispatch(ctx, "run", "a", "continue with partial output")
				if err != nil {
					t.Fatalf("retry refused the partial commit: %v", err)
				}
				t.Cleanup(func() { _ = retry.Driver.Cancel(retry.Handle) })
				if data, err := os.ReadFile(filepath.Join(retry.Handle.Worktree(), "a.txt")); err != nil || string(data) != "partial\n" {
					t.Fatalf("retry did not retain partial output: %q, %v", data, err)
				}
			}
		})
	}
}
