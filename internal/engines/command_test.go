package engines

import (
	"strings"
	"testing"
)

// Codex can ask before sending a tool call. Only the display title drops the shell.
func TestCommandFactsCodex(t *testing.T) {
	const command = "/bin/bash -lc 'make'"
	h, _ := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
		f.update("tool_call", object{"toolCallId": "check", "name": "exec_command", "kind": "execute", "status": "in_progress", "title": "pwd", "rawInput": object{"command": "/bin/bash -lc pwd", "cwd": "/project"}})
		f.update("tool_call_update", object{"toolCallId": "check", "status": "completed", "_meta": object{"terminal_exit": object{"exit_code": 0, "signal": nil, "terminal_id": "check"}}})
		f.ask("session/request_permission", object{"toolCall": object{"toolCallId": "call7", "title": "make", "rawInput": object{"command": command, "cwd": "/project"}, "kind": "execute", "status": "pending"}, "options": []object{
			{"optionId": "allow_once", "name": "Yes, proceed", "kind": "allow_once"},
			{"optionId": "allow_for_session", "name": "Always", "kind": "allow_always"},
			{"optionId": "cancel", "name": "No", "kind": "reject_once"}}})
		f.update("tool_call_update", object{"toolCallId": "call7", "status": "failed", "_meta": object{"terminal_exit": object{"exit_code": 2, "signal": nil, "terminal_id": "call7"}}})
		f.update("tool_call", object{"toolCallId": "exec-1", "name": "exec_command", "kind": "read", "title": "List files in 'nonexistent-dir-xyz'", "status": "in_progress"})
		f.update("tool_call_update", object{"toolCallId": "exec-1", "status": "failed", "rawOutput": object{"exit_code": 2}})
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "codex")
	var states []string
	var about string
	for e := range h.Send(t.Context(), s, Message{Text: "Build it."}) {
		switch e.Kind {
		case KindActivity:
			a := e.Activity
			states = append(states, string(a.State))
			if a.ID == "check" {
				if a.Command != "/bin/bash -lc pwd" || a.State == Done && (a.Code == nil || *a.Code != 0) {
					t.Errorf("successful command: %+v", a)
				}
				continue
			}
			if a.State == Started && a.Code != nil || a.State == Broken && (a.Code == nil || *a.Code != 2) {
				t.Errorf("%s %s exit code %v", a.ID, a.State, a.Code)
			}
			if a.ID == "exec-1" {
				if a.Command != "" {
					t.Errorf("invented command %q", a.Command)
				}
				continue
			}
			if a.Command != command || a.Title != "Run make" {
				t.Errorf("command %q, title %q", a.Command, a.Title)
			}
		case KindQuestion:
			about = e.Question.About
			if failed := h.Answer(s, e.Question.ID, e.Question.Choices[0].ID); failed != nil {
				t.Fatal(failed.Text)
			}
		}
	}
	if about != "call7" {
		t.Errorf("permission about %q", about)
	}
	if strings.Join(states, ",") != "started,done,started,failed,started,failed" {
		t.Errorf("states %v", states)
	}
}

// The permission and updates from a denied Antigravity call share a toolCallId.
func TestCommandFactsAntigravity(t *testing.T) {
	h, _ := headWith(t, "antigravity", func(f *fake, _ <-chan struct{}) object {
		step := object{"toolCallId": "call_000003", "name": "run_command", "kind": "execute", "title": "touch denied.txt", "rawInput": object{"CommandLine": "touch denied.txt", "WaitMsBeforeAsync": 5000, "toolSummary": "Create denied.txt"}}
		step["status"] = "in_progress"
		f.update("tool_call", step)
		step["status"] = "pending"
		f.update("tool_call_update", step)
		f.ask("session/request_permission", object{"toolCall": step, "options": []object{{"optionId": "allow", "name": "Allow", "kind": "allow_once"}, {"optionId": "deny", "name": "Deny", "kind": "reject_once"}}})
		step["status"] = "in_progress"
		f.update("tool_call_update", step)
		step["status"] = "failed"
		step["rawOutput"] = object{"output": ""}
		f.update("tool_call_update", step)
		f.text("agent_message_chunk", "m1", "The file was not created.")
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "antigravity")
	var id, about string
	var declined bool
	for e := range h.Send(t.Context(), s, Message{Text: "Create the file."}) {
		switch e.Kind {
		case KindActivity:
			a := e.Activity
			if a.Command != "touch denied.txt" || a.Code != nil {
				t.Errorf("command %q code %v", a.Command, a.Code)
			}
			if a.State == Started {
				id = a.ID
			} else {
				declined = a.Declined && a.ID == id
			}
		case KindQuestion:
			about = e.Question.About
			if failed := h.Answer(s, e.Question.ID, e.Question.Choices[1].ID); failed != nil {
				t.Fatal(failed.Text)
			}
		}
	}
	if id == "" || about != id || !declined {
		t.Errorf("activity %q, about %q, declined %v", id, about, declined)
	}
}

// Claude Code supplies Bash input after the pending call. The title is public.
func TestCommandFactsClaude(t *testing.T) {
	command := "echo password=example\n" + strings.Repeat("echo hello\n", 20)
	h, _ := headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
		tells(f, "bash", "Bash", "Terminal", "execute", "pending", object{})
		input := object{"command": command, "description": "Print a message"}
		tells(f, "bash", "Bash", "Print a message", "", "", input)
		f.ask("session/request_permission", object{"toolCall": object{"toolCallId": "bash", "name": "Bash", "kind": "execute", "status": "pending", "rawInput": input}, "options": []object{{"optionId": "yes", "name": "Yes", "kind": "allow_once"}, {"optionId": "always", "name": "Always", "kind": "allow_always"}, {"optionId": "no", "name": "No", "kind": "reject_once"}}})
		f.update("tool_call_update", object{"toolCallId": "bash", "status": "failed", "rawOutput": "Permission denied", "_meta": object{"claudeCode": object{"toolName": "Bash", "nonExecutionKind": "denied"}}})
		f.text("agent_message_chunk", "m1", "The command did not run.")
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "claude")
	var started, asked, declined bool
	for e := range h.Send(t.Context(), s, Message{Text: "Print a message."}) {
		switch e.Kind {
		case KindActivity:
			a := e.Activity
			if a.Command != command || !strings.HasPrefix(a.Title, "Run echo password=(hidden)") || !strings.HasSuffix(a.Title, "…") || a.Code != nil {
				t.Errorf("title %q, full command preserved %v, code %v", a.Title, a.Command == command, a.Code)
			}
			started = started || a.State == Started
			declined = declined || a.Declined
		case KindQuestion:
			asked = started && e.Question.About == "bash"
			if failed := h.Answer(s, e.Question.ID, e.Question.Choices[1].ID); failed != nil {
				t.Fatal(failed.Text)
			}
		}
	}
	if !asked || !declined {
		t.Errorf("asked about Bash %v, declined %v", asked, declined)
	}
}

// A server tool can use the same field names for its own data.
func TestCommandFactsServer(t *testing.T) {
	h, _ := headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
		tells(f, "lookup", "mcp__docs__lookup", "Look up a command", "other", "in_progress", object{"command": "make"})
		f.update("tool_call_update", object{"toolCallId": "lookup", "status": "completed", "rawOutput": object{"exit_code": 1}})
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "claude")
	var done bool
	for e := range h.Send(t.Context(), s, Message{Text: "Look up make."}) {
		if a := e.Activity; e.Kind == KindActivity {
			if a.Code != nil || a.Command != "" {
				t.Errorf("server tool reported as a command: %+v", a)
			}
			done = a.State == Done
		}
	}
	if !done {
		t.Fatal("missing tool result")
	}
}
