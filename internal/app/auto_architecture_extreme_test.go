//go:build !governed

package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/store"
)

func TestAutoArchitectureDraftsAndContinuesAfterOwnerAccept(t *testing.T) {
	for _, name := range []string{"forbidden dependency", "unowned source", "existing proposal", "failed final check"} {
		t.Run(name, func(t *testing.T) { autoArchitectureDelivery(t, name) })
	}
}

func autoArchitectureDelivery(t *testing.T, scenario string) {
	t.Helper()
	addFile := scenario == "unowned source"
	r, s, main := closeFixtureUntil(t, true, func(s *MarshalService) {
		if !addFile {
			return
		}
		m := s.Model.(marshalFakeModel)
		m.draft.Tasks[0].Files = append(m.draft.Tasks[0].Files, "farewell.py")
		m.draft.Plan.Tasks[0].Paths = append(m.draft.Plan.Tasks[0].Paths, "farewell.py")
		graph, err := plan.BuildGraph(m.draft.Plan.Tasks)
		if err != nil {
			t.Fatal(err)
		}
		m.draft.Plan.Graph = graph
		s.Model = m
		worker := s.Drivers["worker"].(driver.Governed)
		run := worker.Run
		worker.Run = func(ctx context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
			if err := os.WriteFile(filepath.Join(req.Worktree, "farewell.py"), []byte("print('bye')\n"), 0o600); err != nil {
				return nil, err
			}
			return run(ctx, req)
		}
		s.Drivers["worker"] = worker
	})
	r.layout.Worktrees = s.Worktrees
	if !addFile {
		allowStoreToUseAPI(t, r, false, "forbid")
	}
	if scenario == "existing proposal" {
		draft, err := r.RegisterProjectGeneratedRevision(t.Context(), []archconform.Pair{{From: "store", To: "api"}})
		if err != nil || !draft.Registered {
			t.Fatalf("fixture proposal: %t, %v", draft.Registered, err)
		}
	}
	failCheck := scenario == "failed final check"
	if failCheck {
		s.GovernedCheck = func(context.Context, string, string, string, string, string) marshal.CommandRecord {
			return marshal.CommandRecord{ExitCode: 1, Output: "final check failed"}
		}
	}
	previous, err := r.store.ReadAcceptedProjectContract(t.Context(), r.ProjectContractBinding())
	if err != nil {
		t.Fatal(err)
	}
	if addFile && archconform.NewMap(previous.Contract).Owner("farewell.py") != "" {
		t.Fatal("the existing architecture already owns the new file")
	}
	const id = "run-arch"
	run, rev, err := s.load(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	run.Settings.AcceptanceMode = marshal.AcceptMarshal
	run.CloseAuthorization = closeAuthorization(run, "user")
	if err := s.save(t.Context(), id, run, rev); err != nil {
		t.Fatal(err)
	}
	var activityMu sync.Mutex
	var activity []string
	s.RecordActivity = func(line string) {
		activityMu.Lock()
		activity = append(activity, line)
		activityMu.Unlock()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	result := make(chan error, 1)
	awaitingReview := make(chan struct{}, 1)
	observe := ownerAnswersDeliverCard(t, r, id, func(run marshal.Run) {
		if strings.HasPrefix(run.ArchitectureProgress, "Review and Accept revision ") {
			select {
			case awaitingReview <- struct{}{}:
			default:
			}
		}
	})
	go func() {
		run, err := s.Execute(ctx, id, MarshalTaskBrief, observe)
		want := marshal.Closed
		if failCheck {
			want = marshal.AwaitingUser
		}
		if err == nil && run.State != want {
			err = fmt.Errorf("state %s, want %s", run.State, want)
		}
		result <- err
	}()
	select {
	case <-awaitingReview:
	case err := <-result:
		t.Fatalf("run stopped before the owner could Accept: %v", err)
	case <-ctx.Done():
		t.Fatal("no revision reached the review state")
	}
	pending, found, err := r.store.ReadPendingProjectContract(ctx, r.ProjectContractBinding(), "")
	if err != nil || !found || pending.Revision != previous.Version+1 {
		t.Fatalf("draft revision = %d, found %t, error %v", pending.Revision, found, err)
	}
	if addFile && archconform.NewMap(pending.Contract).Owner("farewell.py") == "" {
		t.Fatal("the integrated file has no owner in the proposal")
	}
	if head := gitTest(t, s.Repository, "rev-parse", "refs/heads/main"); head != main {
		t.Fatalf("delivery moved before Accept: %s", head)
	}
	if _, _, err := r.store.RecordProjectContractInstruction(ctx, r.ProjectContractBinding(), "session", pending.Launch, "browser:auto-architecture", store.BrowserAcceptanceInstruction, time.Now().UTC().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if applied, err := r.ApplyOwnerAcceptedProjectContract(ctx); err != nil || !applied {
		t.Fatalf("Accept was not applied: %t %v", applied, err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("run did not deliver after Accept: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("Accept did not continue the run")
	}
	activityMu.Lock()
	continued := slices.Contains(activity, marshal.ArchitectureContinuing)
	activityMu.Unlock()
	if !continued {
		t.Fatalf("Activity never said the Accept lets the run go on: %q", activity)
	}
	if head := gitTest(t, s.Repository, "rev-parse", "refs/heads/main"); (head == main) != failCheck {
		t.Fatalf("unexpected target after the final check: %s (original %s)", head, main)
	}
}
