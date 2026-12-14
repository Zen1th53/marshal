package app

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Issue #559: a selected-area request on a page not built from a project
// contract reaches the live Marshal chat with its exact selection, and the
// page shows the chat's own answer (no separate model turn).
func TestDraftedPageRequestGoesToTheChatWithItsSelection(t *testing.T) {
	architecture := largeAcceptedArchitecture()
	var asked []ArchitectureRequest
	answers := map[string]ArchitectureAnswer{}
	feedback := draftedChatFeedback(func(_ context.Context, req ArchitectureRequest) (ArchitectureAnswer, error) {
		asked = append(asked, req)
		return answers[req.Type], nil
	})

	answers["comment"] = ArchitectureAnswer{Status: "answered", Reply: "Both read revision v4 through the adapter.", Provider: "claude", Session: "chat-session"}
	envelope := largeFeedbackEnvelope(t, architecture, "comment", "Why do both read the YAML revisions?")
	raw, err := feedback(t.Context(), envelope)
	if err != nil {
		t.Fatal(err)
	}
	req := asked[0]
	if !req.Drafted() || req.Type != "comment" || req.Text != "Why do both read the YAML revisions?" {
		t.Fatalf("request = %+v", req)
	}
	wantAbout := []string{"Part 1 adapter contract and package", "Part 2 adapter contract and package",
		"rule catalog revision 1 read through the adapter contract", "rule catalog revision 2 read through the adapter contract"}
	if !reflect.DeepEqual(req.About, wantAbout) {
		t.Fatalf("about = %q", req.About)
	}
	for _, want := range []string{`"part01"`, `"part02"`, `"edge001"`, `"edge002"`} {
		if !strings.Contains(string(req.Components)+string(req.Connections)+string(req.Anchor), want) {
			t.Fatalf("selection lacks %s", want)
		}
	}
	var result struct {
		Status, Reply, Provider string
		Session                 string          `json:"session_id"`
		Architecture            json.RawMessage `json:"architecture"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if result.Reply != "Both read revision v4 through the adapter." || result.Provider != "claude" || result.Session != "chat-session" {
		t.Fatalf("the page does not show the chat's answer: %s", raw)
	}
	if !jsonEquivalent(result.Architecture, architectureTestJSON(t, architecture)) {
		t.Fatal("a comment changed the architecture")
	}

	// A change request: the chat sends the revised selected part.
	revised := map[string]any{}
	for k, v := range architecture["components"].([]any)[1].(map[string]any) {
		revised[k] = v
	}
	revised["name"] = "Rule catalog"
	answers["change"] = ArchitectureAnswer{Status: "proposed_change", Reply: "Renamed.", Provider: "claude", Session: "chat-session",
		Components: []json.RawMessage{architectureTestJSON(t, revised)}}
	raw, err = feedback(t.Context(), largeFeedbackEnvelope(t, architecture, "change", "Rename part 1 to Rule catalog."))
	if err != nil {
		t.Fatal(err)
	}
	var changed struct {
		Architecture map[string]any `json:"architecture"`
	}
	_ = json.Unmarshal(raw, &changed)
	if name := changed.Architecture["components"].([]any)[1].(map[string]any)["name"]; name != "Rule catalog" {
		t.Fatalf("change not applied: %v", name)
	}
	if name := changed.Architecture["components"].([]any)[5].(map[string]any)["name"]; name != "Part 5 adapter contract and package" {
		t.Fatalf("an unselected part changed: %v", name)
	}

	// A change outside the selection, or a comment answered with a change, is refused.
	outside := map[string]any{}
	for k, v := range architecture["components"].([]any)[5].(map[string]any) {
		outside[k] = v
	}
	outside["name"] = "Unexpected"
	answers["change"] = ArchitectureAnswer{Status: "proposed_change", Reply: "Renamed.", Provider: "claude", Session: "s", Components: []json.RawMessage{architectureTestJSON(t, outside)}}
	if _, err := feedback(t.Context(), largeFeedbackEnvelope(t, architecture, "change", "Rename it.")); err == nil {
		t.Fatal("a change outside the selection was applied")
	}
	answers["comment"] = ArchitectureAnswer{Status: "proposed_change", Reply: "Renamed.", Provider: "claude", Session: "s", Components: []json.RawMessage{architectureTestJSON(t, revised)}}
	if _, err := feedback(t.Context(), largeFeedbackEnvelope(t, architecture, "comment", "Rename it.")); err == nil {
		t.Fatal("a comment changed the architecture")
	}
}
