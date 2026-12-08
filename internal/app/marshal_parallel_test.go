package app

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
)

func TestParallelDispatchIgnoresLegacyPreference(t *testing.T) {
	tests := []struct {
		name      string
		statement func(string) (string, []any)
	}{
		{"stored off", func(project string) (string, []any) {
			return "INSERT INTO ultra_execution_preferences(project_id, enabled) VALUES(?, 0)", []any{project}
		}},
		{"unreadable", func(string) (string, []any) {
			return "DROP TABLE ultra_execution_preferences", nil
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "state.db")
			s, _ := marshalFixture(t, 2, path)
			raw, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			statement, args := tc.statement(s.ProjectID)
			if _, err := raw.ExecContext(ctx, statement, args...); err != nil {
				t.Fatal(err)
			}
			fake := s.Model.(marshalFakeModel)
			fake.draft.Plan.Mode = draftPlanMode()
			fake.draft.Tasks[1].DependsOn = nil
			fake.draft.Plan.Tasks[1].DependsOn = nil
			fake.draft.Plan.Graph, err = plan.BuildGraph(fake.draft.Plan.Tasks)
			if err != nil {
				t.Fatal(err)
			}
			s.Model = fake
			if _, err := s.StartPlanning(ctx, "run", "write files", marshal.Budget{}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Approve(ctx, "run"); err != nil {
				t.Fatal(err)
			}
			run, revision, err := s.load(ctx, "run")
			if err != nil {
				t.Fatal(err)
			}
			if !isExtremeBuild {
				// Use a batch outside the governed edition's shared-base execution.
				run.Process05Bound = false
				if _, err := s.Store.SetMarshalRun(ctx, s.ProjectID, "run", run, revision); err != nil {
					t.Fatal(err)
				}
			}
			launched, err := s.dispatchReady(ctx, "run", run, marshalBrief)
			for _, d := range launched {
				_, _ = s.CollectHandIn(ctx, "run", d)
			}
			if err != nil || len(launched) != 2 {
				hold, _ := s.admissionHold("run")
				t.Fatalf("launched %d workers in one batch: %v, admission hold: %+v", len(launched), err, hold)
			}
		})
	}
}

func TestParallelDispatchRespectsGlobalCap(t *testing.T) {
	run := marshal.Run{Settings: marshal.DefaultSettings()}
	for _, provider := range []string{"codex", "agy", "opencode"} {
		for i := 0; i < 4; i++ {
			id := fmt.Sprintf("%s-%d", provider, i)
			run.Tasks = append(run.Tasks, marshal.Task{PlanTaskID: id, Worker: provider, Files: []string{id}, State: marshal.Dispatched})
		}
	}
	next := marshal.Task{PlanTaskID: "next", Worker: "claude", Files: []string{"next"}, State: marshal.Queued}
	if adm := EvaluateDispatchAdmission(run, next, -1); adm.Allowed || len(adm.BlockingTaskIDs) != 12 {
		t.Fatalf("expected the global cap to block dispatch: %+v", adm)
	}
	run.Tasks[0].State = marshal.HandedIn
	if adm := EvaluateDispatchAdmission(run, next, -1); !adm.Allowed {
		t.Fatalf("freed worker slot did not allow dispatch: %+v", adm)
	}
}

func TestParallelDispatchRespectsProviderCap(t *testing.T) {
	run := marshal.Run{Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{
		{PlanTaskID: "a", Worker: "claude", Files: []string{"a"}, State: marshal.Dispatched},
		{PlanTaskID: "b", Worker: "claude-code", Files: []string{"b"}, State: marshal.Queued, Process05WaitApprovalID: "approval-b"},
		{PlanTaskID: "c", Worker: "claude", Files: []string{"c"}, State: marshal.Queued},
		{PlanTaskID: "d", Worker: "codex", Files: []string{"d"}, State: marshal.Queued},
	}}
	if adm := EvaluateDispatchAdmission(run, run.Tasks[2], 2); adm.Allowed {
		t.Fatalf("worker awaiting approval did not hold its slot: %+v", adm)
	}
	if can, stop := canLaunchCandidate(run, run.Tasks[2], nil); can || stop {
		t.Fatalf("Claude at capacity returned (%t, %t)", can, stop)
	}
	if can, stop := canLaunchCandidate(run, run.Tasks[3], nil); !can || stop {
		t.Fatalf("Codex with capacity returned (%t, %t)", can, stop)
	}
}
