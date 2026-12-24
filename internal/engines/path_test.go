package engines

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func start(t *testing.T, h *Head, engine string) Session {
	t.Helper()
	s, failed := h.Open(context.Background(), Order{Engine: engine, Folder: t.TempDir(), Instructions: "You are the Marshal."})
	if failed != nil {
		t.Fatal(failed.Text)
	}
	return s
}

// The whole way of a message: open, send, every kind of event, answers, close.
func TestReply(t *testing.T) {
	var allowed, chosen object
	h, f := headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
		f.text("agent_thought_chunk", "m1", "Let me look.")
		f.text("agent_message_chunk", "m2", "I will ")
		f.text("agent_message_chunk", "m2", "edit it.")
		meta := object{"claudeCode": object{"toolName": "Edit"}}
		// Claude Code reports a call before it knows what the call does.
		f.update("tool_call", object{"toolCallId": "c1", "title": "Edit", "kind": "edit", "status": "pending", "rawInput": object{}, "_meta": meta})
		call := object{"toolCallId": "c1", "title": "Edit a.txt", "kind": "edit", "rawInput": object{"file_path": f.opened["cwd"].(string) + "/a.txt", "old_string": "one\ntwo", "new_string": "one\nthree"}, "_meta": meta,
			"content": []object{{"type": "diff", "path": f.opened["cwd"].(string) + "/a.txt", "oldText": "one\ntwo", "newText": "one\nthree"}}}
		f.update("tool_call_update", call)
		allowed = f.ask("session/request_permission", object{"toolCall": call, "options": []object{
			{"optionId": "yes", "name": "Yes", "kind": "allow_once"}, {"optionId": "ever", "name": "Always", "kind": "allow_always"}, {"optionId": "no", "name": "No", "kind": "reject_once"}}})
		f.update("tool_call_update", object{"toolCallId": "c1", "status": "completed"})
		chosen = f.ask("elicitation/create", object{"mode": "form", "message": "Which colour?", "requestedSchema": object{"properties": object{
			"question_0": object{"type": "string", "title": "Colour", "oneOf": []object{{"const": "r", "title": "Red"}, {"const": "b", "title": "Blue"}}}, "question_0_custom": object{"type": "string", "title": "Other"}}}})
		f.text("agent_message_chunk", "m3", "Done.")
		return object{"stopReason": "end_turn", "usage": object{"inputTokens": 5, "cachedReadTokens": 10, "outputTokens": 7}}
	})
	s := start(t, h, "claude")
	note := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(note, []byte("a note"), 0o600); err != nil {
		t.Fatal(err)
	}
	reply := h.Send(context.Background(), s, Message{Text: "Change it.", Files: []File{{Path: note, Name: "note.txt"}}})
	same(t, seen(t, h, s, reply, func(q Question) string {
		if strings.Contains(q.Text, "colour") {
			return "Blue"
		}
		return "Yes"
	}),
		"thinking true Let me look.", "thinking false ", "text I will ", "text edit it.",
		"activity started Change a.txt",
		"question Claude Code wants to change a.txt:\n  one\n- two\n+ three Yes|No",
		"activity done Change a.txt",
		"question Which colour? Red|Blue|Skip this question",
		"text \n\nDone.", "finished Claude Code Opus 15 7")
	if got := allowed["outcome"].(object); got["optionId"] != "yes" {
		t.Errorf("the engine got %v", got)
	}
	if got, _ := chosen["content"].(object); chosen["action"] != "accept" || got["question_0"] != "b" {
		t.Errorf("the engine got %v", chosen)
	}
	if f.mode != "default" || f.model != "opus" || f.opened["systemPrompt"] == nil {
		t.Errorf("mode %s, model %s", f.mode, f.model)
	}
	if !slices.Contains(f.env, "ENABLE_CLAUDEAI_MCP_SERVERS=false") {
		t.Error("the services of the account are not switched off")
	}
	if i := slices.IndexFunc(h.Engines(), func(e Engine) bool { return e.Name == "claude" }); h.Engines()[i].SignIn != SignedIn {
		t.Error("the sign-in is not known")
	}
	if failed := h.Close(s); failed != nil || f.stops.Load() == 0 || h.Alive(s) {
		t.Error("the session is not closed")
	}
}

// A No reaches the engine as a refusal, and a turn that ends with it says so.
func TestNo(t *testing.T) {
	var got object
	h, _ := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
		f.update("tool_call", object{"toolCallId": "c1", "kind": "execute", "title": "List files", "name": "exec_command", "status": "in_progress"})
		got = f.ask("session/request_permission", object{"toolCall": object{"toolCallId": "c1", "rawInput": object{"command": "ls"}}, "options": []object{
			{"optionId": "allow_once", "name": "Yes, proceed", "kind": "allow_once"}, {"optionId": "cancel", "name": "No", "kind": "reject_once"}}})
		return object{"stopReason": "cancelled"}
	})
	s := start(t, h, "codex")
	same(t, seen(t, h, s, h.Send(context.Background(), s, Message{Text: "List."}), func(Question) string { return "No" }),
		"activity started List files", "question Codex wants to run this command:\nls Yes, proceed|No", "activity failed List files",
		"failed false You said no, and Codex stopped there. What should it do instead?")
	if o := got["outcome"].(object); o["outcome"] != "selected" || o["optionId"] != "cancel" {
		t.Errorf("the engine got %v", o)
	}
}

// A stop, by the user or because the adapter is gone, ends the reply once.
func TestStop(t *testing.T) {
	wait := func(f *fake, stop <-chan struct{}) object {
		f.text("agent_message_chunk", "m1", "Counting")
		<-stop
		return object{"stopReason": "cancelled"}
	}
	h, _ := headWith(t, "claude", wait)
	s := start(t, h, "claude")
	ctx, cancel := context.WithCancel(context.Background())
	reply := h.Send(ctx, s, Message{Text: "Count."})
	time.AfterFunc(50*time.Millisecond, cancel)
	same(t, seen(t, h, s, reply, nil), "text Counting", "failed true You stopped this answer.")
	if !h.Alive(s) {
		t.Error("a stop ended the session")
	}

	h, f := headWith(t, "claude", wait)
	s = start(t, h, "claude")
	reply = h.Send(context.Background(), s, Message{Text: "Count."})
	time.AfterFunc(50*time.Millisecond, func() { _ = f.say.Close() })
	same(t, seen(t, h, s, reply, nil), "text Counting", "failed false Claude Code ended before it finished this answer.")
}

func TestModels(t *testing.T) {
	h, f := headWith(t, "claude", nil)
	list, failed := h.Models(context.Background(), "claude")
	if failed != nil {
		t.Fatal(failed.Text)
	}
	if len(list.List) != 3 || list.Usual != "opus" || len(list.List[0].Efforts) != 2 || len(list.List[1].Efforts) != 0 || f.stops.Load() == 0 {
		t.Errorf("%+v", list)
	}
}

// What the user set for Codex is not loosened.
func TestCodexKeepsTheUsersMode(t *testing.T) {
	h, f := headWith(t, "codex", nil)
	settings := filepath.Join(os.Getenv("CODEX_HOME"), "config.toml")
	if err := os.WriteFile(settings, []byte("sandbox_mode = \"read-only\" # mine\n[x]\nsandbox_mode = \"danger-full-access\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := start(t, h, "codex")
	if f.mode != "read-only" || !slices.Contains(f.env, "INITIAL_AGENT_MODE=read-only") {
		t.Errorf("mode %s", f.mode)
	}
	h.Close(s)
	if err := os.WriteFile(settings, []byte("approval_policy = \"untrusted\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, failed := h.Open(context.Background(), Order{Engine: "codex", Folder: t.TempDir()}); failed == nil {
		t.Error("stricter settings were loosened")
	}
}
