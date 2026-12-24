package session

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/engines/session/asroot"
)

const refusedText = "Refused: Marshal does not run commands as root."

// asRoot reports a call that would run something as root. When the engine does
// not tell the command, its description decides, and in doubt it is one.
func (o *tool) asRoot() bool {
	told := false
	inputs := []map[string]any{o.input}
	if given, ok := o.input["arguments"].(map[string]any); ok { // of a server's tool
		inputs = append(inputs, given)
	}
	for _, input := range inputs {
		for _, name := range []string{"command", "cmd", "CommandLine", "command_line"} {
			switch command := input[name].(type) {
			case string:
				told = told || strings.TrimSpace(command) != ""
				if asroot.Runs(command) {
					return true
				}
			case []any:
				words := make([]string, len(command))
				for i, word := range command {
					words[i] = fmt.Sprint(word)
				}
				told = told || len(words) > 0
				if asroot.RunsWords(words) {
					return true
				}
			}
		}
	}
	return !told && o.kind == "execute" && (asroot.Runs(o.title) || asroot.Named(o.title))
}

// refuse says no to a request without asking the user, and shows that it did. The
// answer goes on, see goOn.
func (s *Session) refuse(t *turn, a *ask, one *tool, no any) {
	s.thought(t, false, "")
	if !one.ended { // or it would count as done when the turn ends well
		one.ended = true
		t.tell(Event{Kind: Activity, ID: one.id, Text: one.label, State: Broken})
	}
	s.asked++
	id := "refused-" + strconv.Itoa(s.asked)
	t.tell(Event{Kind: Activity, ID: id, Text: refusedText, State: Started})
	t.tell(Event{Kind: Activity, ID: id, Text: refusedText, State: Broken})
	t.apart, t.refused, t.waits = true, true, false
	t.noes = append(t.noes, "Marshal, the program that you run in, refused this: "+one.words(s.order.Folder)+". It never runs commands as root. It was not done.")
	s.client.Answer(a.id, no, nil)
}
