package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// A provider command without words opens an empty conversation when none runs. The
// one before it is not lost: while nothing is said here, one line names it, and a
// click goes on with it.

func (s *handSession) earlierLocked() string {
	if s.earlier == nil {
		return ""
	}
	for _, e := range s.view.Entries() {
		if e.Role == chat.You {
			s.earlier = nil
			return ""
		}
	}
	name := s.earlier.OwnName
	if name == "" {
		name = s.earlier.Title
	}
	line := "This conversation is new. Click here to go on with your earlier one"
	if name != "" {
		line += ": " + string(name)
	}
	return line
}

// goOnLocked opens the earlier conversation and closes this empty one.
func (s *handSession) goOnLocked(id control.Ref) {
	earlier := s.earlier
	if earlier == nil || earlier.Session != id {
		return
	}
	s.earlier = nil
	s.w.startBackground(s.w.workers.context(), func(ctx context.Context) {
		if _, err := s.w.openHandSession(ctx, s.provider, handOpen{from: string(id)}); err != nil {
			s.mu.Lock()
			s.earlier = earlier
			s.noteLocked(chat.Error, "Your earlier conversation was not opened: "+err.Error())
			s.mu.Unlock()
			s.w.requestRepaint()
			return
		}
		if _, err := s.w.sessionOperation(ctx, s.id, control.EndSession{}); err != nil {
			s.w.logTUIError("close an empty conversation", err)
		}
	})
}
