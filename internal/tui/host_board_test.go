package tui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestHostBoardWorksWithoutTerminalAndSurvivesClientDetach(t *testing.T) {
	repo := testgit.New(t)
	if _, err := app.Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	runtime, err := app.OpenWithOptions(t.Context(), repo.Path(), app.Options{RequireLifecycleOwner: true})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	service := runtime.Marshal()
	const runID = "run-stored"
	revision, err := service.Store.SetMarshalRun(t.Context(), service.ProjectID, runID, marshal.Run{PlanID: "plan-stored", PlanVersion: 1, Tier: marshal.Standard, Settings: marshal.DefaultSettings(), State: marshal.AwaitingUser}, 0)
	if err != nil {
		t.Fatal(err)
	}
	board, err := StartHostBoard(t.Context(), runtime, host)
	if err != nil {
		t.Fatal(err)
	}
	defer board.Close()
	if board.workspace.marshalSession().service != nil {
		t.Fatal("displaying a stored run bound an unwired execution service")
	}
	clientWorkspace := NewWorkspace(runtime.Store(), runtime.ProjectID(), "browser-client")
	clientWorkspace.UseHostBoard(func(context.Context) (string, error) { return board.Link() })
	if _, err := clientWorkspace.webBoardLink(); err != nil {
		t.Fatal(err)
	}
	if clientWorkspace.webBoard().server != nil || !clientWorkspace.webState().Running {
		t.Fatal("terminal client started its own Board server")
	}
	clientWorkspace.Close()
	select {
	case <-board.Done():
		t.Fatal("closing the terminal client stopped the host Board")
	default:
	}
	for range 2 {
		link, err := board.Link()
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(link)
		if err != nil {
			t.Fatal(err)
		}
		client := &http.Client{Timeout: 5 * time.Second}
		req, _ := http.NewRequest("POST", "http://"+u.Host+"/api/session", nil)
		req.Header.Set("Origin", "http://"+u.Host)
		req.Header.Set("Authorization", "Bearer "+u.Query().Get("t"))
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var session struct{ Session string }
		err = json.NewDecoder(response.Body).Decode(&session)
		response.Body.Close()
		if err != nil || response.StatusCode != http.StatusOK || session.Session == "" {
			t.Fatalf("spend link: %d %v", response.StatusCode, err)
		}
		req, _ = http.NewRequest("GET", "http://"+u.Host+"/api/board", nil)
		req.Header.Set("Authorization", "Bearer "+session.Session)
		response, err = client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var frame webboard.Frame
		err = json.NewDecoder(response.Body).Decode(&frame)
		response.Body.Close()
		client.CloseIdleConnections()
		if err != nil || response.StatusCode != http.StatusOK || frame.V != webboard.Version || frame.SettingsActions == nil {
			t.Fatalf("headless frame: %d %v", response.StatusCode, err)
		}
		select {
		case <-board.Done():
			t.Fatal("client detach stopped the Board")
		default:
		}
	}
	// An action reaches the serialized controller without a terminal input loop.
	stored, err := service.Store.GetMarshalRun(t.Context(), service.ProjectID, runID)
	if err != nil || stored.Revision != revision || stored.Value.State != marshal.AwaitingUser {
		t.Fatalf("opening the Board changed the stored run: %+v %v", stored, err)
	}
	if _, err := host.Snapshot(t.Context(), control.MarshalExecution{ID: runID}); err == nil {
		t.Fatal("opening the Board admitted stored work without an explicit resume")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	result := board.workspace.webBoardAct(ctx, webboard.Action{Kind: "unknown"})
	if result.Status != "stale" {
		t.Fatalf("controller action result: %+v", result)
	}
	board.Close()
	select {
	case <-board.Done():
	case <-ctx.Done():
		t.Fatal("Board did not shut down")
	}
	if _, err := board.Link(); err == nil {
		t.Fatal("closed host minted a link")
	}
}

func TestHostBoardObservationFollowsNextStoredRun(t *testing.T) {
	repo := testgit.New(t)
	if _, err := app.Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	runtime, err := app.OpenWithOptions(t.Context(), repo.Path(), app.Options{RequireLifecycleOwner: true})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	w := NewWorkspace(runtime.Store(), runtime.ProjectID(), "board-observer")
	w.workDir = repo.Path()
	w.AttachRuntime(runtime, runtime.AdmittedProjectIdentity())
	defer w.Close()
	for _, next := range []struct {
		id    string
		state marshal.RunState
	}{{"delivered-run", marshal.Closed}, {"next-run", marshal.AwaitingUser}} {
		if _, err := runtime.Store().SetMarshalRun(t.Context(), runtime.Marshal().ProjectID, next.id,
			marshal.Run{PlanID: next.id, PlanVersion: 1, Settings: marshal.DefaultSettings(), State: next.state}, 0); err != nil {
			t.Fatal(err)
		}
		w.refreshHostBoardRun(t.Context())
		panel := w.marshalPanel()
		if panel == nil || panel.RunID != next.id || panel.State != next.state {
			t.Fatalf("Board did not follow current stored run: %+v", panel)
		}
		m := w.marshalSession()
		m.mu.Lock()
		id, service := m.runID, m.service
		m.mu.Unlock()
		if id != next.id || service != nil {
			t.Fatal("observation retained an old run or bound an execution service")
		}
	}
}

func TestHostBoardRefreshPreservesDurableAmendmentReview(t *testing.T) {
	repo := testgit.New(t)
	if _, err := app.Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	runtime, err := app.OpenWithOptions(t.Context(), repo.Path(), app.Options{RequireLifecycleOwner: true})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	service := runtime.Marshal()
	const id = "amendment-review"
	revision, err := service.Store.SetMarshalRun(t.Context(), service.ProjectID, id,
		marshal.Run{PlanID: "original-plan", PlanVersion: 1, Settings: marshal.DefaultSettings(), State: marshal.AwaitingUser,
			Tasks: []marshal.Task{{PlanTaskID: "original-task"}}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := host.BindMarshal(id, service); err != nil {
		t.Fatal(err)
	}
	pending, err := json.Marshal(struct {
		Digest, Reason string
		Revision       int64
		Draft          app.MarshalDraft
	}{"bound-review", "review changed scope", revision, app.MarshalDraft{Tasks: []marshal.Task{{PlanTaskID: "proposed-task"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Store.RecordMarshalProposalMarker(t.Context(), service.ProjectID, "host:amend:"+id, string(pending), "pending"); err != nil {
		t.Fatal(err)
	}
	// A fresh observer has no terminal session or local pending amendment.
	w := NewWorkspace(runtime.Store(), runtime.ProjectID(), "review-observer")
	w.workDir = repo.Path()
	w.AttachRuntime(runtime, runtime.AdmittedProjectIdentity())
	w.executionClient = host
	defer w.Close()
	for range 3 {
		w.refreshHostBoardRun(t.Context())
		panel := w.marshalPanel()
		if panel == nil || panel.RunID != id || panel.State != marshal.Drafting || len(panel.Tasks) != 1 || panel.Tasks[0].ID != "proposed-task" {
			t.Fatalf("refresh lost durable review: %+v", panel)
		}
	}
	record, err := service.Store.GetMarshalRun(t.Context(), service.ProjectID, id)
	if err != nil {
		t.Fatal(err)
	}
	capabilities := w.webRunCapabilities(service, record.Value, id, record.Revision)
	if len(capabilities) != 1 || capabilities[0].Op != "run/amend.deny" || capabilities[0].AttemptID != "host-amend:bound-review" || capabilities[0].Revision != revision {
		t.Fatalf("durable review controls: %+v", capabilities)
	}
	// A queued denial must not be rebound to a replacement review.
	replacement := strings.Replace(string(pending), "bound-review", "replacement-review", 1)
	if err := service.Store.RecordMarshalProposalMarker(t.Context(), service.ProjectID, "host:amend:"+id, replacement, "pending"); err != nil {
		t.Fatal(err)
	}
	effect, result := w.webRunCommand(store.WebIntent{RunID: id, Op: capabilities[0].Op, Revision: revision, AttemptID: capabilities[0].AttemptID}, webboard.SettingPayload{}, service, nil)
	if effect != nil || result.Status != "refused" {
		t.Fatalf("replaced review accepted stale denial: %+v", result)
	}
	if err := service.Store.RecordMarshalProposalMarker(t.Context(), service.ProjectID, "host:amend:"+id, string(pending), "pending"); err != nil {
		t.Fatal(err)
	}
	if w.marshalSession().service != nil || w.marshalSession().runID != id {
		t.Fatal("review observation lost its run or bound an execution service")
	}
	action := runTestAction(t, w, capabilities[0], "90112233445566778899aabbccddeeff", webboard.SettingPayload{})
	if result := w.webWorkCommand(action); result.Status != "done" {
		t.Fatalf("host review denial from Board: %+v", result)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		snapshot, err := host.Snapshot(t.Context(), control.MarshalExecution{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		if !snapshot.MarshalExecution.Running {
			if snapshot.MarshalExecution.Error != "" || snapshot.MarshalExecution.PendingAmendment != nil {
				t.Fatalf("denial failed: %+v", snapshot.MarshalExecution)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("denial did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	w.refreshHostBoardRun(t.Context())
	panel := w.marshalPanel()
	if panel.State != marshal.AwaitingUser || len(panel.Tasks) != 1 || panel.Tasks[0].ID != "original-task" {
		t.Fatalf("denial left stale preview: %+v", panel)
	}
}

func TestHostBoardDeliveryRejectsChangedRun(t *testing.T) {
	repo := testgit.New(t)
	if _, err := app.Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	runtime, err := app.OpenWithOptions(t.Context(), repo.Path(), app.Options{RequireLifecycleOwner: true})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	service := runtime.Marshal()
	const id = "delivery-review"
	run := marshal.Run{PlanID: "delivery-plan", PlanVersion: 1, Settings: marshal.DefaultSettings(), State: marshal.Verifying, Tasks: []marshal.Task{{PlanTaskID: "write", State: marshal.Merged}}}
	revision, err := service.Store.SetMarshalRun(t.Context(), service.ProjectID, id, run, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := host.BindMarshal(id, service); err != nil {
		t.Fatal(err)
	}
	w := NewWorkspace(runtime.Store(), runtime.ProjectID(), "delivery-observer")
	w.workDir = repo.Path()
	w.AttachRuntime(runtime, runtime.AdmittedProjectIdentity())
	w.executionClient = host
	defer w.Close()
	var closeCapability webboard.SettingCapability
	for _, capability := range w.webRunCapabilities(service, run, id, revision) {
		if capability.Op == "run/close" {
			closeCapability = capability
		}
	}
	if closeCapability.Op == "" || closeCapability.Revision != revision {
		t.Fatal("idle merged run did not offer bound delivery approval")
	}
	// A queued decision must retain the exact state the owner previewed.
	run.CommandFence = "owner-stop"
	if _, err := service.Store.SetMarshalRun(t.Context(), service.ProjectID, id, run, revision); err != nil {
		t.Fatal(err)
	}
	effect, result := w.webRunCommand(store.WebIntent{RunID: id, Op: closeCapability.Op, Revision: closeCapability.Revision, AttemptID: closeCapability.AttemptID}, webboard.SettingPayload{}, service, nil)
	if effect != nil || result.Status != "refused" {
		t.Fatalf("changed run admitted delivery: %+v", result)
	}
	for _, capability := range w.webRunCapabilities(service, run, id, revision+1) {
		if capability.Op == "run/close" {
			t.Fatal("fenced run offered delivery")
		}
	}
}
