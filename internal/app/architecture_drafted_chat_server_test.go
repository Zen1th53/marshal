package app

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/architecturereview"
)

func architectureServerPOST(t *testing.T, session *ArchitectureReviewSession, input map[string]any) {
	t.Helper()
	location, _ := url.Parse(session.URL)
	request, _ := http.NewRequest(http.MethodPost, "http://"+location.Host+"/api/review", strings.NewReader(string(architectureTestJSON(t, input))))
	request.Header.Set("Authorization", "Bearer "+location.Query().Get("token"))
	request.Header.Set("Origin", "http://"+location.Host)
	posted, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	posted.Body.Close()
	if posted.StatusCode != 200 {
		t.Fatalf("%s status=%d", input["action"], posted.StatusCode)
	}
}

// Issue #559, end to end through the review server: on an accepted page not
// built from a project contract, a Comment on a selected area goes to the
// live Marshal chat (Forward) with the selection and the names the page
// shows; no model turn runs; the page shows the chat's own answer; the
// Board counts the request until it is answered; the acceptance survives.
func TestAcceptedDraftedPageCommentReachesChatAndKeepsAcceptance(t *testing.T) {
	runtime := architectureServerRuntime(t)
	architectureServerState(t, runtime)
	asked := make(chan ArchitectureRequest, 1)
	release := make(chan struct{})
	hooks := ArchitectureReviewHooks{ChatAnswersDrafts: true, Forward: func(ctx context.Context, req ArchitectureRequest) (ArchitectureAnswer, error) {
		asked <- req
		select {
		case <-release:
		case <-ctx.Done():
			return ArchitectureAnswer{}, ctx.Err()
		}
		return ArchitectureAnswer{Status: "answered", Reply: "The chat's own answer about the collector.", Provider: "claude", Session: "live-chat-session"}, nil
	}}
	// No provider binary: a model turn would fail the request.
	session, err := runtime.startArchitectureReview(t.Context(), &MarshalCLI{runtime: runtime}, "", hooks)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	state := architectureServerGET(t, session)
	bound := func(action string) map[string]any {
		return map[string]any{"protocol_version": architecturereview.Version, "action": action, "revision": state["revision"], "digest": state["digest"],
			"ui_digest": state["ui_digest"], "language": state["language"], "builders_digest": state["builders_digest"]}
	}
	architectureServerPOST(t, session, bound("approve"))
	if state = architectureServerGET(t, session); state["approved"] != true {
		t.Fatal("Accept was not persisted")
	}
	layout := state["layouts"].(map[string]any)["architecture"].(map[string]any)
	comment := bound("submit")
	comment["target"] = map[string]any{"kind": "area", "diagram_id": "architecture", "layout_version": layout["version"],
		"rect": map[string]any{"x": 0, "y": 0, "width": layout["width"], "height": layout["height"]}}
	comment["request_type"], comment["comment"] = "comment", "Why does the collector write to the store?"
	architectureServerPOST(t, session, comment)

	var req ArchitectureRequest
	select {
	case req = <-asked:
	case <-time.After(5 * time.Second):
		t.Fatalf("the request never reached the Marshal chat: %v", architectureServerGET(t, session)["comments"])
	}
	if !req.Drafted() || req.Type != "comment" || req.Text != "Why does the collector write to the store?" || len(req.About) < 2 ||
		!strings.Contains(string(req.Anchor), `"area"`) || !strings.Contains(string(req.Components), `"collector"`) {
		t.Fatalf("chat request = %+v", req)
	}
	// While the chat answers: still accepted, and counted on the Board.
	if state = architectureServerGET(t, session); state["approved"] != true {
		t.Fatal("sending the comment cleared the acceptance")
	}
	status, err := runtime.ArchitectureReviewStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !status.Accepted || status.Requests != 1 || !status.Answering {
		t.Fatalf("Board status while waiting = %+v", status)
	}
	close(release)
	var entry map[string]any
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		state = architectureServerGET(t, session)
		entry = state["comments"].([]any)[0].(map[string]any)
		if entry["status"] != "running" && entry["status"] != "queued" {
			break
		}
	}
	receipt, _ := entry["receipt"].(map[string]any)
	if entry["status"] != "answered" || entry["reply"] != "The chat's own answer about the collector." || receipt["session_id"] != "live-chat-session" || receipt["provider"] != "claude" {
		t.Fatalf("the page does not show the chat's answer: %+v", entry)
	}
	if state["approved"] != true {
		t.Fatal("the answered comment undid the acceptance")
	}
	if status, err = runtime.ArchitectureReviewStatus(t.Context()); err != nil || !status.Accepted || status.Requests != 0 || status.Answering {
		t.Fatalf("Board status after the answer = %+v, %v", status, err)
	}
}
