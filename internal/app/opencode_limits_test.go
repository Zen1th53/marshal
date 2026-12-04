package app

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/adapter/opencode"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
)

var openCodeErrorCases = []struct {
	name, message string
	quota         bool
}{
	{"quota", "quota exhausted; retry after 2 hours", true},
	{"auth", "401 unauthorized: sign in to check your quota", false},
	{"other", "provider unavailable", false},
}

type openCodeErrorRunner string

func (r openCodeErrorRunner) stream() string {
	return fmt.Sprintf(`{"type":"error","sessionID":"ses-test","error":{"name":"APIError","data":{"message":%q}}}`, string(r))
}

func (r openCodeErrorRunner) Run(_ context.Context, cmd adapter.Command) (adapter.ProcessResult, error) {
	switch cmd.Args[len(cmd.Args)-1] {
	case "--version":
		return adapter.ProcessResult{Stdout: []byte("1.18.16")}, nil
	case "--help":
		return adapter.ProcessResult{Stdout: []byte("run --format json --model")}, nil
	}
	return adapter.ProcessResult{Stdout: []byte(r.stream())}, nil
}

func checkOpenCodeCooling(t *testing.T, want bool) {
	t.Helper()
	if reason, cooling := providerHealth.Cooling("opencode", time.Now()); cooling != want {
		t.Fatalf("OpenCode cooling = %v (%q), want %v", cooling, reason, want)
	}
}

func TestRuntimeOpenCodeExitZeroProviderFailure(t *testing.T) {
	for _, tc := range openCodeErrorCases {
		t.Run(tc.name, func(t *testing.T) {
			providerHealth.Clear("opencode")
			t.Cleanup(func() { providerHealth.Clear("opencode") })
			r := runtimeForPlan(t)
			r.adapters = map[string]adapter.Adapter{"opencode": opencode.New("/prepared/opencode", openCodeErrorRunner(tc.message))}
			ctx := t.Context()
			agent, err := r.RegisterAgent(ctx, RegisterAgentRequest{Name: "worker", Role: model.RoleDeveloper, ModelProvider: "opencode"})
			if err != nil {
				t.Fatal(err)
			}
			task := model.Task{ID: "TASK-OPEN-ERROR", Title: "write output", Status: model.TaskReady, Risk: model.R1}
			if _, err := r.ImportTasks(ctx, []model.Task{task}); err != nil {
				t.Fatal(err)
			}
			result, err := r.Run(ctx, RunRequest{TaskID: task.ID, AgentID: agent.ID, Adapter: "opencode"})
			if assertLegacyRunFixtureRefused(t, r, task, result, err) {
				checkOpenCodeCooling(t, false)
				return
			}
			if err != nil || result.Status != "failed" || result.ExitStatus != 0 || !strings.Contains(result.providerFailure, tc.message) {
				t.Fatalf("expected an exit-zero failure with provider detail, got %+v, %v", result, err)
			}
			checkOpenCodeCooling(t, tc.quota)
		})
	}
}

func TestNativeOpenCodeExitZeroProviderFailure(t *testing.T) {
	for _, tc := range openCodeErrorCases {
		t.Run(tc.name, func(t *testing.T) {
			providerHealth.Clear("opencode")
			t.Cleanup(func() { providerHealth.Clear("opencode") })
			ctx := t.Context()
			s, _ := marshalFixture(t, 1)
			fake := s.Model.(marshalFakeModel)
			fake.draft.Tasks[0].Worker, fake.draft.Tasks[0].Mode = "opencode", marshal.Native
			s.Model = fake
			native := driver.OpenCode("/bin/sh")
			native.Args = func(driver.Request) []string {
				return []string{"-c", `printf '%s\n' "$1"; exit 0`, "opencode", openCodeErrorRunner(tc.message).stream()}
			}
			s.Drivers = map[string]driver.Driver{"opencode": native}
			startIntegrityRun(t, s, marshal.Budget{})
			dispatch, err := s.Dispatch(ctx, "run", "a", "write output")
			if err != nil {
				t.Fatal(err)
			}
			handin, err := s.CollectHandIn(ctx, "run", dispatch)
			observed, streamErr, done := dispatch.Handle.Outcome()
			if !done || observed.ExitCode != 0 || streamErr == nil || !strings.Contains(streamErr.Error(), tc.message) {
				t.Fatalf("expected exit-zero stream failure, got %+v, %v (done=%v)", observed, streamErr, done)
			}
			checkOpenCodeCooling(t, tc.quota && providerLimitFallback)
			run, _, loadErr := s.load(ctx, "run")
			if loadErr != nil {
				t.Fatal(loadErr)
			}
			switch {
			case tc.quota:
				wantCode := marshal.CodeProviderLimit
				if providerLimitFallback {
					wantCode = marshal.CodeProviderQuota
				}
				if handin.ResultCommit == "" || err == nil || run.Pause == nil || run.Pause.Code != wantCode {
					t.Fatalf("expected a hand-in and quota handling, got %+v, pause=%+v, %v", handin, run.Pause, err)
				}
			case tc.name == "auth":
				if run.Pause == nil || run.Pause.Code != marshal.CodeWorkerAuth {
					t.Fatalf("expected a sign-in pause, got %+v, %v", run.Pause, err)
				}
			default:
				if err == nil || !strings.Contains(err.Error(), tc.message) || handin.ResultCommit == "" {
					t.Fatalf("expected a hand-in with the stream failure, got %+v, %v", handin, err)
				}
			}
		})
	}
}
