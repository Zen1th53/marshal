//go:build linux

package tui

import (
	"os"
	"strings"
	"testing"
	"time"
)

// The terminal is told a state once per change, nothing while another program
// has it, and the same state again after coming back.
func TestTitleIsToldOncePerChange(t *testing.T) {
	master, slave := openPTY(t)
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("STY", "")
	t.Setenv("LC_ALL", "C.UTF-8")
	term := NewTerminal(slave, slave)
	read := func(end string) string { // up to end, which is written last
		t.Helper()
		if _, err := slave.WriteString(end); err != nil {
			t.Fatal(err)
		}
		if err := master.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Logf("no deadline on this terminal: %v", err)
		}
		var got strings.Builder
		buf := make([]byte, 4096)
		for !strings.HasSuffix(got.String(), end) {
			n, err := master.Read(buf)
			if err != nil {
				t.Fatalf("after %q: %v", got.String(), err)
			}
			got.Write(buf[:n])
		}
		return strings.TrimSuffix(got.String(), end)
	}
	working := programState{title: "Working", state: "working"}
	title := "\x1b]0;Working · Marshal\x07"

	term.showProgram(working)
	if got := read("<1>"); got != "" {
		t.Fatalf("before Marshal is on the screen: %q", got)
	}
	term.EnterAltScreen()
	read("<2>")
	term.showProgram(working)
	if got := read("<3>"); got != titleKeep+title+working.report() {
		t.Fatalf("first: %q", got)
	}
	term.showProgram(working)
	if got := read("<4>"); got != "" {
		t.Fatalf("told again without a change: %q", got)
	}
	done := programState{title: "Done", state: "done"}
	term.showProgram(done)
	if got := read("<5>"); strings.Contains(got, titleKeep) || !strings.Contains(got, "Done · Marshal") {
		t.Fatalf("a change: %q", got)
	}

	w := NewWorkspace(nil, "project", "session")
	t.Cleanup(w.Close)
	w.terminal = term
	resume := w.SuspendTerminal()
	if got := read("<6>"); !strings.Contains(got, titleBack) {
		t.Fatalf("the title was not given back: %q", got)
	}
	term.showProgram(working)
	if got := read("<7>"); got != "" {
		t.Fatalf("while lent: %q", got)
	}
	resume()
	read("<8>")
	term.showProgram(done)
	if got := read("<9>"); !strings.Contains(got, titleKeep) || !strings.Contains(got, "Done · Marshal") {
		t.Fatalf("after coming back: %q", got)
	}

	for _, name := range []string{"", "dumb", "linux"} {
		if err := os.Setenv("TERM", name); err != nil {
			t.Fatal(err)
		}
		term.showProgram(working)
		if got := read("<a>"); got != "" {
			t.Fatalf("TERM=%q: %q", name, got)
		}
	}
}
