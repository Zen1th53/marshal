//go:build !governed && unix

package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestWebStopsManualBuildAndDeadlineKeepsPartialWork(t *testing.T) {
	for _, outcome := range []string{"stopped by owner", "timed out"} {
		t.Run(outcome, func(t *testing.T) {
			w, rt := receiptTestWorkspace(t, "manual-build-attempt")
			if outcome == "timed out" {
				t.Setenv("MARSHAL_ROLE_TURN_TIMEOUT", "3s")
			}
			setWorkModeQuietly(t, w, marshal.WorkModeManual)
			ctx, err := w.manualOwner(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			service, err := rt.MarshalWired(app.MarshalWiring{Provider: "claude", Approver: func(context.Context, string, string) (string, error) {
				return "owner", nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			service.GateState = func(context.Context, string, string) (constitution.RuntimeState, error) {
				return constitution.RuntimeState{AuthorizedActor: true, HarnessGovernance: constitution.GovernanceUnverified}, nil
			}
			service.ProjectContext = nil
			bin := filepath.Join(t.TempDir(), "claude")
			script := `#!/bin/sh
set -eu
printf 'committed\n' > result.txt
git add result.txt
git -c commit.gpgsign=false commit -qm 'Partial worker result'
printf 'uncommitted\n' >> result.txt
sleep 60 &
printf '%s\n%s\n' "$!" "$PWD" > "$0.started"
wait
`
			if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			service.Drivers["claude"] = driver.Claude(bin)
			order := app.ManualOrder{Title: "Write result.txt", Instructions: "Write result.txt", Files: []string{"result.txt"}, Check: "test -f result.txt"}
			result, err := rt.ManualOrder(ctx, service, app.CommandEnvelope{ProjectID: rt.ProjectIdentity(), SessionID: w.sessionID,
				TargetID: "GOAL-build", IdempotencyKey: "build"}, "", "RUN-build-stop", order)
			if err != nil {
				t.Fatal(err)
			}
			m := w.marshalSession()
			m.mu.Lock()
			m.service, m.runID, m.provider = service, result.RunID, "claude"
			m.mu.Unlock()
			const request = "00112233445566778899aabbccddeeff"
			action := runTestAction(t, w, mustRunCapability(t, w, "manual/build"), request, webboard.SettingPayload{})
			if got := w.webWorkCommand(action); got.Status != "started" {
				t.Fatalf("build action: %+v", got)
			}
			var pid int
			var dir string
			orderWaitFor(t, "worker and child to start", func() bool {
				data, err := os.ReadFile(bin + ".started")
				n, _ := fmt.Sscan(string(data), &pid, &dir)
				return err == nil && n == 2
			})
			a := waitManualAttempt(t, w, result.RunID, request, "")
			if a.Stage != "build" || a.Phase != "collecting worker result" || !a.Deadline.After(a.Started) {
				t.Fatalf("running build: %+v", a)
			}
			if outcome == "stopped by owner" {
				stop := runTestAction(t, w, mustRunCapability(t, w, "task/stop"), "10112233445566778899aabbccddeeff", webboard.SettingPayload{})
				if got := w.webWorkCommand(stop); got.Status != "done" {
					t.Fatalf("Stop: %+v", got)
				}
			}
			waitManualAttempt(t, w, result.RunID, request, outcome)
			orderWaitFor(t, "provider descendant to exit", func() bool {
				return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
			})
			after, err := service.Snapshot(ctx, result.RunID)
			if err != nil || after.Operation != nil || after.Pause != nil || after.Tasks[0].State != marshal.Queued {
				t.Fatalf("build not retryable: %+v, %v", after, err)
			}
			data, err := os.ReadFile(filepath.Join(dir, "result.txt"))
			if err != nil || string(data) != "committed\nuncommitted\n" {
				t.Fatalf("lost partial work: %q, %v", data, err)
			}
			mustRunCapability(t, w, "manual/build")
			committed, err := exec.CommandContext(ctx, "git", "-C", dir, "show", "HEAD:result.txt").Output()
			if err != nil || string(committed) != "committed\n" {
				t.Fatalf("lost committed work: %q, %v", committed, err)
			}
			if outcome == "stopped by owner" {
				if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf 'retry\\n' > result.txt\n"), 0o700); err != nil {
					t.Fatal(err)
				}
				const retryRequest = "20112233445566778899aabbccddeeff"
				retry := runTestAction(t, w, mustRunCapability(t, w, "manual/build"), retryRequest, webboard.SettingPayload{})
				if got := w.webWorkCommand(retry); got.Status != "started" {
					t.Fatalf("retry build: %+v", got)
				}
				waitManualAttempt(t, w, result.RunID, retryRequest, "completed")
				after, err := service.Snapshot(ctx, result.RunID)
				if err != nil || after.Tasks[0].State != marshal.HandedIn || !strings.Contains(after.Tasks[0].Branch, "/r") {
					t.Fatalf("retry did not hand in from a new branch: %+v, %v", after, err)
				}
				data, err := os.ReadFile(filepath.Join(dir, "result.txt"))
				if err != nil || string(data) != "committed\nuncommitted\n" {
					t.Fatalf("retry touched the stopped checkout: %q, %v", data, err)
				}
			}
		})
	}
}
