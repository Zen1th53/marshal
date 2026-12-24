//go:build linux

package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// One click on a word answers the first question, wherever the question stands.
// A click beside the words, another button and the wheel answer nothing.
func TestSetupQuestionTakesOneClick(t *testing.T) {
	const question = "Set up Marshal here? [y/N] "
	yes := strings.Index(question+setupWords, setupYes) + 1
	no := strings.Index(question+setupWords, setupNo) + 1
	end := len(question+setupWords) + 1
	for _, test := range []struct {
		name       string
		col, row   int
		want       bool
		rest       string
	}{
		{name: "yes", col: yes + 2, row: 9, want: true},
		{name: "no", col: no, row: 9},
		{name: "beside, then the key", col: yes - 2, row: 9, rest: "y", want: true},
		{name: "another line, then the key", col: no, row: 8, rest: "y", want: true},
		{name: "the Esc key", rest: "\x1b"},
	} {
		t.Run(test.name, func(t *testing.T) {
			master, slave := setupPTY(t)
			shown, out := io.Pipe()
			done := make(chan bool, 1)
			go func() {
				answer, keyed := readSetupKey(slave, out, question)
				out.Close()
				done <- answer && keyed
			}()
			send := func(text string) {
				if _, err := master.WriteString(text); err != nil {
					t.Error(err)
				}
			}
			var seen strings.Builder
			await := func(text string) {
				t.Helper()
				var b [1]byte
				for !strings.HasSuffix(seen.String(), text) {
					if _, err := shown.Read(b[:]); err != nil {
						t.Fatalf("%q did not come, only %q", text, seen.String())
					}
					seen.WriteByte(b[0])
				}
			}
			defer time.AfterFunc(20*time.Second, func() { out.CloseWithError(os.ErrDeadlineExceeded) }).Stop()
			await(setupMouseOn)
			if test.col > 0 {
				send("\x1b[<64;1;1M\x1b[<2;1;1M\x1b[<2;1;1m")
				send(fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", test.col, test.row, test.col, test.row))
				await(setupWhere)
				send(fmt.Sprintf("\x1b[9;%dR", end))
			}
			if test.rest != "" {
				send(test.rest)
			}
			await(setupMouseOff)
			go io.Copy(io.Discard, shown)
			select {
			case got := <-done:
				if got != test.want {
					t.Fatalf("answer %v, want %v", got, test.want)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the question does not end")
			}
		})
	}
}
