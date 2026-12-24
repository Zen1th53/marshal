package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/app/control"
)

// What the commands of an own conversation printed. The journal only says that
// there is an output; the host gives it one call at a time. The newest calls show
// the last lines at once, and a click shows all that is kept, or less again.

const (
	handOutputs     = 8 // newest calls whose output is read without a click
	handOutputLines = 5
)

type handCall struct {
	record uint64 // the call in the journal
	some   bool   // it has ended and printed something
	asked  bool
	open   bool
	known  bool
	cut    bool // the beginning is not kept
	text   string
}

func (s *handSession) callLocked(id control.Ref, record uint64) {
	if s.calls == nil {
		s.calls = map[string]*handCall{}
	}
	s.calls[string(id)] = &handCall{record: record}
}

// printedLocked is a call that has ended and has an output.
func (s *handSession) printedLocked(id control.Ref) {
	if c := s.calls[string(id)]; c != nil {
		c.some = true
		s.printed = append(s.printed, string(id))
		s.showOutputLocked(string(id))
	}
}

// newOutputs reads what the newest calls printed.
func (s *handSession) newOutputs() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range s.printed[max(0, len(s.printed)-handOutputs):] {
		s.readOutputLocked(id)
	}
	s.printed = nil
}

func (s *handSession) readOutputLocked(id string) {
	c := s.calls[id]
	if c == nil || c.asked {
		return
	}
	c.asked = s.w.startBackground(s.w.workers.context(), func(ctx context.Context) {
		reply, err := s.ask(s.w.hostOwnerContext(ctx), control.ReadOutput{Record: c.record})
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.calls[id] != c {
			return // the conversation was read again meanwhile
		}
		if err != nil || reply.Output == nil {
			c.asked = false // a click tries again
			return
		}
		c.known, c.cut, c.text = true, reply.Output.Shortened, redactChatText(string(reply.Output.Text), s.w.consoleThreadSecrets())
		s.showOutputLocked(id)
		s.w.requestRepaint()
	})
}

func (s *handSession) clickOutputLocked(id string) {
	c := s.calls[id]
	if c == nil || !c.some {
		return
	}
	c.open = !c.open || !c.known
	s.readOutputLocked(id)
	s.showOutputLocked(id)
}

func (s *handSession) showOutputLocked(id string) {
	c := s.calls[id]
	if !c.known {
		s.view.ToolOutput(id, "(click to show the output)", false)
		return
	}
	lines, first := strings.Split(strings.TrimRight(c.text, "\n"), "\n"), ""
	switch over := len(lines) - handOutputLines; {
	case c.open && c.cut:
		first = "(the beginning is not kept)"
	case !c.open && over > 0 && c.cut:
		lines, first = lines[over:], "(click to show more)"
	case !c.open && over > 0:
		lines, first = lines[over:], fmt.Sprintf("(%d earlier lines, click to show)", over)
	}
	if first != "" {
		lines = append([]string{first}, lines...)
	}
	s.view.ToolOutput(id, strings.Join(lines, "\n"), c.open)
}
