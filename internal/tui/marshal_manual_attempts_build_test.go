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
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// Launch the real worker without a relay, then run the same Wait the tmux
// workspace uses once it has a hosted pane.
type manualBuildWithTmuxWait struct {
	driver.Driver
	workspace *Workspace
}

func (d manualBuildWithTmuxWait) Wait(ctx context.Context, h *driver.Handle) (marshal.HandIn, error) {
	return (&tmuxTaskDriver{inner: d.Driver, w: d.workspace}).Wait(ctx, h)
}

func TestWebStopsManualBuildAndDeadlineKeepsPartialWork(t *testing.T) {
	for _, scenario := range []string{"stopped by owner", "terminal stop", "timed out"} {
		t.Run(scenario, func(t *testing.T) {
			outcome := scenario
			terminalStop := scenario == "terminal stop"
			if terminalStop {
				outcome = "stopped by owner"
			}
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
			stubRoleModels(t, w, "claude")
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
			if terminalStop {
				fakeTmux := filepath.Join(t.TempDir(), "tmux")
				if err := os.WriteFile(fakeTmux, []byte("#!/bin/sh\nprintf 'worker output\\n'\n"), 0o700); err != nil {
					t.Fatal(err)
				}
				tmux.SetBinaryPath(fakeTmux)
				defer tmux.ResetBinaryPath()
				w.tmuxSession = tmux.SessionName(rt.ProjectRoot())
				wrapped := manualBuildWithTmuxWait{service.Drivers["claude"], w}
				service.Drivers["claude"] = wrapped
				id := "task-" + result.RunID + "-" + result.TaskID
				// A worker's launch records its pinned supervisor; the owner's
				// /stop ends the worker through that record.
				supervisor := exec.Command("sleep", "60")
				if err := processgroup.Wrap(supervisor); err != nil {
					t.Fatal(err)
				}
				if err := supervisor.Start(); err != nil {
					t.Fatal(err)
				}
				supervisorDone := make(chan struct{})
				go func() { _ = supervisor.Wait(); close(supervisorDone) }()
				t.Cleanup(func() { _ = supervisor.Process.Kill(); <-supervisorDone })
				ref, err := processgroup.Identify(supervisor)
				if err != nil {
					t.Fatal(err)
				}
				w.tmuxActiveWins[id] = &activeTmuxAgent{id: id, role: "task", paneID: "%7", state: "working", runID: result.RunID, taskID: result.TaskID, provider: "claude", supervisor: ref}
				if err := app.SaveWorkerAttempt(rt.ProjectRoot(), app.NativeAgentRecord{AttemptID: "ATTEMPT-synthetic", Role: "task", TaskID: result.TaskID, RunID: result.RunID, Supervisor: ref}); err != nil {
					t.Fatal(err)
				}
				run, err := service.Snapshot(ctx, result.RunID)
				if err != nil {
					t.Fatal(err)
				}
				w.marshalPublish(m, result.RunID, newMarshalPanel(result.RunID, "claude", run, ""))
			}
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
			// The worker script writes its marker before the run notes that it
			// is collecting the result, so the phase is awaited, not sampled.
			for deadline := time.Now().Add(10 * time.Second); a.Phase != "collecting worker result" && time.Now().Before(deadline); {
				time.Sleep(10 * time.Millisecond)
				a = waitManualAttempt(t, w, result.RunID, request, "")
			}
			if a.Stage != "build" || a.Phase != "collecting worker result" || !a.Deadline.After(a.Started) {
				t.Fatalf("running build: %+v", a)
			}
			if terminalStop {
				if !w.stopManualAttemptKey(runeKey('X')) || !w.stopAsk.Load() {
					t.Fatal("first Shift+X must ask")
				}
				if !w.stopManualAttemptKey(runeKey('X')) {
					t.Fatal("Shift+X did not find the running build")
				}
			} else if outcome == "stopped by owner" {
				// Since v0.9.2 ("One Stop, one Continue") the Web Board's
				// Stop is the toolbar's run/stop, bound to this Board.
				stop := runTestAction(t, w, mustRunCapability(t, w, "run/stop"), "10112233445566778899aabbccddeeff", webboard.SettingPayload{})
				if got := w.webWorkCommand(stop); got.Status != "done" {
					t.Fatalf("Stop: %+v", got)
				}
				if r := runReceipt(t, w, stop); r.Status != "applied" {
					t.Fatalf("Stop receipt: %+v", r)
				}
			}
			waitManualAttempt(t, w, result.RunID, request, outcome)
			if terminalStop {
				i := action.Command
				orderWaitFor(t, "plain stop receipt", func() bool {
					receipt, err := rt.Store().WebReceipt(ctx, i.ProjectID, i.Owner, i.RequestID, i.Digest)
					return err == nil && receipt.Status == "applied" && receipt.Result == "Manual build stopped."
				})
				for _, note := range w.noteList() {
					if note.Err || strings.Contains(note.Text, "context canceled") {
						t.Fatalf("owner stop left an error in Activity: %+v", note)
					}
				}
				if data, err := os.ReadFile(statepath.Path(rt.ProjectRoot(), tuiErrorLog...)); !os.IsNotExist(err) {
					t.Fatalf("owner stop wrote an error log: %s (%v)", data, err)
				}
			}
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
