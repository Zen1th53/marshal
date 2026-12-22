//go:build linux || darwin

package tmuxshim

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Main runs a package's tests with the failing tmux first on PATH, for a
// package that must never call tmux:
//
//	func TestMain(m *testing.M) { os.Exit(tmuxshim.Main(m)) }
//
// The tests see no TMUX and a private TMUX_TMPDIR, so nothing they start can
// find a tmux server of the person who runs them. The package fails if
// anything called tmux, even when every test passed.
//
// The same program is also the client of a Socket; see SocketClient.
func Main(m *testing.M) int {
	if code, ok := runSocketClient(os.Args[1:]); ok {
		return code
	}
	for _, name := range []string{"TMUX", "TMUX_PANE"} {
		if err := os.Unsetenv(name); err != nil {
			fmt.Fprintln(os.Stderr, "tmux test guard:", err)
			return 1
		}
	}
	// A short directory keeps socket paths below it under the system's limit.
	dir, err := os.MkdirTemp("/tmp", "mtg-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "tmux test guard:", err)
		return 1
	}
	defer os.RemoveAll(dir)
	guard := &processTB{dir: dir}
	if err := os.Mkdir(guard.TempDir(), 0o700); err != nil {
		guard.Fatal(err)
	}
	guard.Setenv("TMUX_TMPDIR", dir)
	shim := Install(guard)
	code := m.Run()
	shim.AssertNoCalls()
	if guard.failed && code == 0 {
		return 1
	}
	return code
}

// processTB lets Install work for a whole test process, where there is no
// test yet. It has only the methods a Shim uses.
type processTB struct {
	testing.TB
	dir    string
	failed bool
}

func (p *processTB) Helper() {}

func (p *processTB) TempDir() string { return filepath.Join(p.dir, "guard") }

func (p *processTB) Setenv(name, value string) {
	if err := os.Setenv(name, value); err != nil {
		p.Fatal(err)
	}
}

func (p *processTB) Errorf(format string, args ...any) {
	p.failed = true
	fmt.Fprintf(os.Stderr, "tmux test guard: "+format+"\n", args...)
}

func (p *processTB) Fatalf(format string, args ...any) {
	p.Errorf(format, args...)
	_ = os.RemoveAll(p.dir)
	os.Exit(1)
}

func (p *processTB) Fatal(args ...any) { p.Fatalf("%s", fmt.Sprint(args...)) }
