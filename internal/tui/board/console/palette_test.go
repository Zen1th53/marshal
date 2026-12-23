package console

import (
	"strings"
	"testing"
)

func TestFinishFillsTheGround(t *testing.T) {
	rows := []string{
		"plain \x1b[38;5;75mblue\x1b[0m end",
		View{Cols: 10}.paint(warn, "kept"),
	}
	kept := rows[1]
	Finish(rows, false, false)
	if rows[1] != kept {
		t.Fatalf("a painted row changed: %q", rows[1])
	}
	const base = "\x1b[38;5;253;48;5;232m"
	if want := base + "plain \x1b[38;5;75mblue\x1b[0m" + base + " end\x1b[0m"; rows[0] != want {
		t.Fatalf("got  %q\nwant %q", rows[0], want)
	}
	exact := Finish([]string{kept}, false, true)[0]
	if !strings.Contains(exact, "38;2;237;175;52;48;2;7;9;12m") {
		t.Fatalf("exact colours: %q", exact)
	}
}
