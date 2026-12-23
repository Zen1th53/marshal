//go:build linux || darwin

package tui

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/term"

	"github.com/Zen1th53/marshal/internal/testutil/ptyharness"
)

// dyingOutput is a terminal that is gone once the file exists.
type dyingOutput struct{ gone string }

func (o dyingOutput) Write(p []byte) (int, error) {
	if _, err := os.Stat(o.gone); err == nil {
		return 0, syscall.EIO
	}
	return os.Stdout.Write(p)
}

// However Marshal is told to end, it leaves in its ordinary way: no mode stays
// switched on and the terminal reads lines again.
func TestProgramToldToEndGivesTheTerminalBack(t *testing.T) {
	if dir := os.Getenv("MARSHAL_TEST_END_CHILD"); dir != "" {
		before, err := term.GetState(int(os.Stdin.Fd()))
		if err != nil {
			t.Fatal(err)
		}
		w := emptyBoardWorkspace(t)
		var out io.Writer = os.Stdout
		if os.Getenv("MARSHAL_TEST_END_BY") == "gone" {
			out = dyingOutput{filepath.Join(dir, "gone")}
		}
		w.terminal = NewTerminal(os.Stdin, out)
		w.uiEvents = make(chan func(), 64)
		if err := w.runRawTerminal(context.Background()); err != nil {
			t.Fatal(err)
		}
		after, err := term.GetState(int(os.Stdin.Fd()))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("the terminal is not as it was: %+v, was %+v", after, before)
		}
		if err := os.WriteFile(filepath.Join(dir, "left"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	for name, sig := range map[string]syscall.Signal{"SIGTERM": syscall.SIGTERM, "SIGHUP": syscall.SIGHUP,
		"SIGQUIT": syscall.SIGQUIT, "SIGINT": syscall.SIGINT, "gone": 0} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			term := ptyharness.Start(t, ptyharness.Options{Cols: 120, Rows: 40, Timeout: 30 * time.Second,
				Env: append(os.Environ(), "MARSHAL_TEST_END_CHILD="+dir, "MARSHAL_TEST_END_BY="+name, "MARSHAL_WEB_OPEN=0")},
				os.Args[0], "-test.run=^TestProgramToldToEndGivesTheTerminalBack$")
			term.WaitText("MARSHAL")
			if len(term.ModesOn()) == 0 {
				t.Fatal("no terminal mode is on while the Board is shown")
			}
			if sig != 0 {
				if err := syscall.Kill(term.Identity().PID, sig); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(filepath.Join(dir, "gone"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
				// A Board that has nothing to paint finds out with its next paints.
				term.WaitFor("the program to leave", func(string) bool {
					if _, err := os.Stat(filepath.Join(dir, "left")); err == nil {
						return true
					}
					_ = syscall.Kill(term.Identity().PID, syscall.SIGWINCH)
					return false
				})
			}
			if code := term.Exit(); code != 0 {
				t.Fatalf("exit code %d; the screen shows:\n%s", code, term.Text())
			}
			if _, err := os.Stat(filepath.Join(dir, "left")); err != nil {
				t.Fatalf("it did not leave in its ordinary way:\n%s", term.Text())
			}
			if on := term.ModesOn(); sig != 0 && len(on) != 0 {
				t.Fatalf("terminal modes left on: %v", on)
			}
		})
	}
}

// goneTerminal refuses writes with err while it is set.
type goneTerminal struct{ err error }

func (g *goneTerminal) Write(p []byte) (int, error) {
	if g.err != nil {
		return 0, g.err
	}
	return len(p), nil
}

// Only writes that find no terminal, one after another, mean that it is gone.
func TestTerminalIsGoneAfterFailedWritesInARow(t *testing.T) {
	out := &goneTerminal{}
	var told atomic.Int32
	reported := make(chan struct{}, 8)
	w := &terminalWriter{out: out, lost: func() { told.Add(1); reported <- struct{}{} }}
	write := func(n int, err error) {
		out.err = err
		for range n {
			_, _ = w.Write([]byte("x"))
		}
	}
	write(lostAfter-1, syscall.EIO)
	write(1, nil)
	write(lostAfter-1, syscall.EPIPE)
	write(1, nil)
	write(2*lostAfter, context.DeadlineExceeded) // slow, not gone
	w.mu.Lock()
	failed := w.failed
	w.mu.Unlock()
	if failed != 0 || told.Load() != 0 {
		t.Fatalf("%d failures are counted, told %d times", failed, told.Load())
	}
	write(3*lostAfter, syscall.EIO)
	select {
	case <-reported:
	case <-time.After(10 * time.Second):
		t.Fatal("nobody was told that the terminal is gone")
	}
	w.mu.Lock()
	failed = w.failed
	w.mu.Unlock()
	if failed != 3*lostAfter || told.Load() != 1 {
		t.Fatalf("after %d failures it was told %d times", failed, told.Load())
	}
}

// pieces takes one byte at a time, so that writers without a common lock mix.
type pieces struct {
	mu  sync.Mutex
	got strings.Builder
}

func (p *pieces) Write(b []byte) (int, error) {
	for _, c := range b {
		p.mu.Lock()
		p.got.WriteByte(c)
		p.mu.Unlock()
	}
	return len(b), nil
}

// A frame, the bell and a copy sequence never land inside each other.
func TestFrameBellAndCopyNeverMix(t *testing.T) {
	const rounds = 200
	out := &pieces{}
	term := NewTerminal(strings.NewReader(""), out)
	term.isTerm = true
	frame := "\x1b[?2026h" + strings.Repeat("board ", 40) + "\x1b[?2026l"
	var wg sync.WaitGroup
	for _, write := range []func() error{
		func() error { _, err := io.WriteString(term.out, frame); return err },
		term.Bell,
		func() error { return term.SendCopy("copied text") },
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range rounds {
				if err := write(); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	alone := func(write func(*Terminal) error) string {
		one := &pieces{}
		term := NewTerminal(strings.NewReader(""), one)
		term.isTerm = true
		if err := write(term); err != nil {
			t.Fatal(err)
		}
		return one.got.String()
	}
	bell := alone((*Terminal).Bell)
	copied := alone(func(term *Terminal) error { return term.SendCopy("copied text") })
	rest := out.got.String()
	// The copy sequence may end with the bell's byte, so whole pieces are taken
	// off the front, the long ones first.
	seen := map[string]int{}
	for rest != "" {
		found := false
		for _, piece := range []string{frame, copied, bell} {
			if after, ok := strings.CutPrefix(rest, piece); ok {
				rest, found = after, true
				seen[piece]++
				break
			}
		}
		if !found {
			t.Fatalf("a piece was cut: %q", rest[:min(len(rest), 80)])
		}
	}
	if seen[frame] != rounds || seen[copied] != rounds || seen[bell] != rounds {
		t.Fatalf("frames %d, copies %d, bells %d", seen[frame], seen[copied], seen[bell])
	}
}
