package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// What the terminal is told is a count and Marshal's own words: the task, the
// question and the message are in none of it.
func TestProgramStateHasNoOwnerText(t *testing.T) {
	const private = "synthetic private text"
	b := vm.Board{Now: time.Unix(100, 0), Decision: &vm.Decision{Kind: "ask", Title: private, Summary: private}}
	b.Inbox = vm.Inbox{Count: 2, Lines: []string{private, private}, Refs: []string{"a", "b"}}
	b.NowLine.FromYou = private
	b.Tasks = []vm.Task{{ID: "T1", Title: private}}
	s := programStateOf(b)
	if got := s.titleText(true); got != "● 2 need you · Marshal" {
		t.Fatalf("title %q", got)
	}
	if got := s.titleText(false); got != "* 2 need you - Marshal" {
		t.Fatalf("plain title %q", got)
	}
	if got := s.report(); got != "\x1b]7501;state=blocked:kind=question:app=marshal:msg=MiBuZWVkIHlvdQ==\x1b\\" {
		t.Fatalf("state %q", got)
	}
	if n, exact := newDecisions(b); n != 2 || !exact {
		t.Fatalf("decisions %d %v", n, exact)
	}
	b = vm.Board{Tasks: b.Tasks}
	b.Marshal.Turn = &vm.TurnTime{StartedAt: time.Unix(1, 0)}
	if got := programStateOf(b); got.titleText(true) != "Working · Marshal" || strings.Contains(got.report(), "msg=") {
		t.Fatalf("working: %+v", got)
	}
}

// Every way out of the terminal gives the title back.
func TestTitleGoesBackWithTheModes(t *testing.T) {
	if out := (modeTitle | modeAltScreen).undo(); !strings.HasPrefix(out, titleBack) {
		t.Fatalf("undo %q", out)
	}
	if out := modeAltScreen.undo(); strings.Contains(out, "\x1b]") {
		t.Fatalf("a title Marshal never set is touched: %q", out)
	}
}
