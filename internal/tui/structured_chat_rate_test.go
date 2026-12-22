package tui

import (
	"context"
	"io"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// rateRunner runs no provider: its one process prints what the test writes.
type rateRunner struct{ proc *rateProcess }

func (r rateRunner) Start(context.Context, string, string, []string, []string) (chattransport.Process, error) {
	return r.proc, nil
}

func (r rateRunner) Output(context.Context, string, ...string) ([]byte, error) {
	return []byte("2.1.318 (Claude Code)\n"), nil
}

type rateProcess struct {
	out  *io.PipeReader
	in   *io.PipeWriter
	done chan struct{}
	once sync.Once
}

type discardStdin struct{ io.Writer }

func (discardStdin) Close() error { return nil }

func (p *rateProcess) Stdin() io.WriteCloser { return discardStdin{io.Discard} }
func (p *rateProcess) Stdout() io.Reader     { return p.out }
func (p *rateProcess) Wait() error           { <-p.done; return nil }
func (p *rateProcess) Kill() error {
	p.once.Do(func() { close(p.done); _ = p.in.Close() })
	return nil
}

// The Board's Marshal carries the speed the provider reported to the real
// structured transport, keeps it between turns, and has none for a chat in the
// provider's own terminal.
func TestMarshalRateOfTheStructuredChat(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	w := emptyBoardWorkspace(t)
	out, in := io.Pipe()
	proc := &rateProcess{out: out, in: in, done: make(chan struct{})}
	claude := chattransport.NewClaude(rateRunner{proc})
	if err := claude.Start(t.Context(), chattransport.Session{Binary: "claude", Dir: w.workDir}); err != nil {
		t.Fatal(err)
	}
	durable, err := chattransport.Persisted(tapConsoleThread(claude), filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	w.attachNativeChat(durable, w.workDir, nil, nil, nil, nil, "", false, "claude")
	t.Cleanup(w.stopNativeChat)

	collect := func() vm.Marshal {
		b := vm.Board{Now: time.Now()}
		w.collectV2Marshal(&b)
		return b.Marshal
	}
	wait := func(samples int) vm.Marshal {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			m := collect()
			if m.RateSamples == samples {
				return m
			}
			if time.Now().After(deadline) {
				t.Fatalf("%d replies measured, want %d", m.RateSamples, samples)
			}
		}
	}
	say := func(lines ...string) {
		t.Helper()
		for _, line := range lines {
			if _, err := io.WriteString(in, line+"\n"); err != nil {
				t.Fatal(err)
			}
		}
	}

	const start = `{"type":"system","subtype":"init","session_id":"board-rate","model":"claude-opus-5-5"}`
	if m := collect(); m.Rate != nil || m.RateSamples != 0 {
		t.Fatalf("a speed before the first reply: %+v", m)
	}
	say(start, `{"type":"result","subtype":"success","session_id":"board-rate","duration_api_ms":50000,"usage":{"output_tokens":2000},"modelUsage":{"claude-opus-5-5":{"outputTokens":2000}}}`)
	if m := wait(1); m.Rate == nil || *m.Rate != 40 {
		t.Fatalf("speed after the first reply: %+v", m)
	}
	say(start, `{"type":"result","subtype":"success","session_id":"board-rate","duration_api_ms":60000,"usage":{"output_tokens":1000},"modelUsage":{"claude-opus-5-5":{"outputTokens":3000}}}`)
	if m := wait(2); *m.Rate != 50 {
		t.Fatalf("speed after the second reply: %v", *m.Rate)
	}
	// A new turn has started: the figure stays as it was.
	say(start)
	if m := collect(); m.Rate == nil || *m.Rate != 50 {
		t.Fatalf("speed while a turn runs: %+v", m)
	}

	w.tmuxMu.Lock()
	w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{role: "marshal-chat", provider: "claude", state: "working"}
	w.tmuxMu.Unlock()
	if m := collect(); m.Rate != nil || m.RateSamples != 0 {
		t.Fatalf("a chat in the provider's own terminal has a speed: %+v", m)
	}
	w.tmuxMu.Lock()
	delete(w.tmuxActiveWins, "marshal-chat")
	w.tmuxMu.Unlock()

	w.chat.mu.Lock()
	w.chat.provider = "codex"
	w.chat.mu.Unlock()
	if m := collect(); m.Rate != nil {
		t.Fatal("a provider that reports no model time has a speed")
	}
	w.chat.mu.Lock()
	w.chat.provider = "claude"
	w.chat.mu.Unlock()

	say(`{"type":"system","subtype":"init","session_id":"board-rate","model":"claude-sonnet-5-5"}`)
	if m := wait(0); m.Rate != nil {
		t.Fatal("the speed of the model before is still shown")
	}
}
