package mcp

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/boardevents"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestManualRunReadsAfterSavingPlan(t *testing.T) {
	ctx := t.Context()
	root := runtimeRepo(t).Path()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := app.Bootstrap(ctx, root); err != nil {
		t.Fatal(err)
	}
	owner, err := app.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { owner.Close() })
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := owner.Store().CommitMarshalSettings(ctx, owner.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	local, err := owner.OpenLocalControl(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ownerCtx := local.Context(ctx)
	goal, err := owner.CommandCreateGoal(ownerCtx, app.CommandEnvelope{ProjectID: owner.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-doc", IdempotencyKey: "goal"}, "Document the interface")
	if err != nil {
		t.Fatal(err)
	}
	client, err := app.OpenWithOptions(ctx, root, app.Options{ClientOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	handler := NewServer(client).Handler()
	call := func(name string, args map[string]any, out any) string {
		t.Helper()
		params, err := json.Marshal(map[string]any{"name": name, "arguments": args})
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(jsonRPCRequest{JSONRPC: "2.0", ID: 1, Method: "tools/call", Params: params})
		if err != nil {
			t.Fatal(err)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequestWithContext(ctx, "POST", "/", bytes.NewReader(body)))
		var rpc struct {
			Error  *rpcErr `json:"error"`
			Result struct {
				Content []struct{ Text string } `json:"content"`
			} `json:"result"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &rpc); err != nil || rpc.Error != nil || len(rpc.Result.Content) != 1 {
			t.Fatalf("%s: %s, %v", name, response.Body, err)
		}
		data := rpc.Result.Content[0].Text
		if out != nil {
			if err := json.Unmarshal([]byte(data), out); err != nil {
				t.Fatalf("%s: %s: %v", name, data, err)
			}
		}
		return data
	}
	if got := call("tasks_list", nil, nil); got != "[]" {
		t.Fatalf("tasks_list before save = %s", got)
	}

	const runID = "manual-doc"
	draft := `{"goal_id":"GOAL-doc","goal_revision":1,"draft":{"tasks":[{"id":"docs","title":"Write docs","criteria":["file exists"],"paths":["docs.txt"],"worker":"codex","checks":[{"command":"test -f docs.txt","criteria":["file exists"]}]}]}}`
	_, saved, err := owner.ManualTasks(ownerCtx, owner.Marshal(), runID, goal, "", []byte(draft))
	if err != nil {
		t.Fatal(err)
	}
	p, err := client.Store().GetPlan(ctx, saved.PlanID, saved.PlanVersion)
	if err != nil || len(p.Tasks) != 1 || p.Tasks[0].ID != "docs" || saved.State != marshal.Drafting || saved.ExecutionID != "" {
		t.Fatalf("saved plan = %+v, run = %+v, err = %v", p, saved, err)
	}
	if rows, err := client.Tasks(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("unbuilt plan has canonical rows: %+v, %v", rows, err)
	}

	var tasks []runTaskView
	call("tasks_list", nil, &tasks)
	checkTask := func(task runTaskView) {
		t.Helper()
		if task.ID != "docs" || task.Title != "Write docs" || task.State != marshal.Queued || task.RunID != runID {
			t.Fatalf("queued task = %+v", task)
		}
	}
	if len(tasks) != 1 {
		t.Fatalf("tasks_list after save = %+v", tasks)
	}
	checkTask(tasks[0])
	var status manualRunStatus
	call("marshal_status", nil, &status)
	if status.TaskCount != 1 || status.RunID != runID || status.State != marshal.Drafting || status.PlanID != p.ID || status.PlanVersion != p.Version || len(status.Tasks) != 1 {
		t.Fatalf("marshal_status after save = %+v", status)
	}
	checkTask(status.Tasks[0])
	var digest runDigest
	call("run_digest", nil, &digest)
	if digest.NoRun || digest.RunID != runID || digest.State != marshal.Drafting || digest.PlanID != p.ID || digest.PlanVersion != p.Version || len(digest.Tasks) != 1 || digest.Tasks[0].ID != "docs" || digest.Tasks[0].State != marshal.Queued {
		t.Fatalf("run_digest after save = %+v", digest)
	}
	var detail runTaskView
	call("task_get", map[string]any{"task_id": tasks[0].ID}, &detail)
	checkTask(detail)

	// The default planner also has these reads on its role-bound stdio server.
	planner := marshalToolsListServer()
	if !planner.scopedKnowledge {
		planner.runtime = client
		rpc := planner.handleStdioRequest(ctx, jsonRPCRequest{ID: 1, Method: "tools/call", Params: json.RawMessage(`{"name":"tasks_list"}`)})
		if rpc.Error != nil {
			t.Fatalf("planner tasks_list: %+v", rpc.Error)
		}
		content := rpc.Result.(map[string]any)["content"].([]map[string]any)
		if len(content) != 2 || content[0]["text"] != "1 task." {
			t.Fatalf("planner tasks_list: %+v", content)
		}
	}

	worker := NewServer(client)
	worker.role, worker.workerTaskID = "worker", "other-task"
	if _, err := worker.callTool(ctx, worker.defaultCaller(), "tasks_list", nil); err == nil {
		t.Fatal("worker listed the run's tasks")
	}
	if _, err := worker.callTool(ctx, worker.defaultCaller(), "task_get", map[string]any{"task_id": "docs"}); err == nil {
		t.Fatal("worker read another task")
	}
	var workerStatus app.Status
	raw, err := worker.callTool(ctx, worker.defaultCaller(), "marshal_status", nil)
	if err != nil || json.Unmarshal([]byte(raw), &workerStatus) != nil || workerStatus.TaskCount != 0 {
		t.Fatalf("worker status = %s, %v", raw, err)
	}

	// The Marshal chat's server hands it the Board's events once; a worker's
	// status never takes them.
	if err := boardevents.Append(root, "You typed /marshal build docs on the Board: Building docs.", time.Now()); err != nil {
		t.Fatal(err)
	}
	if raw, err := worker.callTool(ctx, worker.defaultCaller(), "marshal_status", nil); err != nil || strings.Contains(raw, "board_events") {
		t.Fatalf("worker status carries board events: %s, %v", raw, err)
	}
	chatServer := NewServer(client)
	chatServer.role = "marshal"
	var withEvents manualRunStatus
	raw, err = chatServer.callTool(ctx, chatServer.defaultCaller(), "marshal_status", nil)
	if err != nil || json.Unmarshal([]byte(raw), &withEvents) != nil || len(withEvents.BoardEvents) != 1 || !strings.HasSuffix(withEvents.BoardEvents[0], "You typed /marshal build docs on the Board: Building docs.") || withEvents.RunID != runID {
		t.Fatalf("Marshal chat status = %s, %v", raw, err)
	}
	raw, err = chatServer.callTool(ctx, chatServer.defaultCaller(), "marshal_status", nil)
	if err != nil || strings.Contains(raw, "board_events") {
		t.Fatalf("board events handed out twice: %s, %v", raw, err)
	}

	record, err := owner.Store().GetMarshalRun(ctx, owner.ProjectID(), runID)
	if err != nil {
		t.Fatal(err)
	}
	record.Value.State = marshal.Closed
	if _, err := owner.Store().SetMarshalRun(ctx, owner.ProjectID(), runID, record.Value, record.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.ImportTasks(ctx, []model.Task{
		{ID: "TASK-followup", Title: "Follow up", Status: model.TaskReady, Risk: model.R1},
		{ID: "TASK-index", Title: "Update index", Status: model.TaskReady, Risk: model.R1},
	}); err != nil {
		t.Fatal(err)
	}
	var canonical []model.Task
	call("tasks_list", nil, &canonical)
	if len(canonical) != 2 || canonical[0].ID != "TASK-followup" || canonical[1].ID != "TASK-index" {
		t.Fatalf("tasks_list after close = %+v", canonical)
	}
	var afterClose manualRunStatus
	call("marshal_status", nil, &afterClose)
	if afterClose.TaskCount != len(canonical) || afterClose.RunID != "" || afterClose.Tasks != nil {
		t.Fatalf("marshal_status after close = %+v", afterClose)
	}
}

func TestTaskListKeepsCanonicalRowsForAutoRun(t *testing.T) {
	ctx := t.Context()
	root := runtimeRepo(t).Path()
	if _, err := app.Bootstrap(ctx, root); err != nil {
		t.Fatal(err)
	}
	runtime, err := app.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { runtime.Close() })
	if _, err := runtime.ImportTasks(ctx, []model.Task{{ID: "TASK-docs", Title: "Write docs", Status: model.TaskReady, Risk: model.R1}}); err != nil {
		t.Fatal(err)
	}
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeAuto
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, State: marshal.Approved, Settings: settings, Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Queued}}}
	if _, err := runtime.Store().SetMarshalRun(ctx, runtime.ProjectID(), "RUN-auto", run, 0); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(runtime)
	var tasks []model.Task
	raw, err := srv.callTool(ctx, srv.defaultCaller(), "tasks_list", nil)
	if err != nil || json.Unmarshal([]byte(raw), &tasks) != nil || len(tasks) != 1 || tasks[0].ID != "TASK-docs" || tasks[0].Status != model.TaskReady {
		t.Fatalf("canonical tasks_list = %s, %v", raw, err)
	}
}
