package session

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/session/asroot"
)

const refusedText = "Refused: Marshal does not run commands as root."

// rootWait is how long an engine may take to ask about a command as root after it
// has told of it. Then it runs without having asked.
const rootWait = time.Second

// asRoot reports a call that would run something as root. When the engine does
// not tell the command, its description decides, and in doubt it is one.
func (o *tool) asRoot() bool {
	root, told := o.rootCommand()
	return root || !told && o.kind == "execute" && (asroot.Runs(o.title) || asroot.Named(o.title))
}

// rootCommand reads the command of a call. told is false when there is none.
func (o *tool) rootCommand() (root, told bool) {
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
					return true, true
				}
			case []any:
				words := make([]string, len(command))
				for i, word := range command {
					words[i] = fmt.Sprint(word)
				}
				told = told || len(words) > 0
				if asroot.RunsWords(words) {
					return true, true
				}
			}
		}
	}
	return false, told
}

// watch looks after a command as root that an engine starts without asking, which a
// rule of the user's own or a sandbox can make it do. Marshal ends such a command
// and lets the answer go on. Where a rule of Marshal's kept the engine from it, the
// user reads that it was refused.
func (s *Session) watch(t *turn, one *tool) {
	if one.asked || one.root || !one.shown {
		return
	}
	if root, _ := one.rootCommand(); !root {
		return
	}
	if one.ended {
		one.root = true
		if s.kind.denies && !one.worked {
			s.line(t, refusedText)
		} else {
			s.line(t, s.kind.title+" started a command as root without asking. Marshal saw it too late to refuse it.")
		}
		return
	}
	if s.kind.denies {
		return
	}
	one.root = true
	time.AfterFunc(rootWait, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if t.over || t.stopped || one.asked {
			return
		}
		if one.ended {
			s.line(t, s.kind.title+" started a command as root without asking. Marshal saw it too late to refuse it.")
			return
		}
		one.refused = true
		s.line(t, "Stopped: Marshal does not run commands as root.")
		t.noes = append(t.noes, rootNo(one.words(s.order.Folder)))
		s.withdraw(func(*ask) bool { return true })
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), stopLimit)
			defer cancel()
			_ = s.client.Notify(ctx, "session/cancel", map[string]string{"sessionId": s.id}, func() bool {
				s.mu.Lock()
				defer s.mu.Unlock()
				return !t.over && !one.ended
			})
		}()
	})
}

// line shows something that Marshal did as a step that failed.
func (s *Session) line(t *turn, text string) {
	s.thought(t, false, "")
	s.asked++
	id := "refused-" + strconv.Itoa(s.asked)
	t.tell(Event{Kind: Activity, ID: id, Text: text, State: Started})
	t.tell(Event{Kind: Activity, ID: id, Text: text, State: Broken})
	t.apart = true
}

func rootNo(what string) string {
	return "Marshal, the program that you run in, refused this: " + what + ". It never runs commands as root. It was not done. " +
		"Do not ask for it again and do not reach the same another way."
}

// refuse says no to a request without asking the user, and shows that it did. The
// answer goes on, see goOn.
func (s *Session) refuse(t *turn, a *ask, one *tool, no any) {
	s.thought(t, false, "")
	if !one.ended { // or it would count as done when the turn ends well
		one.ended = true
		t.tell(Event{Kind: Activity, ID: one.id, Text: one.label, State: Broken})
	}
	s.line(t, refusedText)
	t.refused, t.waits = true, false
	t.noes = append(t.noes, rootNo(one.words(s.order.Folder)))
	s.client.Answer(a.id, no, nil)
}
