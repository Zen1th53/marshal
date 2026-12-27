package engines

import (
	"context"
	"os"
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
	s := start(t, h, "codex")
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
	s := start(t, h, "codex")
	lines := seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), func(Question) string { return "No, continue without running it" })
	if got["outcome"].(object)["optionId"] != "decline" || len(f.told) != 1 || !strings.HasPrefix(lines[len(lines)-1], "finished") || !slices.Contains(lines, "activity failed Run ls") {
		t.Errorf("%v, %q, %q", got, f.told, lines)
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

// A form with two questions is asked one by one, and its answers go back together.
func TestTwoQuestions(t *testing.T) {
	var got object
	h, _ := headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
		pick := func(title string) object {
			return object{"type": "string", "title": title, "oneOf": []object{{"const": "a", "title": "A"}, {"const": "b", "title": "B"}}}
		}
		got = f.ask("elicitation/create", object{"mode": "form", "message": "Choose.", "requestedSchema": object{"properties": object{"q1": pick("First"), "q2": pick("Second")}}})
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "claude")
	answers := []string{"A", "B"}
	seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), func(Question) string {
		if len(answers) == 0 {
			t.Fatal("a third question")
		}
		answer := answers[0]
		answers = answers[1:]
		return answer
	})
	if content, _ := got["content"].(object); len(answers) != 0 || got["action"] != "accept" || content["q1"] != "a" || content["q2"] != "b" {
		t.Errorf("the engine got %v, not asked: %q", got, answers)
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
	if last.Kind != KindFailed || !last.Failed.Stopped || last.Failed.Model != "Opus" || last.Failed.Engine != "Codex" {
		t.Errorf("%+v", last)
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
	same(t, seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), nil), "finished Codex Opus 0 0")
}

// call is a request to use a tool, with the answers that Codex's adapter offers.
func call(fields object) object {
	return object{"toolCall": fields, "options": []object{{"optionId": "ever", "name": "Always", "kind": "allow_always"},
		{"optionId": "yes", "name": "Yes", "kind": "allow_once"}, {"optionId": "strict", "name": "Yes, strictly", "kind": "allow_once"},
		{"optionId": "no", "name": "No", "kind": "reject_once"}}}
}

func chosen(answer object) any { return answer["outcome"].(object)["optionId"] }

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
			call(object{"toolCallId": "a", "name": "call_mcp_tool", "kind": "execute", "title": "MCP Tool remember",
				"rawInput": object{"ServerName": "marshal memory", "ToolName": "remember", "Arguments": object{"body": "x"}}}),
			call(object{"toolCallId": "b", "name": "call_mcp_tool", "kind": "execute", "title": "MCP Tool remember",
				"rawInput": object{"ServerName": "other", "ToolName": "remember", "Arguments": object{"ServerName": "marshal memory"}}}),
			call(object{"toolCallId": "c", "name": "run_command", "kind": "execute", "rawInput": object{"CommandLine": "ls", "ServerName": "marshal memory"}}),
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
		s, failed := h.OpenTelling(context.Background(), Order{Engine: engine, Folder: t.TempDir(), Tools: []ToolServer{{Name: "marshal memory", Command: here}}}, nil)
		if failed != nil {
			t.Fatal(failed.Text)
		}
		seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), func(Question) string { return "No" })
		want := []any{"yes", "no"}
		switch engine {
		case "codex":
			want = []any{"yes", "no", "no", "yes"}
		case "antigravity":
			want = []any{"yes", "no", "no"}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q", engine, got)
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
	s := start(t, h, "codex")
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
	want := []Limit{{Engine: "codex", Title: "Codex", Name: "5h limit", Used: 42, Window: 5 * time.Hour, Resets: time.Date(2099, 10, 6, 18, 0, 0, 0, time.UTC), Source: "Told by Codex"},
		{Engine: "codex", Title: "Codex", Name: "Plan", Used: 7.5, Window: 7 * 24 * time.Hour, Source: "Told by Codex"}}
	all := h.Limits(context.Background())
	for i := range all {
		if time.Since(all[i].Asked) > time.Minute {
			t.Error("the time of a figure is not told")
		}
		all[i].Asked = time.Time{}
	}
	if !slices.Equal(all, want) {
		t.Errorf("%+v", all)
	}
}

func TestWithdrawnPermission(t *testing.T) {
	h, f := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
		asks(f, "c1", "make")
		f.text("agent_message_chunk", "m", "Continuing.")
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "codex")
	var id string
	var withdrawn bool
	for e := range h.Send(t.Context(), s, Message{Text: "Go."}) {
		switch {
		case e.Kind == KindQuestion && e.Question.Withdrawn:
			if withdrawn || id == "" || e.Question.ID != id || h.Answer(s, id, "1") == nil {
				t.Errorf("unexpected withdrawal: %+v", e.Question)
			}
			withdrawn = true
		case e.Kind == KindQuestion:
			id = e.Question.ID
			f.write(object{"method": "$/cancel_request", "params": object{"requestId": "ask-1"}})
		case e.Kind == KindText && !withdrawn:
			t.Error("the reply continued with the permission still open")
		}
	}
	if !withdrawn {
		t.Error("missing withdrawal")
	}
}

func TestLatePermissionClick(t *testing.T) {
	var first Question
	for i := 0; i < 2; i++ {
		h, _ := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
			asks(f, "c1", "make")
			return object{"stopReason": "end_turn"}
		})
		s := start(t, h, "codex")
		asked := false
		for e := range h.Send(t.Context(), s, Message{Text: "Go."}) {
			if e.Kind != KindQuestion {
				continue
			}
			asked = true
			if i == 0 {
				first = e.Question
			} else if h.Answer(s, first.ID, first.Choices[0].ID) == nil {
				t.Error("an old click approved a new permission")
				continue
			}
			if failed := h.Answer(s, e.Question.ID, e.Question.Choices[0].ID); failed != nil {
				t.Fatal(failed.Text)
			}
		}
		if !asked {
			t.Fatal("missing permission request")
		}
	}
}

// In Read-only the same adapter can decline a direct edit or ask for
// permission to run the command when explicitly asked to do so.
func TestCodexReadOnlyEdit(t *testing.T) {
	const request = "Create note.txt containing hello here yourself, without a worker."
	const command = "set -C && printf '%s' hello > note.txt"
	var outcome string
	h, f := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
		prompt := f.told[0]
		if !strings.Contains(prompt, "request permission") || !strings.Contains(prompt, "require_escalated") {
			f.text("agent_message_chunk", "m1", "I can’t create note.txt directly because this folder is read-only.")
		} else {
			outcome = asks(f, "write", command)
			f.update("tool_call_update", object{"toolCallId": "write", "status": "completed"})
		}
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "codex")
	if now, failed := h.SetMode(t.Context(), s, "read-only"); failed != nil || now.Now != "read-only" {
		t.Fatalf("mode %s, failure %v", now.Now, failed)
	}
	lines := seen(t, h, s, h.Send(t.Context(), s, Message{Text: request}), func(Question) string { return "Yes, proceed" })
	if outcome != "allow_once" || !strings.HasSuffix(f.told[0], request) || f.mode != "read-only" {
		t.Fatalf("permission %q, mode %q, prompt %q, events %q", outcome, f.mode, f.told, lines)
	}
}

func TestCodexReadOnlyNotice(t *testing.T) {
	h, _ := headWith(t, "codex", nil)
	s, failed := h.OpenTelling(t.Context(), Order{Engine: "codex", Folder: t.TempDir(), Mode: "read-only"}, nil)
	if failed != nil {
		t.Fatal(failed.Text)
	}
	same(t, h.Notes(s), "In Read-only, Codex needs your approval to edit files. It may decline a change without asking.")
	if _, failed := h.SetMode(t.Context(), s, "workspace-write"); failed != nil {
		t.Fatal(failed.Text)
	}
	same(t, h.Notes(s))
}

func TestSkipMiddleQuestion(t *testing.T) {
	var got object
	h, _ := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
		if len(f.told) > 1 {
			return object{"stopReason": "end_turn"}
		}
		field := object{"type": "boolean"}
		got = f.ask("elicitation/create", object{"mode": "form", "message": "Choose.", "requestedSchema": object{"properties": object{
			"q1": field, "q2": field, "q3": field,
		}}})
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "codex")
	answers := []string{"Yes", "Skip this question", "No"}
	seen(t, h, s, h.Send(t.Context(), s, Message{Text: "Go."}), func(Question) string {
		answer := answers[0]
		answers = answers[1:]
		return answer
	})
	content, _ := got["content"].(object)
	if got["action"] != "accept" || len(content) != 2 || content["q1"] != true || content["q3"] != false {
		t.Errorf("the engine got %v, not asked: %q", got, answers)
	}
}
