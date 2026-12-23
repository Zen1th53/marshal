package driver

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// Every tool of every worker's CLI has plain words on the lane.
func TestToolStepWords(t *testing.T) {
	type in = map[string]any
	for _, c := range []struct {
		name  string
		input in
		want  string
	}{
		// Claude
		{"Bash", in{"command": "go test ./..."}, "running go test ./..."},
		{"Bash", nil, "running a command"},
		{"Edit", in{"file_path": "/work/src/composer.go"}, "editing composer.go"},
		{"MultiEdit", in{"file_path": "a/b.go"}, "editing b.go"},
		{"Write", in{"file_path": "b.go"}, "editing b.go"},
		{"NotebookEdit", in{"notebook_path": "x/n.ipynb"}, "editing n.ipynb"},
		{"Read", in{"file_path": "x/y.md"}, "reading y.md"},
		{"Grep", in{"pattern": "func main"}, "searching func main"},
		{"Glob", in{"pattern": "**/*.go"}, "searching **/*.go"},
		{"LS", in{"path": "x"}, "searching the files"},
		{"WebSearch", in{"query": "synthetic"}, "searching the web"},
		{"WebFetch", in{"url": "https://example.com"}, "reading a web page"},
		{"Task", in{"description": "look"}, "running a sub-agent"},
		{"Agent", nil, "running a sub-agent"},
		// Codex
		{"command_execution", in{"command": "bash -lc 'ls -la'"}, "running ls -la"},
		{"web_search", nil, "searching the web"},
		// OpenCode
		{"apply_patch", nil, "editing a file"},
		{"patch", in{"filePath": "x/z.go"}, "editing z.go"},
		{"list", nil, "searching the files"},
		// Antigravity
		{"run_command", in{"CommandLine": "make"}, "running make"},
		{"write_to_file", in{"TargetFile": "x/w.go"}, "editing w.go"},
		{"replace_file_content", in{"TargetFile": "x/r.go"}, "editing r.go"},
		{"multi_replace_file_content", in{"TargetFile": "x/m.go"}, "editing m.go"},
		{"view_file", in{"AbsolutePath": "/x/v.go"}, "reading v.go"},
		{"list_dir", nil, "searching the files"},
		{"grep_search", in{"Query": "needle"}, "searching needle"},
		{"find_by_name", in{"Pattern": "*.md"}, "searching *.md"},
		{"search_web", nil, "searching the web"},
		{"read_url_content", nil, "reading a web page"},
		// Paths of Windows, and tools Marshal does not know.
		{"Edit", in{"file_path": `C:\work\src\composer.go`}, "editing composer.go"},
		{"Read", nil, "reading a file"},
		{"mcp__board__add_note", nil, "using mcp  board  add note"},
		{"", nil, "using a tool"},
	} {
		s := toolStep(c.name, c.input)
		want := c.want
		if c.name == "mcp__board__add_note" {
			want = "using mcp board add note" // the lane folds spaces
		}
		if got := s.words(s.verb); got != want {
			t.Errorf("%s %v: %q, want %q", c.name, c.input, got, want)
		}
		if s.past == "" || s.past == s.verb && s.verb != "read" {
			t.Errorf("%s: no word for a step that is over: %q", c.name, s.past)
		}
	}
}

// The lane shows the command itself: neither the shell around it nor the step
// into the worktree.
func TestPlainCommand(t *testing.T) {
	for _, c := range []struct{ command, want string }{
		{"go test ./...", "go test ./..."},
		{"  go vet  ", "go vet"},
		{"/bin/zsh -lc 'go test ./...'", "go test ./..."},
		{"bash -c ls", "ls"},
		{"/usr/bin/bash -lc \"echo \\\"hi\\\" \\$HOME\"", `echo "hi" $HOME`},
		{`sh -c 'echo '\''one two'\'''`, "echo 'one two'"},
		{`bash -lc 'echo '"'"'x'"'"''`, "echo 'x'"},
		{"bash -lc 'cd /work/tree && go build ./...'", "go build ./..."},
		{"cd '/work/a tree' && make", "make"},
		{`cd "/work/a tree" && make && cd x && ls`, "make && cd x && ls"},
		{"cd /work/tree; ls", "cd /work/tree; ls"},
		{"bash script.sh", "bash script.sh"},
		{"bash -lc 'line one\nline two'", "line one\nline two"},
		{"", ""},
	} {
		if got := plainCommand(c.command); got != c.want {
			t.Errorf("%q: %q, want %q", c.command, got, c.want)
		}
	}
}

func activityOf(t *testing.T) (*WorkerActivity, func(lines ...string) marshal.LaneActivity) {
	t.Helper()
	a, now := &WorkerActivity{}, time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC)
	return a, func(lines ...string) marshal.LaneActivity {
		t.Helper()
		for _, line := range lines {
			if !json.Valid([]byte(line)) {
				t.Fatalf("a broken line in the test: %s", line)
			}
			a.Line(line, now)
		}
		return a.Now(now)
	}
}

// Of several steps at once the newest is shown, and the one before it comes
// back when that is over.
func TestWorkerActivityParallelSteps(t *testing.T) {
	_, feed := activityOf(t)
	start := func(id, command string) string {
		return fmt.Sprintf(`{"type":"item.started","item":{"id":%q,"type":"command_execution","command":%q}}`, id, command)
	}
	end := func(id string) string {
		return fmt.Sprintf(`{"type":"item.completed","item":{"id":%q,"type":"command_execution","command":"x"}}`, id)
	}
	for _, step := range []struct{ line, want string }{
		{start("1", "make a"), "running make a"},
		{start("2", "make b"), "running make b"},
		{start("2", "make b"), "running make b"}, // told twice, counted once
		{end("2"), "running make a"},
		{start("3", "make c"), "running make c"},
		{end("1"), "running make c"},
		{end("3"), ""},
	} {
		if got := feed(step.line); got.Doing != step.want {
			t.Fatalf("after %s: %q, want %q", step.line, got.Doing, step.want)
		}
	}
}

func TestWorkerActivityFollowsAntigravity(t *testing.T) {
	_, feed := activityOf(t)
	step := func(index int, state, tool, parameters string) string {
		return fmt.Sprintf(`{"event":"step_update","step_update":{"step_index":%d,"state":%q,"step_type":"tool_call","tool_name":%q,"tool_info":{"parameters":%s}}}`, index, state, tool, parameters)
	}
	if got := feed(step(4, "ACTIVE", "run_command", `{"CommandLine":"make"}`)); got.Doing != "running make" || got.DoingSince == nil {
		t.Fatalf("active: %+v", got)
	}
	if got := feed(step(4, "DONE", "run_command", `{"CommandLine":"make"}`)); got.Doing != "" {
		t.Fatalf("done: %+v", got)
	}
	if got := feed(step(5, "ACTIVE", "view_file", `{"AbsolutePath":"/x/v.go"}`), step(5, "ERROR", "view_file", `{"AbsolutePath":"/x/v.go"}`)); got.Doing != "" {
		t.Fatalf("a failed step goes on: %+v", got)
	}
	// Its own text and the owner's are no steps.
	if got := feed(`{"event":"step_update","step_update":{"step_index":6,"state":"ACTIVE","step_type":"agent_response"}}`); got.Doing != "" {
		t.Fatalf("a reply is a step: %+v", got)
	}
	if got := feed(step(7, "ACTIVE", "run_command", `{"CommandLine":"make"}`), `{"event":"result","result":{"response":"ok"}}`); got.Doing != "" {
		t.Fatalf("a step outlived its turn: %+v", got)
	}
}

// OpenCode reports a tool only when it is over: the lane says what it did, until
// the next sign of work.
func TestWorkerActivityFollowsOpenCode(t *testing.T) {
	_, feed := activityOf(t)
	got := feed(`{"type":"tool_use","part":{"tool":"edit","state":{"status":"completed","input":{"filePath":"/x/a.go"}}}}`)
	if got.Doing != "edited a.go" || got.DoingSince != nil {
		t.Fatalf("after a tool: %+v", got)
	}
	if got = feed(`{"type":"text","part":{"text":"next"}}`); got.Doing != "" {
		t.Fatalf("after it went on: %+v", got)
	}
}

// A sub-agent in the background only starts with its call. It ends with the
// notice of its own.
func TestWorkerActivityBackgroundSubAgent(t *testing.T) {
	call := func(id string) string {
		return fmt.Sprintf(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":%q,"name":"Agent","input":{}}]}}`, id)
	}
	started := func(id string) string {
		return fmt.Sprintf(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":%q}]},"tool_use_result":{"isAsync":true,"status":"async_launched"}}`, id)
	}
	_, feed := activityOf(t)
	got := feed(call("c1"), `{"type":"system","subtype":"task_started","task_id":"k1","tool_use_id":"c1"}`, started("c1"), call("c2"), started("c2"))
	if got.Helpers != 2 || got.Doing != "" {
		t.Fatalf("both run in the background: %+v", got)
	}
	// One is named by its task, the other by its call.
	if got = feed(`{"type":"system","subtype":"task_notification","task_id":"k1","status":"completed"}`); got.Helpers != 1 {
		t.Fatalf("the first has ended: %+v", got)
	}
	if got = feed(`{"type":"system","subtype":"task_notification","task_id":"k2","tool_use_id":"c2"}`); got.Helpers != 0 {
		t.Fatalf("both have ended: %+v", got)
	}
}

// The second process of an attempt starts with nothing of the first.
func TestWorkerActivityResetForgets(t *testing.T) {
	a, feed := activityOf(t)
	got := feed(`{"type":"item.started","item":{"id":"1","type":"command_execution","command":"make"}}`,
		`{"type":"item.updated","item":{"id":"2","type":"todo_list","items":[{"text":"A","completed":false}]}}`,
		`{"type":"item.completed","item":{"id":"3","type":"collab_tool_call","agents_states":{"s1":{"status":"running"}}}}`,
		`{"type":"item.completed","item":{"id":"4","type":"error","message":"slow"}}`,
		`{"type":"system","subtype":"api_retry","retry_delay_ms":7000}`)
	if got.Doing == "" || got.TodoTotal != 1 || got.Helpers != 1 || got.Notice == "" || got.RetryAt == nil {
		t.Fatalf("before: %+v", got)
	}
	a.Reset()
	if got = feed(); got != (marshal.LaneActivity{}) {
		t.Fatalf("after: %+v", got)
	}
	// The same ID in the new process is a new step.
	if got = feed(`{"type":"item.started","item":{"id":"1","type":"command_execution","command":"ls"}}`); got.Doing != "running ls" {
		t.Fatalf("the new process: %+v", got)
	}
}
