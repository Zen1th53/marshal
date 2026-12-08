//go:build !governed

package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// Each default-edition order is its own run: task_get finds an earlier
// run's task by its exact plan name and carries the Marshal run's report.
func TestTaskGetFindsTaskOfAnEarlierRun(t *testing.T) {
	repo := runtimeRepo(t)
	ctx := context.Background()
	if _, err := app.Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	runtime, err := app.Open(ctx, repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	for i, name := range []string{"order-1", "order-2"} {
		run := marshal.Run{PlanID: "PLAN-" + name, PlanVersion: 1, Settings: marshal.DefaultSettings(),
			Tasks: []marshal.Task{{PlanTaskID: name, Title: "Title " + name, State: marshal.Queued}}}
		id := "RUN-" + string(rune('1'+i))
		if _, err := runtime.Store().SetMarshalRun(ctx, runtime.ProjectID(), id, run, 0); err != nil {
			t.Fatal(err)
		}
	}
	s := NewExtremeServer(runtime, "marshal", "")
	out, err := s.callTool(ctx, s.defaultCaller(), "task_get", map[string]any{"task_id": "order-1"})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		ID         string `json:"id"`
		RunID      string `json:"run_id"`
		MarshalRun struct {
			Report string `json:"report"`
		} `json:"marshal_run"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != "order-1" || got.RunID != "RUN-1" || !strings.Contains(got.MarshalRun.Report, "No hand-in is recorded") {
		t.Fatalf("task_get order-1 = %s", out)
	}
	if _, err := s.callTool(ctx, s.defaultCaller(), "task_get", map[string]any{"task_id": "order-9"}); err == nil {
		t.Fatal("an unknown task resolved")
	}
}

func TestToolResultSummaryTaskGetReport(t *testing.T) {
	text := `{"id":"order-1","state":"queued","marshal_run":{"report":"order-1 is handed_in, attempt 1. The worker said: done."}}`
	if got := toolResultSummary("task_get", text); got != "order-1 is handed_in, attempt 1. The worker said: done." {
		t.Fatalf("summary = %q", got)
	}
	if got := toolResultSummary("task_get", `{"id":"TASK-9","title":"Add square","status":"in_progress"}`); got != `Task "Add square" is in progress.` {
		t.Fatalf("old summary = %q", got)
	}
}
