package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Closing the runtime must not return while a background check still has a
// checkout registered in the repository.
func TestRuntimeCloseJoinsBackgroundChecks(t *testing.T) {
	for _, name := range []string{"dispatch baseline", "owner check"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			s, repo := marshalFixture(t, 1)
			r := &Runtime{}
			s.backgroundChecks = &r.backgroundChecks
			startIntegrityRun(t, s, marshal.Budget{})
			checkouts := make(chan string, 1)
			block := func(ctx context.Context, _, _, _, dir, command string) marshal.CommandRecord {
				checkouts <- dir
				<-ctx.Done()
				return marshal.CommandRecord{Command: command, ExitCode: -1}
			}
			if name == "dispatch baseline" {
				s.RecordActivity = func(string) {}
				s.GovernedCheck = block
			}
			d, err := s.Dispatch(ctx, "run", "a", "write file")
			if err != nil {
				t.Fatal(err)
			}
			if name == "owner check" {
				if _, err := s.CollectHandIn(ctx, "run", d); err != nil {
					t.Fatal(err)
				}
				s.GovernedCheck = block
				if !s.beginOwnerCheck(ctx, "run", "a", "test -f a.txt") {
					t.Fatal("the owner's check did not start")
				}
			} else {
				<-d.Handle.Done()
			}
			checkout := <-checkouts
			registered := filepath.Join(repo, ".git", "worktrees", filepath.Base(checkout))
			if _, err := os.Stat(registered); err != nil {
				t.Fatalf("the running check has no registered checkout: %v", err)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{registered, checkout} {
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("%s remains after close: %v", path, err)
				}
			}
			if name == "owner check" {
				run, _, err := s.load(ctx, "run")
				if err != nil || run.Tasks[0].OwnerCheckState != marshal.OwnerCheckRunning {
					t.Fatalf("a check cut by close was recorded as an outcome: %+v, %v", run.Tasks[0].OwnerCheckState, err)
				}
			}
			if s.ownedChecks().start(ctx, func(context.Context) {}) {
				t.Fatal("a check started after close")
			}
		})
	}
}

// The owner's Stop ends his running check and records that it gave no result.
// The next check starts as usual.
func TestStopEndsTheOwnersCheck(t *testing.T) {
	ctx := t.Context()
	s, _ := marshalFixture(t, 1)
	r := &Runtime{}
	s.backgroundChecks = &r.backgroundChecks
	startIntegrityRun(t, s, marshal.Budget{})
	d, err := s.Dispatch(ctx, "run", "a", "write file")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CollectHandIn(ctx, "run", d); err != nil {
		t.Fatal(err)
	}
	if err := s.ownedChecks().wait(ctx); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 1)
	s.GovernedCheck = func(ctx context.Context, _, _, _, _, command string) marshal.CommandRecord {
		started <- struct{}{}
		<-ctx.Done()
		return marshal.CommandRecord{Command: command, ExitCode: -1, Output: "signal: killed"}
	}
	if !s.beginOwnerCheck(ctx, "run", "a", "test -f a.txt") {
		t.Fatal("the owner's check did not start")
	}
	<-started
	if got := r.StopChecks(); len(got) != 1 || got[0] != "a" {
		t.Fatalf("Stop names %v, want the check of a", got)
	}
	if err := s.ownedChecks().wait(ctx); err != nil {
		t.Fatal(err)
	}
	run, _, err := s.load(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	if task := run.Tasks[0]; task.CheckPassed() || task.CheckLine() != "check not run: stopped by you" {
		t.Fatalf("after Stop the task says %q", task.CheckLine())
	}
	if !s.ownedChecks().start(ctx, func(context.Context) {}) {
		t.Fatal("no check starts after Stop")
	}
}
