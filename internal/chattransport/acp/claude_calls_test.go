package acp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
)

func claudeSteps(t *testing.T, turns string) *claudeTalk {
	t.Helper()
	s, err := acptest.Read([]byte(`{"about": "Calls in the order of the adapter.", "turns": ` + turns + `}`))
	if err != nil {
		t.Fatal(err)
	}
	return claudeWith(t, ClaudeOptions{}, &acptest.Runner{Face: acptest.Claude, Scenarios: []acptest.Scenario{s}}).start()
}

func (c *claudeTalk) events(kind chattransport.EventKind) (all []chattransport.Event) {
	for _, o := range c.seen {
		if o.Event != nil && o.Event.Kind == kind {
			all = append(all, *o.Event)
		}
	}
	return all
}

// Claude Code reports a call before it has an input. Its line comes once, and
// says what the tool does.
func TestClaudeCallSaysWhatItDoes(t *testing.T) {
	c := claudeSteps(t, `[{"steps": [
		{"say": "I look."},
		{"tool": {"name": "Bash", "input": {"command": "make check"}, "output": "ALPHA\nBETA", "ask": true}},
		{"tool": {"name": "Read", "input": {"file_path": "a.go"}, "output": "x"}},
		{"tool": {"name": "Write", "input": {"file_path": "b.go", "content": "y"}, "output": "written"}},
		{"tool": {"name": "Bash", "input": {"command": "false"}, "output": "Exit code 1\nno", "fails": true}},
		{"tool": {"name": "ExitPlanMode", "output": "ok"}},
		{"say": "Done."}]}]`)
	c.say("1")
	c.decide(c.asks().Ask, true)
	c.ended()
	var lines []string
	for _, e := range c.events(chattransport.EventToolUse) {
		lines = append(lines, strings.TrimSpace(e.ToolName+" "+e.ToolInput)+"|"+e.Detail)
	}
	want := []string{"Bash make check|make check", "Read a.go|a.go", "Write b.go|b.go", "Bash false|false", "ExitPlanMode|"}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("the lines:\n%s", strings.Join(lines, "\n"))
	}
	results := c.events(chattransport.EventToolResult)
	if len(results) != 5 || results[0].Output != "ALPHA\nBETA" || results[3].Output != "Exit code 1\nno" {
		t.Errorf("the outputs: %+v", results)
	}
	var order []string
	for _, o := range c.seen {
		if o.Event != nil && (o.Event.Kind == chattransport.EventText || o.Event.Kind == chattransport.EventToolUse || o.Event.Kind == chattransport.EventToolResult) {
			order = append(order, string(o.Event.Kind))
		}
	}
	if got := strings.Join(order, " "); got != "text"+strings.Repeat(" tool_use tool_result", 5)+" text" {
		t.Errorf("the order: %s", got)
	}
}

// A request to change a file has the change, and the agent's own input as it is.
func TestClaudeEditShowsTheChange(t *testing.T) {
	c := claudeSteps(t, `[{"steps": [{"tool": {"name": "Edit", "input": {"file_path": "README.md", "old_string": "# Demo", "new_string": "# Changed", "replace_all": false}, "ask": true}}]}]`)
	c.say("1")
	ask := c.asks().Ask
	var in struct {
		File    string `json:"file_path"`
		Old     string `json:"old_string"`
		Changes []struct{ Path, Diff string }
	}
	if err := json.Unmarshal(ask.Input, &in); err != nil || in.File != "README.md" || in.Old != "# Demo" || len(in.Changes) != 1 ||
		in.Changes[0].Path != "README.md" || !strings.Contains(in.Changes[0].Diff, "-# Demo\n+# Changed\n") {
		t.Errorf("the request: %s", ask.Input)
	}
	c.decide(ask, false)
	c.ended()
}

// A tool without parameters asks with an empty input, and not with the fields of
// the protocol.
func TestClaudeAsksForAToolWithoutInput(t *testing.T) {
	c := claudeSteps(t, `[{"steps": [{"tool": {"name": "demo_ping", "server": "demo", "ask": true}}]}]`)
	c.say("1")
	ask := c.asks().Ask
	if string(ask.Input) != "{}" || ask.ToolName != "mcp__demo__demo_ping" {
		t.Errorf("the request: %s %s", ask.ToolName, ask.Input)
	}
	c.decide(ask, true)
	c.ended()
}

// Claude Code ends a stopped call with a sentence meant for its model.
func TestClaudeStoppedCall(t *testing.T) {
	a := newAgent(canBoth)
	s := opened(t, a, Options{Name: "Claude Code", Provider: "claude"})
	send(t, s, "m1")
	p := a.current()
	eventually(t, "no prompt", func() bool { return p.id() != "" })
	const said = "```\nThe user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file).\n```"
	show := func(id string) {
		p.update(object{"sessionUpdate": "tool_call", "toolCallId": id, "name": "Bash", "kind": "execute", "title": "Terminal", "status": "pending", "rawInput": object{}, "content": []object{}})
		p.update(object{"sessionUpdate": "tool_call_update", "toolCallId": id, "title": "sleep 90", "rawInput": object{"command": "sleep 90"}})
	}
	end := func(id string) chattransport.Event {
		p.update(object{"sessionUpdate": "tool_call_update", "toolCallId": id, "status": "failed", "content": []object{{"type": "content", "content": object{"type": "text", "text": said}}}})
		for {
			if o := next(t, s); o.Event != nil && o.Event.Kind == chattransport.EventToolResult {
				return *o.Event
			}
		}
	}
	show("c1")
	if e := end("c1"); !strings.HasPrefix(e.Text, "The user doesn't want") || strings.Contains(e.Output, "```") {
		t.Errorf("without a stop the words stay, without the marks: %+v", e)
	}
	show("c2")
	if err := s.Interrupt(t.Context(), "m1"); err != nil {
		t.Fatal(err)
	}
	if e := end("c2"); e.Text != claudeStoppedCall || e.Output != "" {
		t.Errorf("after the stop: %+v", e)
	}
}

func TestUnfenced(t *testing.T) {
	for in, want := range map[string]string{
		"```\na\nb\n```":                  "a\nb",
		"```console\na\n```":              "a",
		"````\n```go\nx\n```\n````":       "```go\nx\n```",
		"```go\na\n```\nand\n```\nb\n```": "```go\na\n```\nand\n```\nb\n```",
		"plain":                           "plain",
		"```":                             "```",
		"```\nopen":                       "```\nopen",
	} {
		if got := unfenced(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// With some modes Claude Code goes on to another model. The conversation says so;
// it says nothing about a choice of the owner, or about the agent's facts at the
// start.
func TestClaudeSaysThatTheModelChanged(t *testing.T) {
	a := newAgent(canBoth)
	a.options = synthOptions("m1", "low", "ask")
	s := opened(t, a, Options{Name: "Claude Code", Provider: "claude"})
	report := func(model string) {
		a.current().update(object{"sessionUpdate": "config_option_update", "configOptions": synthOptions(model, "low", "auto")})
	}
	if err := s.Configure(timeout(t, patience), chattransport.Choice{Option: chattransport.OptionModel, Value: "m2"}); err != nil {
		t.Fatal(err)
	}
	report("m2")
	report("m3")
	for {
		o := next(t, s)
		if o.Event == nil || o.Event.Kind != chattransport.EventError {
			continue
		}
		if o.Event.Text != "The model changed: Two → Three" || o.Event.Note != chattransport.NoteModel || o.Event.IsError {
			t.Errorf("the line: %+v", o.Event)
		}
		return
	}
}
