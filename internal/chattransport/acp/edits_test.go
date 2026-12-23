package acp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// The shapes are those that the Codex adapter 2.17.0 sent in a recorded run: no
// rawInput in the request, and a diff only in the start of the call.
func TestFileChangeWithoutInput(t *testing.T) {
	a := newAgent(canBoth)
	s := opened(t, a, Options{Name: "Codex"})
	send(t, s, "m1")
	p := a.current()
	eventually(t, "no prompt", func() bool { return p.id() != "" })
	show := func(id, path string) {
		p.update(object{"sessionUpdate": "tool_call", "toolCallId": id, "kind": "edit", "title": "Editing files", "status": "in_progress",
			"content":   []object{{"type": "diff", "path": path, "oldText": "one\ntwo\n", "newText": "one\n2\n", "_meta": object{"kind": "update"}}},
			"locations": []object{{"path": path}}})
		p.ask(object{"toolCallId": id, "title": "Edit files", "kind": "edit", "status": "pending", "locations": []object{{"path": path}}},
			[]object{{"optionId": "y", "kind": "allow_once", "name": "Yes"}, {"optionId": "n", "kind": "reject_once", "name": "No"}})
	}
	until := func(what string, match func(chattransport.Observation) bool) chattransport.Observation {
		for {
			if o := next(t, s); match(o) {
				return o
			}
		}
	}
	diff := func(o chattransport.Observation) bool {
		return o.Event != nil && o.Event.Kind == chattransport.EventDiff
	}

	show("f1", "/project/a.go")
	asked := until("the card", func(o chattransport.Observation) bool {
		if diff(o) {
			t.Errorf("a change that waits counts as made: %s", o.Event.Output)
		}
		return o.Ask != nil
	})
	var input struct {
		File    string `json:"file_path"`
		Changes []struct{ Path, Diff string }
	}
	if err := json.Unmarshal(asked.Ask.Input, &input); err != nil || input.File != "/project/a.go" || len(input.Changes) != 1 || !strings.Contains(input.Changes[0].Diff, "-two\n+2\n") {
		t.Errorf("the request: %s", asked.Ask.Input)
	}
	if asked.Ask.Summary != "update /project/a.go" {
		t.Errorf("its line: %q", asked.Ask.Summary)
	}
	p.update(object{"sessionUpdate": "tool_call_update", "toolCallId": "f1", "kind": "edit", "status": "completed"})
	if o := until("the diff of the turn", diff); o.Turn != "m1" || !strings.Contains(o.Event.Output, "+++ b/") || !strings.Contains(o.Event.Output, "-two\n+2\n") {
		t.Errorf("the diff of the turn: %+v", o.Event)
	}
	if o := until("the end", func(o chattransport.Observation) bool {
		return o.Event != nil && o.Event.Kind == chattransport.EventToolResult
	}); !strings.Contains(o.Event.Output, "-two\n+2\n") || o.Event.IsError {
		t.Errorf("under the call: %+v", o.Event)
	}

	// The process ends while the owner has not answered: nothing was made.
	show("f2", "/project/b.go")
	until("the second card", func(o chattransport.Observation) bool { return o.Ask != nil })
	p.end()
	until("the exit", func(o chattransport.Observation) bool {
		if diff(o) {
			t.Errorf("after the process ended: %s", o.Event.Output)
		}
		return o.Event != nil && o.Event.Kind == chattransport.EventExit
	})
}

func TestOutputInMeta(t *testing.T) {
	a := newAgent(canBoth)
	s := opened(t, a, Options{Name: "Codex"})
	send(t, s, "m1")
	p := a.current()
	eventually(t, "no prompt", func() bool { return p.id() != "" })
	for _, c := range []struct {
		status, key string
		code        any
		text        string
	}{
		{"failed", "terminal_output_delta", 1, "exit code 1: one two"},
		{"completed", "terminal_output", 0, "one two"},
		{"failed", "terminal_output_delta", nil, "one two"},
	} {
		id := c.status + c.key + c.text
		p.update(object{"sessionUpdate": "tool_call", "toolCallId": id, "title": "go test", "kind": "execute", "status": "in_progress", "rawInput": object{"command": "go test"}})
		p.update(object{"sessionUpdate": "tool_call_update", "toolCallId": id, "_meta": object{c.key: object{"data": "one\n", "terminal_id": id}}})
		p.update(object{"sessionUpdate": "tool_call_update", "toolCallId": id, "status": c.status, "_meta": object{
			c.key: object{"data": "two\n", "terminal_id": id}, "terminal_exit": object{"exit_code": c.code, "signal": nil, "terminal_id": id}}})
		for {
			o := next(t, s)
			if o.Event == nil || o.Event.Kind != chattransport.EventToolResult {
				continue
			}
			if o.Event.Output != "one\ntwo\n" || strings.Join(strings.Fields(o.Event.Text), " ") != c.text || o.Event.IsError != (c.status == "failed") {
				t.Errorf("%+v: %+v", c, o.Event)
			}
			break
		}
	}
}

func TestDiffText(t *testing.T) {
	for _, c := range []struct{ old, now, want string }{
		{"", "x\n", "@@ -0,0 +1,1 @@\n+x\n"},
		{"x\n", "", "@@ -1,1 +0,0 @@\n-x\n"},
		{"same\n", "same\n", ""},
		{"1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n", "1\n2\n3\nfour\n5\n6\n7\n8\n9\n10\n11\n12\n13\n",
			"@@ -1,7 +1,7 @@\n 1\n 2\n 3\n-4\n+four\n 5\n 6\n 7\n@@ -10,3 +10,4 @@\n 10\n 11\n 12\n+13\n"},
	} {
		if got := diffText(c.old, c.now); got != c.want {
			t.Errorf("%q -> %q:\n%s", c.old, c.now, got)
		}
	}
}
