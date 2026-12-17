package app

import (
	"context"
	"errors"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/statepath"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/worktree"
)

// A task that depends on another builds on its merged work, so its worker
// must find that work in the worktree it is given.
func TestMarshalDependentTaskStartsFromIntegrationHead(t *testing.T) {
	ctx := context.Background()
	s, repo := marshalFixture(t, 2)
	s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		if req.Task.PlanTaskID == "b" {
			if _, err := os.Stat(filepath.Join(req.Worktree, "a.txt")); err != nil {
				return nil, errors.New("dependency's work is missing from the worktree")
			}
		}
		return nil, os.WriteFile(filepath.Join(req.Worktree, req.Task.PlanTaskID+".txt"), []byte("done\n"), 0600)
	}}
	if _, err := s.StartPlanning(ctx, "run", "write files", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		d, err := s.Dispatch(ctx, "run", id, "write")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.CollectHandIn(ctx, "run", d); err != nil {
			t.Fatalf("hand-in %s: %v", id, err)
		}
		if id == "b" {
			run, _, err := s.load(ctx, "run")
			if head := marshalGit(t, repo, "rev-parse", "refs/heads/"+statepath.RefName+"/run/integration"); err != nil || run.Tasks[1].BaseCommit != head {
				t.Fatalf("b's base = %s, want integration head %s (%v)", run.Tasks[1].BaseCommit, head, err)
			}
		}
		if v, err := s.Review(ctx, "run", id, knownCharge()); err != nil || v != marshal.VerdictAccept {
			t.Fatalf("review %s: %s %v", id, v, err)
		}
		if err := s.Merge(ctx, "run", id); err != nil {
			t.Fatal(err)
		}
	}
}

// A reassigned worker starts from the task's base, not from the work the
// previous worker had returned twice; that work stays reachable as evidence.
func TestMarshalReassignedWorkerStartsFresh(t *testing.T) {
	ctx := context.Background()
	s, repo := marshalFixture(t, 1)
	s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		return nil, os.WriteFile(filepath.Join(req.Worktree, "a.txt"), []byte("rejected\n"), 0600)
	}}
	if _, err := s.StartPlanning(ctx, "run", "write file", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	draft := s.Model.(marshalFakeModel).draft
	s.Model = marshalFakeModel{draft: draft, review: marshal.Review{Verdict: marshal.VerdictReturn, Reviewer: "marshal"}}
	var rejected string
	for attempt := 0; attempt < 2; attempt++ {
		d, err := s.Dispatch(ctx, "run", "a", "write")
		if err != nil {
			t.Fatal(err)
		}
		h, err := s.CollectHandIn(ctx, "run", d)
		if err != nil {
			t.Fatal(err)
		}
		rejected = h.ResultCommit
		if _, err = s.Review(ctx, "run", "a", knownCharge()); err != nil {
			t.Fatal(err)
		}
	}
	s.Drivers["other"] = driver.Governed{Provider: "other", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		if _, err := os.Stat(filepath.Join(req.Worktree, "a.txt")); err == nil {
			return nil, errors.New("the rejected work was handed to the new worker")
		}
		return nil, os.WriteFile(filepath.Join(req.Worktree, "a.txt"), []byte("fresh\n"), 0600)
	}}
	if isExtremeBuild {
		// Since 0.9.2 the default edition never moves an escalated task on
		// the runtime's own decision; only the owner does, and the owner's
		// move carries the last hand-in ("A rebuild carries the work", 0.9.4).
		// The fresh start of the runtime's move is checked in the governed
		// edition, where that move exists.
		before, _, err := s.load(ctx, "run")
		if err != nil || before.Tasks[0].State != marshal.Escalated {
			t.Fatalf("task after two returns: %+v %v", before.Tasks[0], err)
		}
		err = s.Reassign(ctx, "run", "a", "other")
		after, _, loadErr := s.load(ctx, "run")
		if err == nil || !strings.Contains(err.Error(), marshal.SafetyPauseReason(marshal.CodeEscalated)) || loadErr != nil || after.Tasks[0].State != marshal.Escalated || after.Tasks[0].Worker != before.Tasks[0].Worker {
			t.Fatalf("the runtime moved an escalated task: %v (task %+v, %v)", err, after.Tasks[0], loadErr)
		}
		return
	}
	if err := s.Reassign(ctx, "run", "a", "other"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(ctx, "run", "a", "rework")
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.CollectHandIn(ctx, "run", d)
	if err != nil {
		t.Fatal(err)
	}
	run, _, err := s.load(ctx, "run")
	if err != nil || h.BaseCommit != run.BaseCommit {
		t.Fatalf("reassigned hand-in base = %s, want run base %s (%v)", h.BaseCommit, run.BaseCommit, err)
	}
	if got := marshalGit(t, repo, "rev-parse", "refs/"+statepath.RefName+"/run/returned/a/attempt-2"); got != rejected {
		t.Fatalf("returned attempt ref = %s, want %s", got, rejected)
	}
}

func TestStartedProcessExitPropagatesLaneReconciliationErrors(t *testing.T) {
	for _, cause := range []error{errors.New("lane storage unavailable"), context.Canceled, execution.ErrRunBlocked} {
		t.Run(cause.Error(), func(t *testing.T) {
			s, _ := marshalFixture(t, 1)
			run, err := s.StartPlanning(t.Context(), "run", "write", marshal.Budget{})
			if err != nil {
				t.Fatal(err)
			}
			run, err = s.Approve(t.Context(), "run")
			if err != nil {
				t.Fatal(err)
			}
			run.Process05Bound, run.Process05Parallel = true, true
			run.Tasks[0].Mode = marshal.Governed
			s.process05CloseOrphanLane = func(context.Context, marshal.Run, marshal.Task) error { return cause }
			exited, err := s.verifyStartedProcessExited(t.Context(), "run", run, run.Tasks[0])
			if exited || !errors.Is(err, cause) {
				t.Fatalf("exit=%v error=%v, want reconciliation error %v", exited, err, cause)
			}
			_, rev, err := s.load(t.Context(), "run")
			if err != nil {
				t.Fatal(err)
			}
			held, _, err := s.reconcileStartedStaleLaunch(t.Context(), "run", run, rev, 0, "", errors.New("delivery base changed"))
			if err == nil || !held.Tasks[0].StaleProcessExitUnverified || held.Tasks[0].State != marshal.Dispatched || held.Tasks[0].QuarantinedRef != "" {
				t.Fatalf("failed reconciliation released reservation: %+v %v", held.Tasks[0], err)
			}
			s.process05CloseOrphanLane = func(context.Context, marshal.Run, marshal.Task) error { return nil }
			if exited, err := s.verifyStartedProcessExited(t.Context(), "run", held, held.Tasks[0]); !exited || err != nil {
				t.Fatalf("successful reconciliation: %v %v", exited, err)
			}
		})
	}
}

func TestReassignedDependentBuildStartsAtMergedTip(t *testing.T) {
	for _, mode := range []marshal.WorkMode{marshal.WorkModeManual, marshal.WorkModeAuto} {
		t.Run(string(mode), func(t *testing.T) {
			for _, tree := range []string{"new", "clean old", "retained result"} {
				t.Run(tree, func(t *testing.T) {
					ctx := t.Context()
					s, repo := marshalFixture(t, 2)
					settings := marshal.DefaultSettings()
					settings.WorkMode = marshal.WorkModeAuto
					settings.AcceptanceMode = marshal.AcceptMarshal
					if _, err := s.Store.SetMarshalSettings(ctx, s.ProjectID, settings, 0); err != nil {
						t.Fatal(err)
					}
					s.Drivers["worker"] = driver.Governed{Provider: "test", Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
						if req.Task.PlanTaskID == "b" {
							if _, err := os.Stat(filepath.Join(req.Worktree, "a.txt")); err != nil {
								return nil, errors.New("merged dependency is missing from worker checkout")
							}
							if _, err := os.Stat(filepath.Join(req.Worktree, "b.txt")); !errors.Is(err, os.ErrNotExist) {
								return nil, errors.New("stale result is still in the worker checkout")
							}
						}
						return nil, os.WriteFile(filepath.Join(req.Worktree, req.Task.PlanTaskID+".txt"), []byte("done\n"), 0o600)
					}}
					if _, err := s.StartPlanning(ctx, "run", "write files", marshal.Budget{}); err != nil {
						t.Fatal(err)
					}
					approved, err := s.Approve(ctx, "run")
					if err != nil {
						t.Fatal(err)
					}
					if mode == marshal.WorkModeManual {
						run, rev, err := s.load(ctx, "run")
						if err != nil {
							t.Fatal(err)
						}
						run.Settings.WorkMode = mode
						run.Compatibility = newMarshalCompatibility(mode)
						if err := s.save(ctx, "run", run, rev); err != nil {
							t.Fatal(err)
						}
					}
					if _, err := s.Dispatch(ctx, "run", "b", "too early"); err == nil {
						t.Fatal("dependent dispatched before its dependency was merged")
					}
					dir := filepath.Join(s.Worktrees, taskArtifactID("run", approved.Tasks[1]))
					if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("refused launch left a worktree: %v", err)
					}
					if tree != "new" {
						if _, err := worktree.New(repo, s.Worktrees).Prepare(ctx, model.WorktreeRequest{
							TaskID: taskArtifactID("run", approved.Tasks[1]), Branch: approved.Tasks[1].Branch, BaseCommit: approved.BaseCommit,
						}); err != nil {
							t.Fatal(err)
						}
					}
					d, err := s.Dispatch(ctx, "run", "a", "write dependency")
					if err != nil {
						t.Fatal(err)
					}
					if _, err := s.CollectHandIn(ctx, "run", d); err != nil {
						t.Fatal(err)
					}
					if verdict, err := s.Review(ctx, "run", "a", knownCharge()); err != nil || verdict != marshal.VerdictAccept {
						t.Fatalf("review a: %s %v", verdict, err)
					}
					if err := s.Merge(ctx, "run", "a"); err != nil {
						t.Fatal(err)
					}
					run, rev, err := s.load(ctx, "run")
					if err != nil {
						t.Fatal(err)
					}
					// Provider failover can reassign the queued task before its first launch.
					run.Tasks[1].State = marshal.Reassigned
					var retained, retainedRef string
					if tree == "retained result" {
						retained = commitInWorktree(t, dir, "b.txt", "stale\n", "result from the old base")
						task := &run.Tasks[1]
						// Keep the state transitions a stale launch would have recorded.
						for _, state := range []marshal.TaskState{marshal.Dispatched, marshal.HandedIn} {
							task.State = state
							if err := s.save(ctx, "run", run, rev); err != nil {
								t.Fatal(err)
							}
							rev++
						}
						task.State, task.ResultCommit = marshal.Returned, retained
						task.ReturnsByAgent = map[string]int{task.Worker: 1}
						retainedRef = returnedTaskRef("run", *task)
					}
					if err := s.save(ctx, "run", run, rev); err != nil {
						t.Fatal(err)
					}
					tip := marshalGit(t, repo, "rev-parse", "refs/heads/"+integrationBranch("run", run))
					if standaloneManualRun(run) && tree == "clean old" {
						// A reassignment stays at the merged tip even if the owner advances.
						marshalGit(t, dir, "merge", "--ff-only", tip)
						marshalGit(t, repo, "merge", "--ff-only", tip)
						commitInWorktree(t, repo, "owner.txt", "owner advance\n", "owner advance")
					}
					if mode == marshal.WorkModeAuto {
						batch, err := s.dispatchReady(ctx, "run", run, func(marshal.Task, BriefContext) string { return "write dependent" })
						if err != nil || len(batch) != 1 {
							t.Fatalf("Auto launches: %d, %v", len(batch), err)
						}
						d = batch[0]
					} else {
						d, err = s.Dispatch(ctx, "run", "b", "write dependent")
						if err != nil {
							t.Fatal(err)
						}
					}
					if head := marshalGit(t, dir, "rev-parse", "HEAD"); head != tip {
						t.Errorf("worker checkout = %s, want merged tip %s", head, tip)
					}
					if retainedRef != "" {
						if got := marshalGit(t, repo, "rev-parse", retainedRef); got != retained {
							t.Errorf("preserved result = %s, want %s", got, retained)
						}
					}
					h, err := s.CollectHandIn(ctx, "run", d)
					if err != nil || h.BaseCommit != tip {
						t.Fatalf("dependent hand-in base = %s, want %s, error %v", h.BaseCommit, tip, err)
					}
				})
			}
		})
	}
}
