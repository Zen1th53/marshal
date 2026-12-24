package engines

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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
	s := startAsking(t, h, "codex")
	same(t, seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), func(Question) string { return "No" }),
		"activity started Run touch a", "question Codex wants to run this command:\ntouch a Yes, proceed|No", "activity failed Run touch a",
		"text I left it.", "finished Codex Opus 30 3")
	if got != "cancel" || len(f.told) != 2 || !strings.Contains(f.told[1], "The user said no to this for now: Run touch a.") || strings.Contains(f.told[1], "Do not ask") {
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
	s := startAsking(t, h, "codex")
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
		s := startAsking(t, h, "codex")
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
	s := startAsking(t, h, "codex")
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
	s := startAsking(t, h, "codex")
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

// The settings with which each engine asks Marshal, in both settings of the user.
func TestCodexAsksFirst(t *testing.T) {
	h, f := headWith(t, "codex", nil)
	openAsking(t, h, "codex", t.TempDir())
	env := strings.Join(f.env, "\n")
	for _, want := range []string{`"approval_policy":"on-request"`, `"approvals_reviewer":"user"`, `"sandbox_mode":"read-only"`,
		"CODEX_ACP_EXTERNAL_SANDBOX=true", "INITIAL_AGENT_MODE=external-sandbox"} {
		if !strings.Contains(env, want) {
			t.Errorf("no %s in %s", want, env)
		}
	}
	if f.mode != "external-sandbox" || !slices.Contains(f.chosen, "mode=external-sandbox") {
		t.Errorf("mode %s, chosen %q", f.mode, f.chosen)
	}

	t.Setenv("CODEX_ACP_EXTERNAL_SANDBOX", "true")
	h, f = headWith(t, "codex", nil)
	home := os.Getenv("HOME")
	cache := filepath.Join(home, "build-cache")
	t.Setenv("GOCACHE", cache)
	t.Setenv("GOMODCACHE", home) // the whole home is never given
	folder := t.TempDir()
	for path, text := range map[string]string{
		filepath.Join(folder, "go.mod"):    "module x\n",
		filepath.Join(home, "config.toml"): "[sandbox_workspace_write]\nwritable_roots = [\n  \"/mine/a]b\", # one\n  '/mine/c',\n]\n[x]\nwritable_roots = [\"/other\"]\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, failed := h.Open(context.Background(), Order{Engine: "codex", Folder: folder}); failed != nil {
		t.Fatal(failed.Text)
	}
	real, err := filepath.EvalSymlinks(cache)
	if err != nil {
		t.Fatal(err)
	}
	env = strings.Join(f.env, "\n")
	if want := `"writable_roots":["/mine/a]b","/mine/c","` + real + `"]`; !strings.Contains(env, want) || strings.Contains(env, "CODEX_ACP_EXTERNAL_SANDBOX") || f.mode != "workspace-write" {
		t.Errorf("no %s in %s, mode %s", want, env, f.mode)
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

// call is a request to use a tool, with the answers that Codex's adapter offers.
func call(fields object) object {
	return object{"toolCall": fields, "options": []object{{"optionId": "ever", "name": "Always", "kind": "allow_always"},
		{"optionId": "yes", "name": "Yes", "kind": "allow_once"}, {"optionId": "strict", "name": "Yes, strictly", "kind": "allow_once"},
		{"optionId": "no", "name": "No", "kind": "reject_once"}}}
}

func chosen(answer object) any { return answer["outcome"].(object)["optionId"] }

// With "File changes: Free" Marshal says yes by itself to everything but root.
func TestFree(t *testing.T) {
	for _, engine := range []string{"claude", "codex", "antigravity"} {
		var got []any
		h, _ := headWith(t, engine, func(f *fake, _ <-chan struct{}) object {
			for i, fields := range []object{
				{"kind": "execute", "rawInput": object{"command": "touch /tmp/x"}},
				{"kind": "edit", "rawInput": object{"file_path": "/a.txt", "content": "x"}},
				{"kind": "execute", "rawInput": object{"command": "sudo true"}},
			} {
				fields["toolCallId"] = string(rune('a' + i))
				got = append(got, chosen(f.ask("session/request_permission", call(fields))))
			}
			f.text("agent_message_chunk", "m1", "Done.")
			return object{"stopReason": "end_turn"}
		})
		s := start(t, h, engine)
		lines := seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), func(q Question) string { t.Error("asked: " + q.Text); return "No" })
		if !slices.Equal(got, []any{"yes", "yes", "no"}) || !slices.Contains(lines, "activity failed Refused: Marshal does not run commands as root.") ||
			!slices.Contains(lines, "text Done.") || !strings.HasPrefix(lines[len(lines)-1], "finished") {
			t.Errorf("%s: %q, %q", engine, got, lines)
		}
	}
}

// A user whose own Codex may change nothing unasked is asked all the same.
func TestFreeKeepsTheUsersReadOnly(t *testing.T) {
	h, _ := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
		f.ask("session/request_permission", call(object{"toolCallId": "a", "kind": "execute", "rawInput": object{"command": "touch x"}}))
		return object{"stopReason": "end_turn"}
	})
	if err := os.WriteFile(filepath.Join(os.Getenv("CODEX_HOME"), "config.toml"), []byte("sandbox_mode = \"read-only\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := start(t, h, "codex")
	asked := 0
	seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), func(Question) string { asked++; return "Yes" })
	if asked != 1 {
		t.Errorf("asked %d times", asked)
	}
}

// Marshal's own tools are never asked about; those of others are, whatever they
// call themselves.
func TestOwnTools(t *testing.T) {
	here, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	codex := func(id string, input object, approval bool) object {
		o := call(object{"toolCallId": id, "kind": "execute", "title": "marshal memory: remember", "rawInput": input})
		o["_meta"] = object{"is_mcp_tool_approval": approval}
		return o
	}
	for engine, requests := range map[string][]object{
		"claude": {
			call(object{"toolCallId": "a", "name": "mcp__marshal_memory__remember", "rawInput": object{"body": "x"}}),
			call(object{"toolCallId": "b", "name": "mcp__marshal_memory2__remember", "title": "mcp__marshal_memory__remember", "rawInput": object{"body": "x"}}),
		},
		"codex": {
			codex("a", object{"serverName": "marshal_memory", "description": "Allow?"}, true),
			codex("b", object{"serverName": "marshal_memory", "description": "Which?"}, false),
			codex("c", object{"server": "other", "arguments": object{"server": "marshal_memory"}}, true),
			nil, // told before the request, which then has no input
		},
		"antigravity": {
			call(object{"toolCallId": "a", "name": "mcp_marshal memory_remember", "rawInput": object{"body": "x"}}),
			call(object{"toolCallId": "b", "name": "mcp_other_remember", "rawInput": object{"body": "x"}}),
		},
	} {
		var got []any
		h, _ := headWith(t, engine, func(f *fake, _ <-chan struct{}) object {
			for _, request := range requests {
				if request == nil {
					f.update("tool_call", object{"toolCallId": "d", "kind": "execute", "title": "marshal_memory: remember", "rawInput": object{"server": "marshal_memory", "tool": "remember"}})
					request = codex("d", nil, true)
					delete(request["toolCall"].(object), "rawInput")
				}
				got = append(got, chosen(f.ask("session/request_permission", request)))
			}
			f.text("agent_message_chunk", "m1", "Done.")
			return object{"stopReason": "end_turn"}
		})
		s, failed := h.Open(context.Background(), Order{Engine: engine, Folder: t.TempDir(), AskFirst: true, Tools: []ToolServer{{Name: "marshal memory", Command: here}}})
		if failed != nil {
			t.Fatal(failed.Text)
		}
		seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), func(Question) string { return "No" })
		want := []any{"yes", "no"}
		if engine == "codex" {
			want = []any{"yes", "no", "no", "yes"}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q", engine, got)
		}
	}
}

// A command as root that the engine starts without asking is ended and told.
func TestRootWithoutAsking(t *testing.T) {
	h, f := headWith(t, "codex", func(f *fake, stop <-chan struct{}) object {
		if len(f.told) > 1 {
			f.text("agent_message_chunk", "m2", "Then not.")
			return object{"stopReason": "end_turn"}
		}
		f.update("tool_call", object{"toolCallId": "c1", "kind": "execute", "status": "in_progress", "rawInput": object{"command": "sudo sleep 90"}})
		<-stop
		return object{"stopReason": "cancelled"}
	})
	s := start(t, h, "codex")
	const stopped = "Stopped: Marshal does not run commands as root."
	same(t, seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), nil),
		"activity started Run sudo sleep 90", "activity started "+stopped, "activity failed "+stopped, "activity failed Run sudo sleep 90",
		"text Then not.", "finished Codex Opus 0 0")
	if len(f.told) != 2 || !strings.Contains(f.told[1], "never runs commands as root") {
		t.Errorf("%q", f.told)
	}

	// Claude Code is kept from it by Marshal's rule, and says nothing itself. A
	// command that ran all the same is not called refused.
	for status, want := range map[string]string{
		"failed":    "activity failed Refused: Marshal does not run commands as root.",
		"completed": "activity failed Claude Code started a command as root without asking. Marshal saw it too late to refuse it.",
	} {
		h, _ = headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
			f.update("tool_call", object{"toolCallId": "c1", "kind": "execute", "rawInput": object{"command": "sudo true"}})
			f.update("tool_call_update", object{"toolCallId": "c1", "status": status})
			return object{"stopReason": "end_turn"}
		})
		s = start(t, h, "claude")
		if lines := seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), nil); !slices.Contains(lines, want) {
			t.Errorf("%s: %q", status, lines)
		}
	}
}

// An ended activity has the time that it ran, without the wait for the user.
func TestTook(t *testing.T) {
	const run, wait = 30 * time.Millisecond, 300 * time.Millisecond
	h, _ := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
		f.ask("session/request_permission", call(object{"toolCallId": "a", "kind": "execute", "rawInput": object{"command": "make"}}))
		time.Sleep(run)
		f.update("tool_call_update", object{"toolCallId": "a", "status": "completed"})
		f.ask("session/request_permission", call(object{"toolCallId": "b", "kind": "execute", "rawInput": object{"command": "make b"}}))
		f.update("tool_call_update", object{"toolCallId": "b", "status": "failed"})
		f.text("agent_message_chunk", "m1", "Done.")
		return object{"stopReason": "end_turn"}
	})
	s := startAsking(t, h, "codex")
	took := map[string]time.Duration{}
	for e := range h.Send(context.Background(), s, Message{Text: "Go."}) {
		switch {
		case e.Kind == KindQuestion:
			time.Sleep(wait)
			choice := e.Question.Choices[0]
			if strings.Contains(e.Question.Text, "make b") {
				choice = e.Question.Choices[len(e.Question.Choices)-1]
			}
			if choice.No != strings.Contains(e.Question.Text, "make b") {
				t.Errorf("%+v", choice)
			}
			h.Answer(s, e.Question.ID, choice.ID)
		case e.Kind == KindActivity && e.Activity.State != Started:
			took[e.Activity.ID] = e.Activity.Took
		}
	}
	if took["a"] < run || took["a"] >= wait || took["b"] != 0 {
		t.Errorf("%v", took)
	}
}

func TestLimits(t *testing.T) {
	h, _ := headWith(t, "codex", nil)
	if all := h.Limits(context.Background()); len(all) != 0 {
		t.Errorf("without a session: %+v", all)
	}
	start(t, h, "codex")
	want := []Limit{{"codex", "Codex", "5h limit", 42, 5 * time.Hour, time.Date(2026, 10, 6, 18, 0, 0, 0, time.UTC)}, {"codex", "Codex", "Plan", 7.5, 7 * 24 * time.Hour, time.Time{}}}
	if all := h.Limits(context.Background()); !slices.Equal(all, want) {
		t.Errorf("%+v", all)
	}
}
