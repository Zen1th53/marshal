package engines

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// The whole path for Antigravity: free mode, thinking, tool call, root refusal,
// context, models with efforts, ask-first guard, sign-in button, legacy fallback,
// environment filtering and command-hint stripping.
func TestAntigravity(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "not-for-agy")
	t.Setenv("GOOGLE_API_KEY", "not-for-agy")
	t.Setenv("ANTIGRAVITY_AGENT", "1")

	var allowed, refused object
	h, f := headWith(t, "antigravity", func(f *fake, _ <-chan struct{}) object {
		f.text("agent_thought_chunk", "m1", "Checking.")
		f.update("usage_update", object{"used": 800, "size": 1000000})
		call := object{"toolCallId": "c1", "kind": "execute", "title": "Run", "rawInput": object{"CommandLine": "ls -la"}}
		allowed = f.ask("session/request_permission", object{"toolCall": call, "options": []object{
			{"optionId": "allow_once", "name": "Yes", "kind": "allow_once"},
			{"optionId": "allow_always", "name": "Always", "kind": "allow_always"},
			{"optionId": "reject_once", "name": "No", "kind": "reject_once"},
		}})
		f.update("tool_call_update", object{"toolCallId": "c1", "status": "completed"})
		root := object{"toolCallId": "c2", "kind": "execute", "title": "Install", "rawInput": object{"CommandLine": "sudo make install"}}
		refused = f.ask("session/request_permission", object{"toolCall": root, "options": []object{
			{"optionId": "allow_once", "name": "Yes", "kind": "allow_once"},
			{"optionId": "reject_once", "name": "No", "kind": "reject_once"},
		}})
		f.text("agent_message_chunk", "m2", "Done.")
		return object{"stopReason": "end_turn", "usage": object{"inputTokens": 4, "outputTokens": 6}}
	})
	s := startAsking(t, h, "antigravity")
	if f.mode != "default" || f.model != "gemini-pro" {
		t.Fatalf("mode %s, model %s", f.mode, f.model)
	}
	if !slices.Contains(f.env, "AGY_CLI_DISABLE_AUTO_UPDATE=true") {
		t.Errorf("auto update not disabled: %q", f.env)
	}
	for _, forbidden := range []string{"GEMINI_API_KEY=", "GOOGLE_API_KEY=", "ANTIGRAVITY_AGENT="} {
		if slices.ContainsFunc(f.env, func(e string) bool { return strings.HasPrefix(e, forbidden) }) {
			t.Errorf("%s leaked into child env", forbidden)
		}
	}
	same(t, seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Run it.", Context: true}), func(q Question) string { return "Yes" }),
		"thinking true Checking.",
		"context 800 of 1000000",
		"thinking false ",
		"activity started Run ls -la",
		"question Antigravity wants to run this command:\nls -la Yes|No",
		"activity done Run ls -la",
		"activity started Run sudo make install",
		"activity failed Run sudo make install",
		"activity started Refused: Marshal does not run commands as root.",
		"activity failed Refused: Marshal does not run commands as root.",
		"text Done.",
		"finished Antigravity Gemini Pro 4 6",
	)
	if got := allowed["outcome"].(object); got["optionId"] != "allow_once" {
		t.Errorf("allowed got %v", got)
	}
	if got := refused["outcome"].(object); got["optionId"] != "reject_once" {
		t.Errorf("refused got %v", got)
	}
	if h.Engines()[2].SignIn != SignedIn {
		t.Errorf("sign-in: %s", h.Engines()[2].SignIn)
	}
	if failed := h.Close(s); failed != nil || f.stops.Load() == 0 {
		t.Errorf("close: %+v", failed)
	}

	// AskFirst uses default mode, and switching to auto ends the session.
	h, f = headWith(t, "antigravity", func(f *fake, stop <-chan struct{}) object {
		f.update("current_mode_update", object{"currentModeId": "auto"})
		<-stop
		return object{"stopReason": "cancelled"}
	})
	s, failed := h.Open(context.Background(), Order{Engine: "antigravity", Folder: t.TempDir(), AskFirst: true})
	if failed != nil || f.mode != "default" {
		t.Fatalf("askFirst: %+v, mode %s", failed, f.mode)
	}
	same(t, seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), nil),
		"failed false Antigravity stopped asking before it acts, so Marshal ended it.")

	// Models and efforts, plus legacy modes/models and _meta systemPrompt fallback.
	h, f = headWith(t, "antigravity", nil)
	f.noPromptCap, f.legacyOpts = true, true
	list, failed := h.Models(context.Background(), "antigravity")
	if failed != nil || len(list.List) != 2 || list.Usual != "gemini-pro" || len(list.List[0].Efforts) != 2 || len(list.List[1].Efforts) != 0 {
		t.Fatalf("models: %+v, %+v", list, failed)
	}
	h, f = headWith(t, "antigravity", nil)
	f.noPromptCap, f.legacyOpts = true, true
	s = start(t, h, "antigravity")
	meta, _ := json.Marshal(f.opened["_meta"])
	if f.opened["systemPrompt"] != nil || !strings.Contains(string(meta), `"append":"You are the Marshal."`) {
		t.Errorf("fallback instructions: %s", meta)
	}
	if f.mode != "default" || !slices.Contains(f.chosen, "mode=default") {
		t.Errorf("legacy mode: %s, chosen %q", f.mode, f.chosen)
	}
	h.Close(s)

	// Signed-out button and stripping typed agy commands from errors.
	h, f = headWith(t, "antigravity", nil)
	f.refuse = map[string]object{"session/new": {"code": -32000, "message": "Authentication required"}}
	if _, failed := h.Open(context.Background(), Order{Engine: "antigravity", Folder: t.TempDir()}); failed == nil ||
		failed.Button == nil || failed.Button.Label != "How to sign in to Antigravity" || failed.Button.Page != "https://antigravity.google/docs/get-started" {
		t.Errorf("signed out: %+v", failed)
	}
	if h.Engines()[2].SignIn != SignedOut {
		t.Errorf("sign-in not noted: %s", h.Engines()[2].SignIn)
	}
	h, f = headWith(t, "antigravity", nil)
	f.refuse = map[string]object{"session/new": {"code": -32603, "message": "CLI is outdated. Run agy update to continue."}}
	if _, failed := h.Open(context.Background(), Order{Engine: "antigravity", Folder: t.TempDir()}); failed == nil ||
		failed.Text != "Antigravity reports a problem: CLI is outdated." {
		t.Errorf("typing hint: %+v", failed)
	}
}

// Antigravity ends its turn without a word after a no; Marshal lets it go on. Its
// forms reach the user, and an account's plan in the opening says who is signed in.
func TestAntigravityNo(t *testing.T) {
	var form object
	h, f := headWith(t, "antigravity", func(f *fake, _ <-chan struct{}) object {
		if len(f.told) > 1 {
			f.text("agent_message_chunk", "m2", "I left it.")
			return object{"stopReason": "end_turn"}
		}
		form = f.ask("elicitation/create", object{"mode": "form", "message": "Sure?", "requestedSchema": object{"properties": object{"sure": object{"type": "boolean"}}}})
		fields := object{"toolCallId": "c1", "name": "run_command", "kind": "execute", "title": "touch x", "status": "in_progress", "rawInput": object{"CommandLine": "touch x"}}
		f.update("tool_call", fields)
		f.ask("session/request_permission", object{"toolCall": fields, "options": []object{
			{"optionId": "allow", "name": "Allow", "kind": "allow_once"}, {"optionId": "deny", "name": "Deny", "kind": "reject_once"}}})
		f.update("tool_call_update", object{"toolCallId": "c1", "status": "in_progress"})
		f.update("tool_call_update", object{"toolCallId": "c1", "status": "failed"})
		return object{"stopReason": "end_turn"}
	})
	s := startAsking(t, h, "antigravity")
	same(t, seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), func(q Question) string {
		if q.Text == "Sure?" {
			return "Yes"
		}
		return "Deny"
	}), "question Sure? Yes|No|Skip this question", "activity started Run touch x", "question Antigravity wants to run this command:\ntouch x Allow|Deny",
		"activity failed Run touch x", "text I left it.", "finished Antigravity Gemini Pro 0 0")
	if form["action"] != "accept" || len(f.told) != 2 || !strings.Contains(f.told[1], "for now: Run touch x") {
		t.Errorf("%v, %q", form, f.told)
	}
}
