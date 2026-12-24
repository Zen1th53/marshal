//go:build governed

package chattransport_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// argsRunner remembers the arguments of the processes of a scriptedClaude.
type argsRunner struct {
	*scriptedClaude
	args [][]string
}

func (r *argsRunner) Start(ctx context.Context, binary, dir string, args, env []string) (chattransport.Process, error) {
	r.args = append(r.args, args)
	return r.scriptedClaude.Start(ctx, binary, dir, args, env)
}

// savedClaude is what Claude keeps of a conversation, made by hand after the
// form of a real file: hooks and reminders stand between the messages.
const savedClaude = `{"type":"queue-operation","operation":"enqueue"}
{"type":"user","uuid":"ask-1","parentUuid":null,"message":{"role":"user","content":[{"type":"text","text":"one"}]}}
{"type":"assistant","uuid":"answer-1","parentUuid":"ask-1","message":{"content":[{"type":"text","text":"first"}]}}
{"type":"system","subtype":"stop_hook_summary","uuid":"hook-1","parentUuid":"answer-1"}
{"type":"user","uuid":"ask-2","parentUuid":"hook-1","message":{"role":"user","content":[{"type":"text","text":"two"}]}}
{"type":"assistant","uuid":"call-2","parentUuid":"ask-2","message":{"content":[{"type":"tool_use","id":"t"}]}}
{"type":"assistant","uuid":"helper","parentUuid":"call-2","isSidechain":true,"message":{"content":[{"type":"text","text":"helper"}]}}
{"type":"user","uuid":"stopped-2","parentUuid":"call-2","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t"}]}}
{"type":"user","uuid":"copied-3","parentUuid":"stopped-2","forkedFrom":{"messageUuid":"ask-3"},"message":{"role":"user","content":[{"type":"text","text":"three"}]}}
{"type":"assistant","uuid":"answer-3","parentUuid":"copied-3","message":{"content":[{"type":"text","text":"third"}]}}
`

func TestClaudeCopies(t *testing.T) {
	home := t.TempDir()
	folder := filepath.Join(home, ".claude", "projects", "-project")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(session, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, session+".jsonl"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("source", savedClaude)
	open := func(session, version string) (*chattransport.ClaudeSession, *argsRunner) {
		t.Helper()
		r := &argsRunner{scriptedClaude: newScriptedClaude(t, 1)}
		r.version = version
		d := chattransport.NewClaudeSession(chattransport.DriverOptions{Runner: r})
		t.Cleanup(func() { r.current().end(""); _ = d.Close() })
		if err := d.Start(t.Context(), chattransport.Session{Binary: "claude", Dir: home, Env: []string{"HOME=" + home}, SessionID: session}); err != nil {
			t.Fatal(err)
		}
		return d, r
	}
	// launched is how the conversation is continued, without the ID of the copy.
	launched := func(session string) string {
		t.Helper()
		_, r := open(session, "2.1.354")
		args := r.args[0]
		args = slices.Clone(args[slices.Index(args, "--resume"):])
		if i := slices.Index(args, "--session-id"); i >= 0 {
			args = slices.Delete(args, i, i+2)
		}
		if i := slices.IndexFunc(args, func(a string) bool { return strings.HasPrefix(a, "--thinking") }); i >= 0 {
			args = args[:i]
		}
		return strings.Join(args, " ")
	}
	refused := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, chattransport.ErrRefused) {
			t.Fatalf("%s: %v", what, err)
		}
	}
	source := chattransport.SessionRef{ID: "source"}
	d, _ := open("source", "2.1.354")

	whole, err := d.Fork(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	if got := launched(whole.ID); got != "--resume source --fork-session" {
		t.Fatal(got)
	}
	if again, err := d.Fork(t.Context(), source); err != nil || again == whole {
		t.Fatalf("two copies are one: %v %v", again, err)
	}
	// The stopped turn before the third message has no whole answer.
	for message, want := range map[string]string{"ask-2": "answer-1", "ask-3": "answer-1", "ask-1": "", "unknown": ""} {
		ref, err := d.ForkBefore(t.Context(), source, message)
		if want == "" {
			refused(message, err)
			continue
		}
		if err != nil {
			t.Fatal(message, err)
		}
		if got := launched(ref.ID); got != "--resume source --fork-session --resume-session-at "+want {
			t.Fatal(message, got)
		}
	}
	// Going back in a copy that has no message of its own yet.
	of, _ := open(whole.ID, "2.1.354")
	if back, err := of.ForkBefore(t.Context(), whole, "ask-2"); err != nil || launched(back.ID) != "--resume source --fork-session --resume-session-at answer-1" {
		t.Fatal(back, err)
	}

	// What is said in the source later is not in the copy.
	write("source", savedClaude+`{"type":"system","subtype":"compact_boundary","uuid":"short","parentUuid":null}
{"type":"user","uuid":"ask-4","parentUuid":"short","message":{"role":"user","content":[{"type":"text","text":"four"}]}}
`)
	if got := launched(whole.ID); got != "--resume source --fork-session --resume-session-at answer-3" {
		t.Fatal(got)
	}
	_, err = d.ForkBefore(t.Context(), source, "ask-2")
	if refused("shortened", err); !strings.Contains(err.Error(), "shortened") {
		t.Fatal(err)
	}

	// Once Claude has saved the copy, it is a session like any other.
	id := strings.Split(whole.ID, ":")[1]
	write(id, savedClaude)
	if got := launched(whole.ID); got != "--resume "+id {
		t.Fatal(got)
	}

	old, _ := open("source", "2.0.72")
	_, err = old.Fork(t.Context(), source)
	if refused("an old version", err); !errors.Is(err, chattransport.ErrUnsupported) || old.Capabilities().Fork {
		t.Fatal("it is offered:", err)
	}
}

// After its first turn the copy is continued by its own ID. Starting it from the
// source again would lose the turn.
func TestClaudeCopyGoesOnAsItself(t *testing.T) {
	r := &argsRunner{scriptedClaude: newScriptedClaude(t, 1)}
	c := chattransport.NewClaude(r)
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Start(t.Context(), chattransport.Session{Binary: "claude", Env: []string{}, SessionID: "copy:synthetic-session:source:::"}); err != nil {
		t.Fatal(err)
	}
	r.sayModel("model")
	for e := range c.Events() {
		if e.Kind == chattransport.EventSession {
			break
		}
	}
	r.current().end("")
	for e := range c.Events() {
		if e.Kind == chattransport.EventExit {
			break
		}
	}
	if err := c.Send(t.Context(), chattransport.Turn{ID: "turn", Text: "go on"}); err != nil {
		t.Fatal(err)
	}
	if len(r.args) != 2 || !slices.Contains(r.args[0], "--fork-session") || slices.Contains(r.args[1], "--fork-session") ||
		r.args[1][slices.Index(r.args[1], "--resume")+1] != "synthetic-session" {
		t.Fatalf("%q", r.args)
	}
}
