package tui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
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
