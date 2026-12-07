package chattransport

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCodexProbeCancelsHungHelp(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- Probe(t.Context(), "codex", binary, nil) }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrUnqualified) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("hung Codex help ended with %v", err)
		}
	case <-time.After(7 * time.Second):
		t.Fatal("Codex qualification remained blocked on help")
	}
}

func TestCodexSendCancelsBlockedPrompt(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "codex")
	program := "#!/bin/sh\nfor arg do if [ \"$arg\" = --help ]; then echo --json; exit; fi; done\nexec /bin/sleep 30\n"
	if err := os.WriteFile(binary, []byte(program), 0700); err != nil {
		t.Fatal(err)
	}
	c := NewCodex(ExecRunner{})
	defer c.Close()
	if err := c.Start(t.Context(), Session{Binary: binary, Dir: dir}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Send(ctx, Turn{ID: "blocked", Text: strings.Repeat("prompt ", 1<<17)}) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("blocked Codex prompt ended with %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Codex prompt ignored its deadline")
	}
	select {
	case event := <-c.Events():
		if event.Kind != EventExit || event.TurnID != "blocked" {
			t.Fatalf("expected the blocked process to exit, got %+v", event)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked Codex was not reaped")
	}
}

func TestCodexResultDoesNotWaitIndefinitelyForProcessExit(t *testing.T) {
	runner := newFakeRunner("--json")
	c := NewCodex(runner)
	defer c.Close()
	if err := c.Start(t.Context(), Session{Binary: "codex"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(t.Context(), Turn{ID: "done", Text: "test"}); err != nil {
		t.Fatal(err)
	}
	proc := <-runner.started
	proc.readTurn(t)
	proc.emit(t, `{"type":"turn.completed"}`)
	select {
	case event := <-c.Events():
		if event.Kind != EventResult || event.TurnID != "done" {
			t.Fatalf("expected the completed turn, got %+v", event)
		}
	case <-time.After(7 * time.Second):
		t.Fatal("a completed Codex turn was held by process shutdown")
	}
	select {
	case <-proc.killed:
	default:
		t.Fatal("stalled Codex process was left running")
	}
}
