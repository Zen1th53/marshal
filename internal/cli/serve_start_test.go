package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

func TestServeAutoStartAndClientDetach(t *testing.T) {
	root := initProject(t)
	home, err := os.MkdirTemp("", "op-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("MARSHAL_TEST_TUI_PROCESS", "1")
	layout, err := project.Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		data, err := os.ReadFile(layout.PID)
		if err == nil {
			pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
			if pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGTERM)
				deadline := time.Now().Add(10 * time.Second)
				for time.Now().Before(deadline) {
					if syscall.Kill(pid, 0) != nil {
						return
					}
					time.Sleep(20 * time.Millisecond)
				}
				t.Error("serve did not exit after SIGTERM")
			}
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Go(func() { results <- ensureServe(ctx, root) })
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			data, _ := os.ReadFile(filepath.Join(layout.RuntimeDir, "serve.log"))
			t.Fatalf("startup: %v\n%s", err, data)
		}
	}
	before, err := os.ReadFile(layout.PID)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(before)))
	if err != nil {
		t.Fatal(err)
	}
	group, err := syscall.Getpgid(pid)
	if err != nil || group != pid {
		t.Fatalf("serve shares the terminal process group: %d %d %v", pid, group, err)
	}
	runtime, err := app.OpenWithOptions(ctx, root, app.Options{ClientOnly: true, DeferKnowledgeIndex: true})
	if err != nil {
		t.Fatal(err)
	}
	if runtime.IsLifecycleOwner() {
		t.Fatal("terminal owns the lifecycle")
	}
	// Persist the state left by an interrupted hand-in while the real serve
	// process owns the runtime. The client must not reconcile it on attachment.
	projectID := runtime.Marshal().ProjectID
	interrupted := marshal.Run{PlanID: "interrupted-plan", PlanVersion: 1, Settings: marshal.DefaultSettings(), State: marshal.Dispatching,
		Tasks: []marshal.Task{{PlanTaskID: "task", State: marshal.Dispatched}},
		Operation: &marshal.LifecycleOperation{ID: "interrupted-hand-in", Kind: "hand-in", TaskID: "task", Dir: root,
			Event: events.Event{ID: "interrupted-hand-in", At: time.Now(), Subject: projectID, RunID: "interrupted-run", TaskID: "task", Type: events.EventTypeMarshalEscalated, Data: map[string]any{"operation_kind": "hand-in"}}}}
	if _, err := runtime.Store().SetMarshalRun(t.Context(), projectID, "interrupted-run", interrupted, 0); err != nil {
		t.Fatal(err)
	}
	beforeKill, err := runtime.Store().GetMarshalRun(t.Context(), projectID, "interrupted-run")
	if err != nil || beforeKill.Value.Operation == nil || beforeKill.Value.Tasks[0].State != marshal.Dispatched || beforeKill.Value.Pause != nil {
		t.Fatalf("live host state changed before kill: %+v %v", beforeKill, err)
	}
	runtime.Close()
	// Closing every client and cancelling its launch context leaves serve alive.
	cancel()
	if err := ensureServe(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(layout.PID)
	if err != nil || string(before) != string(after) {
		t.Fatalf("reattach replaced serve: %s %s %v", before, after, err)
	}
	client, err := api.NewOperatorClient(layout.RuntimeDir)
	if err != nil {
		t.Fatal(err)
	}
	assertBoard := func() {
		t.Helper()
		link, err := client.OperatorBoardLink(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := url.Parse(link)
		if err != nil {
			t.Fatal(err)
		}
		origin := parsed.Scheme + "://" + parsed.Host
		httpClient := &http.Client{Timeout: 5 * time.Second}
		defer httpClient.CloseIdleConnections()
		request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, origin+"/api/session", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Origin", origin)
		request.Header.Set("Authorization", "Bearer "+parsed.Query().Get("t"))
		response, err := httpClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		var session struct {
			Session string `json:"session"`
		}
		err = json.NewDecoder(response.Body).Decode(&session)
		response.Body.Close()
		if err != nil || response.StatusCode != http.StatusOK || session.Session == "" {
			t.Fatalf("Board session: status=%d error=%v", response.StatusCode, err)
		}
		request, err = http.NewRequestWithContext(t.Context(), http.MethodGet, origin+"/api/board", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+session.Session)
		response, err = httpClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		var frame json.RawMessage
		err = json.NewDecoder(response.Body).Decode(&frame)
		response.Body.Close()
		if err != nil || response.StatusCode != http.StatusOK || len(frame) == 0 {
			t.Fatalf("Board frame: status=%d error=%v", response.StatusCode, err)
		}
	}
	assertBoard()
	client.HTTP().CloseIdleConnections()
	// Kill the entire composition without running any shutdown defer. A later
	// client must recover stale sockets and metadata through normal startup.
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for app.ProjectHeldElsewhere(root) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if err := ensureServe(t.Context(), root); err != nil {
		t.Fatalf("restart after SIGKILL: %v", err)
	}
	restarted, err := os.ReadFile(layout.PID)
	if err != nil || string(restarted) == string(before) {
		t.Fatalf("serve was not replaced after SIGKILL: %s %v", restarted, err)
	}
	assertBoard()
	client.HTTP().CloseIdleConnections()
	reader, err := app.OpenWithOptions(t.Context(), root, app.Options{ClientOnly: true, DeferKnowledgeIndex: true})
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	recovered, err := reader.Store().GetMarshalRun(t.Context(), projectID, "interrupted-run")
	if err != nil {
		t.Fatal(err)
	}
	if recovered.Value.Operation != nil || recovered.Value.Pause == nil || len(recovered.Value.Tasks) != 1 || recovered.Value.Tasks[0].State != marshal.Escalated {
		t.Fatalf("interrupted run not recoverable: %+v", recovered)
	}
	// Reattaching again must leave recovery waiting for an operator decision.
	if err := ensureServe(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	again, err := reader.Store().GetMarshalRun(t.Context(), projectID, "interrupted-run")
	if err != nil || again.Revision != recovered.Revision || again.Value.Pause == nil {
		t.Fatalf("attachment resumed interrupted work: %+v %v", again, err)
	}
}

func TestServeAutoStartReportsConfinementFailure(t *testing.T) {
	root := initProject(t)
	home, err := os.MkdirTemp("", "op-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("MARSHAL_TEST_TUI_PROCESS", "1")
	path, err := workerlaunch.CredentialPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("a", 64)), 0644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := ensureServe(ctx, root); err == nil || !strings.Contains(err.Error(), "serve exited before becoming ready") {
		t.Fatalf("invalid credential did not fail startup: %v", err)
	}
	layout, err := project.Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(filepath.Join(layout.RuntimeDir, "serve.log"))
	if err != nil || !strings.Contains(string(log), "unsafe credential file") {
		t.Fatalf("startup failure lost: %s %v", log, err)
	}
	if app.ProjectHeldElsewhere(root) {
		t.Fatal("failed serve retained ownership")
	}
}
