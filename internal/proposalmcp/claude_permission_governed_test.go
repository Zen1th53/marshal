//go:build governed

package proposalmcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// pipeClaude is a Claude Code process whose two pipes the test holds.
type pipeClaude struct {
	args   []string
	in     *io.PipeReader
	inW    *io.PipeWriter
	out    *io.PipeReader
	outW   *io.PipeWriter
	inputs chan string
}

func (p *pipeClaude) Stdin() io.WriteCloser { return p.inW }
func (p *pipeClaude) Stdout() io.Reader     { return p.out }
func (p *pipeClaude) Wait() error           { return nil }
func (p *pipeClaude) Kill() error {
	_ = p.in.Close()
	return p.outW.Close()
}

type pipeRunner struct{ started chan *pipeClaude }

func (r pipeRunner) Output(context.Context, string, ...string) ([]byte, error) {
	return []byte("2.1.354 (Claude Code)"), nil
}

func (r pipeRunner) Start(_ context.Context, _, _ string, args, _ []string) (chattransport.Process, error) {
	p := &pipeClaude{args: args, inputs: make(chan string, 32)}
	p.in, p.inW = io.Pipe()
	p.out, p.outW = io.Pipe()
	go func() {
		for sc := bufio.NewScanner(p.in); sc.Scan(); {
			p.inputs <- sc.Text()
		}
	}()
	r.started <- p
	return p, nil
}

func (p *pipeClaude) say(t *testing.T, line string) {
	t.Helper()
	if _, err := io.WriteString(p.outW, line+"\n"); err != nil {
		t.Fatal(err)
	}
}

func (p *pipeClaude) ask(t *testing.T, request, call, input string) {
	t.Helper()
	p.say(t, fmt.Sprintf(`{"type":"control_request","request_id":%q,"request":{"subtype":"can_use_tool","tool_name":"Bash","input":%s,"tool_use_id":%q}}`, request, input, call))
}

type pipeAnswer struct {
	Type     string `json:"type"`
	Response struct {
		Subtype   string `json:"subtype"`
		RequestID string `json:"request_id"`
		Response  struct {
			Behavior     string          `json:"behavior"`
			Message      string          `json:"message"`
			UpdatedInput json.RawMessage `json:"updatedInput"`
		} `json:"response"`
	} `json:"response"`
}

func (p *pipeClaude) input(t *testing.T) string {
	t.Helper()
	select {
	case line := <-p.inputs:
		return line
	case <-time.After(10 * time.Second):
		t.Fatal("nothing was written to Claude Code")
		return ""
	}
}

func (p *pipeClaude) answer(t *testing.T) pipeAnswer {
	t.Helper()
	var a pipeAnswer
	if line := p.input(t); json.Unmarshal([]byte(line), &a) != nil || a.Type != "control_response" {
		t.Fatalf("not an answer: %s", line)
	}
	return a
}

// quiet proves that everything written so far has been seen: the next input is
// the refusal of a request that nobody knows, and nothing came before it.
func (p *pipeClaude) quiet(t *testing.T) {
	t.Helper()
	p.say(t, `{"type":"control_request","request_id":"probe","request":{"subtype":"synthetic_unknown"}}`)
	if a := p.answer(t); a.Response.RequestID != "probe" || a.Response.Subtype != "error" {
		t.Fatalf("an answer without a decision: %+v", a)
	}
}

func startPipeChat(t *testing.T) (*chattransport.Claude, *pipeClaude) {
	t.Helper()
	r := pipeRunner{started: make(chan *pipeClaude, 4)}
	chat := NewClaudeChat(r)
	t.Cleanup(func() { _ = chat.Close() })
	if err := chat.Start(t.Context(), chattransport.Session{Binary: "claude", Args: []string{"--allowedTools", "mcp__marshal"}}); err != nil {
		t.Fatal(err)
	}
	p := <-r.started
	if line := p.input(t); !strings.Contains(line, `"subtype":"initialize"`) {
		t.Fatalf("first input %s", line)
	}
	return chat, p
}

func nextAsk(t *testing.T, chat *chattransport.Claude) chattransport.PermissionAsk {
	t.Helper()
	select {
	case ask := <-chat.Permissions():
		return ask
	case <-time.After(10 * time.Second):
		t.Fatal("the request did not reach the owner")
		return chattransport.PermissionAsk{}
	}
}

func TestClaudeChatAsksOwnerOnItsPipe(t *testing.T) {
	chat, p := startPipeChat(t)
	i := slices.Index(p.args, claudePermissionFlag)
	if i < 0 || p.args[i+1] != "stdio" || slices.Contains(p.args, chattransport.ClaudePermissionTool) {
		t.Fatalf("launch %q", p.args)
	}
	for _, tc := range []struct {
		decision chattransport.Decision
		behavior string
	}{
		{chattransport.Decision{Allow: true}, "allow"},
		{chattransport.Decision{Message: "Use the other folder."}, "deny"},
	} {
		p.ask(t, "request-"+tc.behavior, "toolu_"+tc.behavior, `{"command":"ls -la"}`)
		ask := nextAsk(t, chat)
		if ask.ID != "toolu_"+tc.behavior || ask.ToolName != "Bash" || string(ask.Input) != `{"command":"ls -la"}` || ask.Provider != "claude" {
			t.Fatalf("ask %+v", ask)
		}
		p.quiet(t)
		if err := chat.Decide(t.Context(), ask, tc.decision); err != nil {
			t.Fatal(err)
		}
		a := p.answer(t).Response
		if a.Subtype != "success" || a.RequestID != "request-"+tc.behavior || a.Response.Behavior != tc.behavior || a.Response.Message != tc.decision.Message {
			t.Fatalf("answer %+v", a)
		}
		if tc.decision.Allow && string(a.Response.UpdatedInput) != `{"command":"ls -la"}` {
			t.Fatalf("the input changed: %s", a.Response.UpdatedInput)
		}
	}
}

// A question is a request like any other. The owner's answers go back in it.
func TestClaudeChatQuestionCarriesAnswers(t *testing.T) {
	chat, p := startPipeChat(t)
	p.say(t, `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"questions":[{"question":"Which one?","header":"Pick","options":[{"label":"A","description":"a"},{"label":"B","description":"b"}]}]},"tool_use_id":"toolu_q"}}`)
	ask := nextAsk(t, chat)
	if ask.ToolName != "AskUserQuestion" || !strings.Contains(string(ask.Input), "Which one?") {
		t.Fatalf("ask %+v", ask)
	}
	p.quiet(t)
	if err := chat.Decide(t.Context(), ask, chattransport.Decision{Allow: true, Answers: map[string]string{"Which one?": "B"}}); err != nil {
		t.Fatal(err)
	}
	a := p.answer(t).Response
	var input struct {
		Answers map[string]string `json:"answers"`
	}
	if err := json.Unmarshal(a.Response.UpdatedInput, &input); err != nil || a.Response.Behavior != "allow" || input.Answers["Which one?"] != "B" {
		t.Fatalf("answer %+v with %s", a, a.Response.UpdatedInput)
	}
}

// Two open requests never share one decision, whatever Claude calls them.
func TestClaudeChatOneDecisionForOneRequest(t *testing.T) {
	chat, p := startPipeChat(t)
	p.ask(t, "r1", "toolu_1", `{"command":"one"}`)
	first := nextAsk(t, chat)
	p.ask(t, "r1", "toolu_1", `{"command":"again"}`) // the same request, repeated
	p.ask(t, "r2", "toolu_1", `{"command":"two"}`)
	second := nextAsk(t, chat)
	if first.ID == second.ID || string(second.Input) != `{"command":"two"}` {
		t.Fatalf("asks %+v and %+v", first, second)
	}
	if err := chat.Decide(t.Context(), second, chattransport.Decision{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if a := p.answer(t).Response; a.RequestID != "r2" || a.Response.Behavior != "allow" {
		t.Fatalf("answer %+v", a)
	}
	p.quiet(t)
	if err := chat.Decide(t.Context(), first, chattransport.Decision{}); err != nil {
		t.Fatal(err)
	}
	if a := p.answer(t).Response; a.RequestID != "r1" || a.Response.Behavior != "deny" {
		t.Fatalf("answer %+v", a)
	}
}

func refusedLate(t *testing.T, chat *chattransport.Claude, ask chattransport.PermissionAsk) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		chatOpen := chat.Decide(context.Background(), ask, chattransport.Decision{Message: "late"}) == nil
		if !chatOpen {
			return
		}
	}
	t.Fatal("a late decision was still taken")
}

func TestClaudeChatWithdrawnRequestIsNotAnswered(t *testing.T) {
	chat, p := startPipeChat(t)
	p.ask(t, "r1", "toolu_1", `{}`)
	ask := nextAsk(t, chat)
	p.say(t, `{"type":"control_cancel_request","request_id":"r1"}`)
	p.quiet(t)
	refusedLate(t, chat, ask)
	p.quiet(t)
}

func TestClaudeChatEndedProcessIsNotAnswered(t *testing.T) {
	chat, p := startPipeChat(t)
	p.ask(t, "r1", "toolu_1", `{}`)
	ask := nextAsk(t, chat)
	_ = p.outW.Close()
	refusedLate(t, chat, ask)
	select {
	case line := <-p.inputs:
		if strings.Contains(line, `"allow"`) {
			t.Fatalf("allowed after the end: %s", line)
		}
	case <-time.After(50 * time.Millisecond):
	}
}

// The rest of the output is the transport's, byte for byte, also a long line
// and one that only talks about a request.
func TestClaudeChatPassesOtherOutput(t *testing.T) {
	chat, p := startPipeChat(t)
	text := strings.Repeat("x", 200<<10) + ` {"type":"control_request"}`
	quoted, _ := json.Marshal(text)
	p.say(t, `{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":`+string(quoted)+`}]}}`)
	select {
	case e := <-chat.Events():
		if e.Kind != chattransport.EventText || e.Text != text {
			t.Fatalf("event %s with %d bytes", e.Kind, len(e.Text))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the text did not arrive")
	}
	p.quiet(t)
}

func TestClaudeChatRefusesLaunchWithoutAsking(t *testing.T) {
	for _, args := range [][]string{nil, {"-p"}, {claudePermissionFlag}, {claudePermissionFlag, "mcp__other__tool"}} {
		if _, err := askOnPipe(args); err == nil {
			t.Fatalf("%q was accepted", args)
		}
	}
}

// A stand-in Claude Code runs inside the real confinement of this edition and
// gets the owner's answer there, without any grant.
func TestClaudeChatAsksThroughConfinement(t *testing.T) {
	if runtime.GOOS == "linux" {
		if _, err := exec.LookPath("bwrap"); err != nil {
			t.Skip("bubblewrap is not installed")
		}
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	binary := filepath.Join(dir, "claude")
	script := `#!/bin/sh
if [ "$1" = --version ]; then echo "2.1.354 (Claude Code)"; exit 0; fi
read -r greeting
read -r message
echo '{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"},"tool_use_id":"toolu_1"}}'
read -r answer
case "$answer" in *'"behavior":"allow"'*) said=allowed;; *) said=refused;; esac
echo '{"type":"result","subtype":"success","is_error":true,"result":"'$said'","session_id":"s"}'
`
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	chat := NewClaudeChat(nil)
	t.Cleanup(func() { _ = chat.Close() })
	if err := chat.Start(t.Context(), chattransport.Session{Binary: binary, Dir: dir, Env: os.Environ()}); err != nil {
		t.Fatal(err)
	}
	if err := chat.Send(t.Context(), chattransport.Turn{ID: "turn-1", Text: "List the files."}); err != nil {
		t.Fatal(err)
	}
	if err := chat.Decide(t.Context(), nextAsk(t, chat), chattransport.Decision{Allow: true}); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case e := <-chat.Events():
			if e.Kind == chattransport.EventResult {
				if e.Text != "allowed" {
					t.Fatalf("the process read %q", e.Text)
				}
				return
			}
			if e.Kind == chattransport.EventExit {
				t.Fatalf("the process ended: %s", e.Text)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("no result")
		}
	}
}
