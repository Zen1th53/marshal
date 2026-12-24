package webboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecturereview"
)

// The Architecture section speaks to a real review here: what the page sends is
// taken or refused by the review itself, and what it draws is the review's own
// answer. Only the Marshal's words are made up.
func TestConsoleArchitectureReview(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	accepted, next, _, err := fixtureArchitecture()
	if err != nil {
		t.Fatal(err)
	}
	next.Revision = 2
	proposal := showProposal(next, "internal-reminders")
	const token = "7964deadbeef462b7964deadbeef462b7964deadbeef462b7964deadbeef462b"
	open := func(readOnly bool) string {
		config := architecturereview.Config{
			Context: t.Context(), Project: demoProject, ArchitectureID: "architecture-tasklist",
			StateDir: filepath.Join(t.TempDir(), "review"), Proposal: showJSON(t, proposal), InitialRevision: 2, ReadOnly: readOnly,
			Manual: func() bool { return false }, CodeRoot: showCode(t),
			Builders: func(context.Context) []architecturereview.BuilderOption {
				return []architecturereview.BuilderOption{{ID: "claude", Available: true}, {ID: "codex", Available: true}, {ID: "opencode", Reason: "not signed in"}}
			},
			Design: func(context.Context) (json.RawMessage, error) {
				return json.RawMessage(`{"brief":{"provider":"claude","text":"One message each morning."},"findings":[{"provider":"codex","text":"Whose morning is it?"}],"resolutions":[{"text":"The owner's."}]}`), nil
			},
			History: func(_ context.Context, revision int64) (json.RawMessage, error) {
				if revision == 0 {
					return json.RawMessage(`{"revisions":[{"revision":1,"date":"2026-11-19","goal":"share lists","run":"run-1","accepted_by":"you"}]}`), nil
				}
				before := showProposal(accepted, "")
				layouts, err := architecturereview.GenericLayouts(showJSON(t, before))
				if err != nil {
					return nil, err
				}
				return json.Marshal(map[string]any{"revision": 1, "base_revision": 0, "architecture": before, "ui": map[string]any{}, "layouts": layouts, "read_only": true})
			},
			Feedback: func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
				var asked map[string]any
				if err := json.Unmarshal(raw, &asked); err != nil {
					return nil, err
				}
				status, reply, questions := "answered", "The answer.", []string{}
				switch text := asked["request"].(string); {
				case strings.HasPrefix(text, "wait"):
					<-ctx.Done()
					return nil, ctx.Err()
				case strings.HasPrefix(text, "break"):
					return nil, errors.New("no answer came")
				case strings.HasPrefix(text, "unclear"):
					status, reply, questions = "needs_clarification", "One question.", []string{"Which day?"}
				case strings.HasPrefix(text, "draw"):
					status, reply = "proposed_change", "Drawn."
					for _, part := range asked["architecture"].(map[string]any)["components"].([]any) {
						if part := part.(map[string]any); part["id"] == "store" {
							part["responsibility"] = "Save everything in one file."
						}
					}
				}
				return json.Marshal(map[string]any{"status": status, "reply": reply, "questions": questions, "architecture": asked["architecture"], "provider": "claude", "session_id": "synthetic"})
			},
		}
		review, err := architecturereview.New(config)
		if err != nil {
			t.Fatal(err)
		}
		server := httptest.NewServer(review.Handler(token))
		t.Cleanup(server.Close)
		return server.URL
	}
	cmd := exec.Command(node, "testdata/console-architecture-review.cjs")
	in, _ := json.Marshal(map[string]any{"token": token, "drafts": []string{open(false), open(false), open(false), open(false)}, "readOnly": open(true)})
	cmd.Stdin = strings.NewReader(string(in))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the review in the architecture section: %v\n%s", err, out)
	}
}
