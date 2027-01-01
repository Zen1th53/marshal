package engines

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

// What a command printed and why it failed, the list of what there is to do, helpers
// and new tries.
func TestSteps(t *testing.T) {
	h, _ := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
		f.update("plan", object{"entries": []object{{"content": "Look", "status": "completed"}, {"content": "Change", "status": "in_progress"}, {"content": "Test", "status": "pending"}}})
		f.update("tool_call", object{"toolCallId": "c1", "kind": "execute", "title": "Run", "status": "in_progress", "rawInput": object{"command": "go test"}})
		f.update("tool_call_update", object{"toolCallId": "c1", "_meta": object{"terminal_output_delta": object{"data": "FAIL one\n"}}})
		f.update("tool_call_update", object{"toolCallId": "c1", "status": "failed", "rawOutput": object{"exit_code": 1}, "_meta": object{"terminal_output_delta": object{"data": "token=abc"}}})
		f.update("session_info_update", object{"_meta": object{"codex": object{"error": object{"message": "stream lost", "willRetry": true}}}})
		f.update("tool_call", object{"toolCallId": "c2", "title": "spawnAgent", "status": "completed", "rawInput": object{"prompt": "Read all", "receiverThreadIds": []string{}}})
		f.text("agent_message_chunk", "m1", "Done.")
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "codex")
	var got []Event
	for e := range h.Send(context.Background(), s, Message{Text: "Go.", Steps: true}) {
		got = append(got, e)
	}
	find := func(match func(Event) bool) Event {
		t.Helper()
		i := slices.IndexFunc(got, match)
		if i < 0 {
			t.Fatalf("missing in %+v", got)
		}
		return got[i]
	}
	todo := find(func(e Event) bool { return e.Kind == KindTodo }).Todo
	if !slices.Equal(todo, []TodoStep{{"Look", Done}, {"Change", Started}, {"Test", Waiting}}) {
		t.Errorf("%+v", todo)
	}
	if a := find(func(e Event) bool { return e.Activity.State == Broken }).Activity; a.Output != "FAIL one\ntoken=(hidden)" || a.Why != "It ended with exit code 1." {
		t.Errorf("%+v", a)
	}
	if again := find(func(e Event) bool { return e.Kind == KindRetry }); again.Retry != "stream lost" {
		t.Errorf("%+v", again)
	}
	if a := find(func(e Event) bool { return e.Activity.ID == "c2" }).Activity; !a.Helper || a.Title != "Give a helper work: Read all" {
		t.Errorf("%+v", a)
	}
	// Who did not ask for the new kinds does not get them.
	for e := range h.Send(context.Background(), s, Message{Text: "Go."}) {
		if e.Kind == KindTodo || e.Kind == KindRetry || e.Kind == KindQuiet {
			t.Errorf("%+v", e)
		}
	}
}

// What a helper of Claude Code does is marked with it.
func TestHelper(t *testing.T) {
	h, _ := headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
		meta := func(tool, parent string) object {
			return object{"claudeCode": object{"toolName": tool, "parentToolUseId": parent}}
		}
		f.update("tool_call", object{"toolCallId": "h1", "title": "Look around", "status": "pending", "rawInput": object{"prompt": "x"}, "_meta": meta("Agent", "")})
		f.update("tool_call", object{"toolCallId": "c1", "title": "Read", "kind": "read", "status": "completed", "rawInput": object{"file_path": "/a"}, "_meta": meta("Read", "h1")})
		f.update("tool_call_update", object{"toolCallId": "h1", "status": "failed", "content": []object{{"type": "content", "content": object{"type": "text", "text": "```\nNo such helper\n```"}}}})
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "claude")
	var helper, inner Activity
	for e := range h.Send(context.Background(), s, Message{Text: "Go."}) {
		switch e.Activity.ID {
		case "h1":
			helper = e.Activity
		case "c1":
			inner = e.Activity
		}
	}
	if !helper.Helper || helper.Why != "No such helper" || helper.Output != "" || inner.Helper || inner.Of != "h1" {
		t.Errorf("%+v, %+v", helper, inner)
	}
}

// What a call is about is not what it printed, nor why it ended.
func TestSilentCall(t *testing.T) {
	h, _ := headWith(t, "claude", func(f *fake, stop <-chan struct{}) object {
		about := []object{{"type": "content", "content": object{"type": "text", "text": "Tidy up"}}}
		f.update("tool_call", object{"toolCallId": "c1", "title": "true", "kind": "execute", "status": "pending", "rawInput": object{"command": "true"}, "content": about})
		f.update("tool_call_update", object{"toolCallId": "c1", "status": "completed"})
		f.update("tool_call", object{"toolCallId": "h1", "title": "Look", "status": "pending", "rawInput": object{"prompt": "Tidy up"}, "content": about, "_meta": object{"claudeCode": object{"toolName": "Agent"}}})
		<-stop
		return object{"stopReason": "cancelled"}
	})
	s := start(t, h, "claude")
	for e := range h.Send(context.Background(), s, Message{Text: "Go."}) {
		if e.Activity.Output != "" || e.Activity.Why != "" {
			t.Errorf("%+v", e.Activity)
		}
		if e.Activity.ID == "h1" && e.Activity.State == Started {
			h.Cancel(s)
		}
	}
}

// An earlier conversation goes on, is copied, or is told to be gone.
func TestEarlier(t *testing.T) {
	h, _ := headWith(t, "claude", nil)
	var last *fake
	refuse := map[string]object{}
	anew(h, "claude", func(f *fake) { last, f.refuse = f, refuse })
	folder := t.TempDir()
	open := func(o Order) (Session, *Failure) {
		o.Engine, o.Folder = "claude", folder
		return h.OpenTelling(context.Background(), o, nil)
	}
	s, failed := open(Order{Resume: "e1", Services: true})
	if failed != nil || h.EngineID(s) != "e1" || !slices.Contains(last.methods, "session/resume") || last.opened["sessionId"] != "e1" {
		t.Fatalf("%+v, %q, %v", failed, last.methods, last.opened)
	}
	values := map[string]string{}
	for _, entry := range last.env {
		name, value, _ := strings.Cut(entry, "=")
		values[name] = value // the last one counts
	}
	if values["ENABLE_CLAUDEAI_MCP_SERVERS"] != "true" {
		t.Error("the services of the account are not on")
	}
	if s, failed = open(Order{Resume: "e1", Copy: true}); failed != nil || h.EngineID(s) != "s1" || !slices.Contains(last.methods, "session/fork") {
		t.Errorf("%+v, %q", failed, last.methods)
	}
	talks, more, failed := h.Talks(context.Background(), "claude", "", folder)
	if failed != nil || more || len(talks) != 2 || talks[0].ID != "e1" || talks[0].Title != "Fix the test" || talks[0].At.Year() != 2026 || talks[1].Title != "Without a title" {
		t.Errorf("%+v, %+v", talks, failed)
	}
	refuse["session/resume"] = object{"code": -32002, "message": "Resource not found"}
	if _, failed = open(Order{Resume: "e9"}); failed == nil || !failed.Gone || slices.Contains(last.methods, "session/new") {
		t.Errorf("%+v, %q", failed, last.methods)
	}
}

func TestFunctions(t *testing.T) {
	h, f := headWith(t, "codex", nil)
	s := start(t, h, "codex")
	f.update("available_commands_update", object{"availableCommands": []object{{"name": "review", "description": "Look at the changes", "input": object{"hint": "what to look at"}}, {"name": "$draw", "description": "A skill"}}})
	h.Limits(context.Background()) // its answer comes after the list
	want := []Function{{Name: "review", About: "Look at the changes", Asks: "what to look at", Text: "/review"}, {Name: "draw", About: "A skill", Text: "$draw"}}
	if got := h.Functions(s); !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
}

// A command that prints nothing for long is told once.
func TestQuiet(t *testing.T) {
	h, _ := headWith(t, "codex", func(f *fake, stop <-chan struct{}) object {
		f.update("tool_call", object{"toolCallId": "c1", "kind": "execute", "title": "Run", "status": "in_progress", "rawInput": object{"command": "read x"}})
		<-stop
		return object{"stopReason": "cancelled"}
	})
	h.reach.quiet = 20 * time.Millisecond
	s := start(t, h, "codex")
	for e := range h.Send(context.Background(), s, Message{Text: "Go.", Steps: true}) {
		if e.Kind == KindQuiet {
			if e.Quiet.Activity != "c1" || e.Quiet.Title != "Run read x" || e.Quiet.For < 20*time.Millisecond {
				t.Errorf("%+v", e.Quiet)
			}
			h.Cancel(s)
			return
		}
	}
	t.Error("it was not told")
}

// A message goes into a running reply, and is refused when none runs.
func TestAdd(t *testing.T) {
	finish := make(chan struct{})
	h, f := headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
		<-finish
		return object{"stopReason": "end_turn"}
	})
	f.steers = "injected"
	s := start(t, h, "claude")
	if failed := h.Add(context.Background(), s, Message{Text: "Also b."}); failed == nil {
		t.Error("it was taken although nothing runs")
	}
	reply := h.Send(context.Background(), s, Message{Text: "Do a."})
	if failed := h.Add(context.Background(), s, Message{Text: "Also b."}); failed != nil {
		t.Error(failed.Text)
	}
	f.mu.Lock()
	f.steers = "promptRequired"
	f.mu.Unlock()
	if failed := h.Add(context.Background(), s, Message{Text: "And c."}); failed == nil || failed.Uncertain {
		t.Error("it counts as taken although the engine had ended")
	}
	f.mu.Lock()
	f.steers = ""
	f.mu.Unlock()
	if failed := h.Add(t.Context(), s, Message{Text: "And d."}); failed == nil || !failed.Uncertain {
		t.Error("a missing outcome counts as a decision")
	}
	close(finish)
	for range reply {
	}
	same(t, f.told, "Do a.", "added: Also b.", "added: And c.", "added: And d.")
}

func TestAddWithoutConfirmation(t *testing.T) {
	h, f := headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
		<-f.reached
		_ = f.say.Close()
		return nil
	})
	f.silent, f.reached = "_session/steering", make(chan struct{})
	s := start(t, h, "claude")
	reply := h.Send(t.Context(), s, Message{Text: "Do a."})
	if failed := h.Add(t.Context(), s, Message{Text: "Also b."}); failed == nil || !failed.Uncertain || failed.Text == "" {
		t.Errorf("lost confirmation: %+v", failed)
	}
	for range reply {
	}
}

func TestActiveHelpers(t *testing.T) {
	next := make(chan struct{})
	h, _ := headWith(t, "claude", func(f *fake, stop <-chan struct{}) object {
		for _, call := range []struct{ id, name, parent, status string }{
			{"h", "Agent", "", "pending"},
			{"a", "Read", "h", "pending"},
			{"h", "Agent", "", "completed"},
			{"b", "Read", "h", "pending"},
			{"a", "Read", "h", "completed"},
			{"b", "Read", "h", "completed"},
			{"c", "Read", "h", "pending"},
		} {
			kind := "tool_call"
			if call.status == "completed" {
				kind = "tool_call_update"
			}
			f.update(kind, object{"toolCallId": call.id, "title": call.name, "status": call.status, "rawInput": object{"file_path": "/a", "prompt": "Read"}, "_meta": object{"claudeCode": object{"toolName": call.name, "parentToolUseId": call.parent}}})
			select {
			case <-next:
			case <-stop:
				return object{"stopReason": "cancelled"}
			}
		}
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "claude")
	want := []int{1, 1, 1, 1, 1, 0, 1, 0}
	for e := range h.Send(t.Context(), s, Message{Text: "Go."}) {
		if e.Kind != KindActivity {
			continue
		}
		if len(want) == 0 || h.ActiveHelpers() != want[0] {
			t.Fatalf("%+v: %d helpers, remaining counts %v", e.Activity, h.ActiveHelpers(), want)
		}
		want = want[1:]
		if len(want) > 1 {
			next <- struct{}{}
		} else if len(want) == 1 {
			close(next)
		}
	}
	if len(want) != 0 || h.ActiveHelpers() != 0 {
		t.Fatalf("after reply: %d helpers, missing %v", h.ActiveHelpers(), want)
	}
}
