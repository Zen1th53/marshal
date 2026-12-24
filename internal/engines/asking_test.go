package engines

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// asks plays one request of Codex to run a command. Its adapter has no other no
// for it than the one that ends the turn.
func asks(f *fake, id, command string) (chosen string) {
	f.update("tool_call", object{"toolCallId": id, "kind": "execute", "title": "Run", "status": "in_progress", "rawInput": object{"command": command}})
	got := f.ask("session/request_permission", object{"toolCall": object{"toolCallId": id, "rawInput": object{"command": command}}, "options": []object{
		{"optionId": "allow_once", "name": "Yes, proceed", "kind": "allow_once"},
		{"optionId": "cancel", "name": "No, and tell Codex what to do differently", "kind": "reject_once"}}})
	chosen, _ = got["outcome"].(object)["optionId"].(string)
	return chosen
}

func usage(in, out int) object { return object{"inputTokens": in, "outputTokens": out} }

// A no ends the engine's turn, but not the answer: the engine is told and goes on.
func TestNoGoesOn(t *testing.T) {
	var got string
	h, f := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
		if len(f.told) == 1 {
			got = asks(f, "c1", "touch a")
			return object{"stopReason": "cancelled", "usage": usage(10, 1)}
		}
		f.text("agent_message_chunk", "m2", "I left it.")
		return object{"stopReason": "end_turn", "usage": usage(20, 2)}
	})
	s := start(t, h, "codex")
	same(t, seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), func(Question) string { return "No" }),
		"activity started Run touch a", "question Codex wants to run this command:\ntouch a Yes, proceed|No", "activity failed Run touch a",
		"text I left it.", "finished Codex Opus 30 3")
	if got != "cancel" || len(f.told) != 2 || !strings.Contains(f.told[1], "The user said no to this: Run touch a.") {
		t.Errorf("the engine got %q and %q", got, f.told)
	}
}

// Where the engine offers a no after which it goes on, that one is taken.
func TestNoThatGoesOnByItself(t *testing.T) {
	var got object
	h, f := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
		got = f.ask("session/request_permission", object{"toolCall": object{"toolCallId": "c1", "kind": "execute", "rawInput": object{"command": "ls"}}, "options": []object{
			{"optionId": "allow_once", "name": "Yes", "kind": "allow_once"}, {"optionId": "cancel", "name": "Stop", "kind": "reject_once"},
			{"optionId": "decline", "name": "No, continue without running it", "kind": "reject_once"}}})
		f.text("agent_message_chunk", "m1", "Fine.")
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "codex")
	lines := seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), func(Question) string { return "No, continue without running it" })
	if got["outcome"].(object)["optionId"] != "decline" || len(f.told) != 1 || !strings.HasPrefix(lines[len(lines)-1], "finished") || !slices.Contains(lines, "activity failed Run ls") {
		t.Errorf("%v, %q, %q", got, f.told, lines)
	}
}

// Marshal's own refusal does not end the answer either, but an engine that asks
// for the same again and again is not let go on for ever.
func TestRootIsRefusedAndTheAnswerGoesOn(t *testing.T) {
	for _, stubborn := range []bool{false, true} {
		h, f := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
			if len(f.told) == 1 || stubborn {
				if got := asks(f, "c"+string(rune('0'+len(f.told))), "sudo true"); got != "cancel" {
					t.Errorf("the engine got %q", got)
				}
				return object{"stopReason": "cancelled"}
			}
			f.text("agent_message_chunk", "m2", "Run it yourself.")
			return object{"stopReason": "end_turn"}
		})
		s := start(t, h, "codex")
		lines := seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), nil)
		if last := lines[len(lines)-1]; !strings.HasPrefix(last, "finished") || !slices.Contains(lines, "activity failed "+"Refused: Marshal does not run commands as root.") {
			t.Errorf("%q", lines)
		}
		if want := map[bool]int{false: 2, true: 4}[stubborn]; len(f.told) != want || !strings.Contains(f.told[1], "never runs commands as root") {
			t.Errorf("the engine got %q", f.told)
		}
	}
}

// An answer that the user put off does not take a later no along.
func TestNoAfterAnAnswerPutOff(t *testing.T) {
	h, f := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
		if len(f.told) == 1 {
			f.ask("elicitation/create", object{"mode": "form", "message": "Which name?", "requestedSchema": object{"properties": object{"name": object{"type": "string"}}}})
			asks(f, "c1", "touch a")
			return object{"stopReason": "cancelled"}
		}
		f.text("agent_message_chunk", "m2", "I left it.")
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "codex")
	lines := seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), func(q Question) string { return q.Choices[len(q.Choices)-1].Label })
	if len(f.told) != 2 || !slices.Contains(lines, "question Which name? I will answer in my next message") || !slices.Contains(lines, "text I left it.") {
		t.Errorf("%q, %q", f.told, lines)
	}
}

// A stop also ends an answer that goes on after a no.
func TestStopAfterNo(t *testing.T) {
	h, _ := headWith(t, "codex", func(f *fake, stop <-chan struct{}) object {
		if len(f.told) == 1 {
			asks(f, "c1", "touch a")
			return object{"stopReason": "cancelled"}
		}
		f.text("agent_message_chunk", "m2", "Then")
		<-stop
		return object{"stopReason": "cancelled"}
	})
	s := start(t, h, "codex")
	var last Event
	for e := range h.Send(context.Background(), s, Message{Text: "Go."}) {
		if e.Kind == KindQuestion {
			h.Answer(s, e.Question.ID, e.Question.Choices[1].ID)
		}
		if e.Kind == KindText {
			h.Cancel(s)
		}
		last = e
	}
	if last.Kind != KindFailed || !last.Failed.Stopped || last.Failed.Model != "Opus" || last.Failed.ModelID != "opus" || last.Failed.Engine != "Codex" {
		t.Errorf("%+v", last)
	}
}

func openAsking(t *testing.T, h *Head, engine, folder string) {
	t.Helper()
	if _, failed := h.Open(context.Background(), Order{Engine: engine, Folder: folder, AskFirst: true}); failed != nil {
		t.Fatal(failed.Text)
	}
}

// Codex itself asks before each change only as long as no mode is chosen.
func TestCodexAsksFirst(t *testing.T) {
	h, f := headWith(t, "codex", nil)
	// Also what is too strict for the usual way can be kept here.
	if err := os.WriteFile(filepath.Join(os.Getenv("CODEX_HOME"), "config.toml"), []byte("approval_policy = \"untrusted\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	openAsking(t, h, "codex", t.TempDir())
	env := strings.Join(f.env, "\n")
	if !strings.Contains(env, `"approval_policy":"untrusted"`) || !strings.Contains(env, `"approvals_reviewer":"user"`) ||
		!strings.Contains(env, `"sandbox_mode":"read-only"`) || strings.Contains(env, "INITIAL_AGENT_MODE") {
		t.Errorf("%s", env)
	}
	if slices.ContainsFunc(f.chosen, func(o string) bool { return strings.HasPrefix(o, "mode=") }) {
		t.Errorf("chosen: %q", f.chosen)
	}

	h, f = headWith(t, "codex", nil)
	start(t, h, "codex")
	if !strings.Contains(strings.Join(f.env, "\n"), `"approval_policy":"on-request"`) || f.mode != "workspace-write" {
		t.Errorf("without asking first: %q, %s", f.env, f.mode)
	}
}

// Claude Code asks also about what the user's own settings allow.
func TestClaudeAsksFirst(t *testing.T) {
	h, f := headWith(t, "claude", nil)
	folder := t.TempDir()
	if err := os.Mkdir(filepath.Join(folder, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{
		filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "settings.json"): `{"permissions":{"allow":["Bash(npm run:*)","Read","Edit"]}}`,
		filepath.Join(folder, ".claude", "settings.json"):              `not readable`,
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	openAsking(t, h, "claude", folder)
	meta, _ := json.Marshal(f.opened["_meta"])
	if want := `"ask":["Edit","Write","NotebookEdit","Bash","PowerShell","Bash(npm run:*)"]`; !strings.Contains(string(meta), want) || !strings.Contains(string(meta), `"Bash(sudo:*)"`) {
		t.Errorf("%s", meta)
	}
	if f.mode != "default" {
		t.Errorf("mode %s", f.mode)
	}
}

// The context is told while the answer runs, but only to who asks for it.
func TestContext(t *testing.T) {
	h, _ := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
		for range 2 {
			f.update("usage_update", object{"used": 1200, "size": 200000})
		}
		f.update("usage_update", object{"used": nil, "size": 200000})
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "codex")
	same(t, seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go.", Context: true}), nil), "context 1200 of 200000", "finished Codex Opus 0 0")
	var all []Event
	for e := range h.Send(context.Background(), s, Message{Text: "Go."}) {
		all = append(all, e)
	}
	if want := (Context{1200, 200000}); len(all) != 1 || all[0].Finished.Context != want || all[0].Finished.ModelID != "opus" {
		t.Errorf("%+v", all)
	}
	if model, room := h.Now(s); model.ID != "opus" || model.Name != "Opus" || room.Used != 1200 {
		t.Errorf("%+v %+v", model, room)
	}
}
