package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestInterruptedManualMergeReconcilesOnlyPublishedEffects(t *testing.T) {
	for _, published := range []bool{false, true} {
		name := "before ref moves"
		if published {
			name = "after ref moves"
		}
		t.Run(name, func(t *testing.T) {
			s, repo := marshalFixture(t, 1)
			ctx := t.Context()
			if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Approve(ctx, "run"); err != nil {
				t.Fatal(err)
			}
			d, err := s.Dispatch(ctx, "run", "a", "write")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.CollectHandIn(ctx, "run", d); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Review(ctx, "run", "a", knownCharge()); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			a := marshal.ManualAttempt{RequestID: "manual-merge", RunID: "run", TaskID: "a", Stage: "merge",
				Phase: "merge", Started: now, Deadline: now.Add(time.Minute)}
			if err := s.Store.StartManualAttempt(ctx, s.ProjectID, a); err != nil {
				t.Fatal(err)
			}
			interrupted := errors.New("interrupted")
			if published {
				s.AfterLifecycleEffect = func(_, _ string) error { return interrupted }
			} else {
				s.lifecycleBoundary = func(kind, boundary string) error {
					if kind == "merge" && boundary == "worktree" {
						return interrupted
					}
					return nil
				}
			}
			if err := s.Merge(ctx, a.RunID, a.TaskID); !errors.Is(err, interrupted) {
				t.Fatalf("merge fault did not run: %v", err)
			}
			before, err := s.Snapshot(ctx, a.RunID)
			if err != nil || before.Operation == nil {
				t.Fatalf("missing merge intent: %+v, %v", before, err)
			}
			ref := before.Operation.Target
			head := marshalGit(t, repo, "rev-parse", ref)
			if err := s.recoverManualAttempts(ctx); err != nil {
				t.Fatal(err)
			}
			want := marshal.Accepted
			if published {
				want = marshal.Merged
			}
			run, err := s.Snapshot(ctx, a.RunID)
			if err != nil || run.Operation != nil || run.Pause != nil || run.Tasks[0].State != want {
				t.Fatalf("merge recovery did not leave task %s: %+v, %v", want, run, err)
			}
			if after := marshalGit(t, repo, "rev-parse", ref); after != head {
				t.Fatalf("attempt recovery moved %s from %s to %s", ref, head, after)
			}
			attempts, err := s.Store.ManualAttempts(ctx, s.ProjectID, a.RunID)
			if err != nil || len(attempts) != 1 || attempts[0].Outcome != "interrupted" {
				t.Fatalf("merge attempt after recovery: %+v, %v", attempts, err)
			}
		})
	}
}

func TestRestartRetiresInterruptedManualCheckoutAndKeepsCommit(t *testing.T) {
	s, repo := marshalFixture(t, 1)
	ctx := t.Context()
	if _, err := s.StartPlanning(ctx, "run", "write", marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Dispatch(ctx, "run", "a", "write")
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.Snapshot(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	branch, checkout := before.Tasks[0].Branch, d.Handle.Worktree()
	now := time.Now()
	a := marshal.ManualAttempt{RequestID: "crashed-build", RunID: "run", TaskID: "a", Stage: "build",
		Phase: "build", Started: now, Deadline: now.Add(time.Minute)}
	if err := s.Store.StartManualAttempt(ctx, s.ProjectID, a); err != nil {
		t.Fatal(err)
	}
	marshalGit(t, checkout, "-c", "user.name=Worker", "-c", "user.email=worker@example.test", "commit", "--allow-empty", "-m", "unfinished build commit")
	head := marshalGit(t, checkout, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(checkout, "unfinished-edit"), []byte("unsaved"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.recoverManualAttempts(ctx); err != nil {
		t.Fatal(err)
	}
	run, err := s.Snapshot(ctx, a.RunID)
	if err != nil || run.Tasks[0].State != marshal.Queued || run.Tasks[0].Branch == branch {
		t.Fatalf("interrupted build was not queued on a fresh branch: %+v, %v", run, err)
	}
	if _, err := os.Stat(checkout); !os.IsNotExist(err) {
		t.Fatalf("abandoned checkout still exists: %v", err)
	}
	if refs := marshalGit(t, repo, "for-each-ref", "--format=%(refname)", "refs/heads/"+branch); refs != "" {
		t.Fatalf("abandoned task branch still exists: %s", refs)
	}
	ref := "refs/marshal-recovery/" + branch + "/" + head
	if got := marshalGit(t, repo, "rev-parse", ref); got != head {
		t.Fatalf("commit lost: %s, want %s", got, head)
	}
}
