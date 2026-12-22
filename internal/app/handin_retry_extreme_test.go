//go:build !governed

package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

func TestManualHandInRecordingRetry(t *testing.T) {
	t.Cleanup(driver.SetIndexLockTimingForTest(2*time.Millisecond, 30*time.Millisecond, 20*time.Millisecond))
	for _, route := range []string{"retry", "resume", "build", "stale lock", "fresh empty lock"} {
		t.Run(route, func(t *testing.T) {
			wantPause := route != "stale lock" && route != "fresh empty lock"
			ctx, r, s := manualTasksFixture(t)
			const runID, taskID = "two", "a"
			before, err := s.Snapshot(ctx, runID)
			if err != nil {
				t.Fatal(err)
			}
			worker := before.Tasks[taskIndex(before, taskID)].Worker
			d := s.Drivers[worker].(manualTestWorker)
			runWorker := d.Run
			var lock string
			launches := 0
			d.Run = func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
				launches++
				reported, err := runWorker(ctx, req)
				if err != nil {
					return nil, err
				}
				lock, err = gitMarshal(ctx, req.Worktree, "rev-parse", "--path-format=absolute", "--git-path", "index.lock")
				if err != nil {
					return nil, err
				}
				var content []byte
				if wantPause {
					content = []byte("index in progress")
				}
				if err := os.WriteFile(lock, content, 0o600); err != nil {
					return nil, err
				}
				if wantPause {
					// What the worker printed is on disk when recording fails.
					code, saved := 0, req
					saved.Task.Worker = "codex"
					if err := writeGovernedOutput(saved, time.Now(), governedOutput{exitCode: &code, stdout: `{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"synthetic reply"}}` + "\n" + `{"type":"turn.completed"}` + "\n"}); err != nil {
						return nil, err
					}
				}
				if route == "stale lock" {
					old := time.Now().Add(-time.Minute)
					return reported, os.Chtimes(lock, old, old)
				}
				return reported, nil
			}
			s.Drivers[worker] = d
			reply, err := manualStageAt(t, ctx, r, s, runID, "build", taskID)
			if !wantPause {
				if err != nil || !strings.Contains(reply, "Build finished") {
					t.Fatalf("build with %s = %q, %v", route, reply, err)
				}
				if _, err := os.Stat(lock); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("expected %s to be removed, stat error = %v", route, err)
				}
			} else {
				if !errors.Is(err, execution.ErrHandInNotRecorded) {
					t.Fatalf("build with non-empty lock = %q, %v", reply, err)
				}
				buildErr := err
				paused, err := s.Snapshot(ctx, runID)
				if err != nil || !manualHandInRetryTask(paused, taskID) {
					t.Fatalf("expected recording pause, got %v, %v", paused.Pause, err)
				}
				// The reply names the cause the pause card names, not only
				// "could not record its hand-in".
				if cause := paused.Tasks[taskIndex(paused, taskID)].EscalationReason; cause == "" || !strings.Contains(buildErr.Error(), strings.Join(strings.Fields(cause), " ")) {
					t.Fatalf("build reply %q does not name the cause %q", buildErr, cause)
				}
				if err := os.Remove(lock); err != nil {
					t.Fatal(err)
				}
				switch route {
				case "retry":
					row, err := s.Store.GetMarshalRun(ctx, s.ProjectID, runID)
					if err != nil {
						t.Fatal(err)
					}
					envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: runID, TargetID: taskID, ExpectedVersion: row.Revision, IdempotencyKey: "retry-recording"}
					receipt, err := s.CommandRun(ctx, envelope, RunCommandInput{Operation: "retry", TaskID: taskID})
					if err != nil || receipt.State != "applied" {
						t.Fatalf("retry receipt = %s (%s), %v", receipt.State, receipt.Detail, err)
					}
				case "resume":
					_, err = s.Resume(ctx, runID)
				case "build":
					_, err = manualStageAt(t, ctx, r, s, runID, "build", taskID)
				}
				if err != nil {
					t.Fatalf("recording retry: %v", err)
				}
			}
			after, err := s.Snapshot(ctx, runID)
			if err != nil {
				t.Fatal(err)
			}
			task := after.Tasks[taskIndex(after, taskID)]
			if launches != 1 || after.Pause != nil || after.State != marshal.Reviewing || task.State != marshal.HandedIn {
				t.Fatalf("launches=%d, run=%s, pause=%+v, task=%s", launches, after.State, after.Pause, task.State)
			}
			h, err := s.Store.GetMarshalHandIn(ctx, runID, taskID, TaskAttempt(task))
			if err != nil || h.Value.ResultCommit != task.ResultCommit || !strings.Contains(h.Value.Diff, "+done") {
				t.Fatalf("expected the original edits to be recorded, got %+v, %v", h.Value, err)
			}
			if wantPause && (len(h.Value.Claims) != 1 || h.Value.Claims[0] != "synthetic reply") {
				t.Fatalf("the worker's saved words are missing: %+v", h.Value.Claims)
			}
		})
	}
}

func TestWorkerBriefForbidsGitWrites(t *testing.T) {
	brief := MarshalTaskBrief(marshal.Task{PlanTaskID: "a"}, BriefContext{})
	for _, phrase := range []string{"Do not run Git commands that write", "git add", "git commit", "git stash", "git checkout", "git reset", "Marshal records your work"} {
		if !strings.Contains(brief, phrase) {
			t.Errorf("worker brief lacks %q", phrase)
		}
	}
}
