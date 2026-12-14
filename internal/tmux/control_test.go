package tmux

import (
	"strings"
	"testing"
)

func TestControlFraming(t *testing.T) {
	replies := make(chan controlReply, 2)
	readControl(t.Context(), strings.NewReader("%session-changed x\n%begin 11 22 1\npane\n%end 11 23 1\n%end 11 22 1\n%begin 11 24 1\n%error 11 24 1\n"), replies)
	if len(replies) != 2 {
		t.Fatal("missing reply")
	}
	if first := <-replies; string(first.out) != "pane\n%end 11 23 1\n" || first.err != nil {
		t.Fatal("wrong response boundary")
	}
	if (<-replies).err == nil {
		t.Fatal("missing tmux error")
	}
}

func TestControlCommands(t *testing.T) {
	for _, args := range [][]string{{"send-keys", "x"}, {"capture-pane", "\n"}, {"set-option", "-t", "x", "status", "on"}} {
		if controlLine(args) != "" {
			t.Fatal("unexpected command")
		}
	}
	if got := controlLine([]string{"display-message", "a'b"}); got != "'display-message' 'a'\\''b'\n" {
		t.Fatalf("bad escaping %q", got)
	}
}
