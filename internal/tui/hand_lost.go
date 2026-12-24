package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// When the host or the provider dies in the middle of an answer, nobody knows
// what became of the owner's message. It is not sent again by itself, and what
// was written after it waits. A card says so, and one click decides.

const (
	handAgain handAction = "again" // sends the lost message again
	handLeave handAction = "leave" // leaves it, and the next one goes out
)

const (
	lostAgainWords = "y send it again"
	lostLeaveWords = "n leave it"
)

// readLost looks for a message whose outcome is not known. While a turn runs
// there is nothing to decide.
func (s *handSession) readLost(ctx context.Context) {
	s.mu.Lock()
	running := s.turn != ""
	s.mu.Unlock()
	var queue *control.MessageQueue
	if !running {
		reply, err := s.ask(ctx, control.ListQueue{})
		if errors.Is(err, model.ErrNotFound) {
			err = nil // nothing was said yet
		}
		if err != nil {
			return // what is known stays
		}
		queue = reply.Queue
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lost, s.behind = nil, 0
	if queue == nil || s.turn != "" {
		return
	}
	at := slices.IndexFunc(queue.Messages, func(m control.QueuedMessage) bool {
		return m.State == "uncertain" && !m.FromMarshal && m.ID != s.settling
	})
	if at < 0 {
		return
	}
	lost := queue.Messages[at]
	s.lost = &lost
	for _, m := range queue.Messages {
		if m.State == "intent" && !m.FromMarshal {
			s.behind++
		}
	}
	s.view.SetThinking(false) // nothing goes on until the owner decides
}

// lostCardLocked draws the card. It makes room for an open list and for the menu
// of the commands.
func (s *handSession) lostCardLocked(add func(func(string) string, string, int) (row int, line string), st chat.Style) (spots []handSpot) {
	add(st.Accent, "The answer to your last message was cut off. It is not known whether "+s.name+" finished what you asked for.", 3)
	secrets := s.w.consoleThreadSecrets()
	add(nil, "Your message: "+redactChatText(chattransport.OneLine(string(s.lost.Text), 300), secrets), 3)
	if s.behind > 0 {
		add(nil, fmt.Sprintf("%d %s after it %s until you choose.", s.behind, pickWord(s.behind, "message", "messages"), pickWord(s.behind, "waits", "wait")), 2)
	}
	row, line := add(st.Dim, lostAgainWords+"   "+lostLeaveWords, 1)
	return append(wordSpot(row, line, lostAgainWords, handAgain), wordSpot(row, line, lostLeaveWords, handLeave)...)
}

func (s *handSession) lostShownLocked() bool {
	return len(s.asks) == 0 && s.lost != nil && s.pick.what == "" && !strings.HasPrefix(s.view.Text(), "/")
}

// lostKeyLocked takes y and n while the card is drawn and nothing is written.
func (s *handSession) lostKeyLocked(event KeyEvent) bool {
	if !s.lostShownLocked() || event.Type != KeyRune || s.view.Text() != "" || event.Rune != 'y' && event.Rune != 'n' {
		return false
	}
	if s.drawn == s.cardNowLocked() && s.w.keyDownAt(event).Sub(s.drawnAt) >= handCardSettles {
		s.settleLostLocked(event.Rune == 'y')
	}
	return true
}

// settleLostLocked carries out the owner's answer. The host lets the next
// message go after it.
func (s *handSession) settleLostLocked(again bool) {
	lost := s.lost
	if lost == nil {
		return
	}
	s.lost, s.settling = nil, lost.ID
	var op control.SessionOperation = control.MessageArrived{Message: lost.ID}
	if again {
		op = control.SendMessageAgain{Message: lost.ID, NewID: control.Ref("again-" + uuid.NewString())}
	}
	s.w.startBackground(s.w.workers.context(), func(ctx context.Context) {
		_, err := s.w.settleConversation(ctx, s.id, op)
		if errors.Is(err, model.ErrUnavailable) {
			// The host does not run the conversation since it started again.
			if _, resumed := s.w.settleConversation(ctx, s.id, control.ResumeSession{}); resumed == nil {
				_, err = s.w.settleConversation(ctx, s.id, op)
			}
		}
		s.mu.Lock()
		s.settling = ""
		if err != nil {
			s.noteLocked(chat.Error, webboard.ConversationRefusal(err))
		}
		s.mu.Unlock()
		s.refresh(s.w.hostOwnerContext(ctx))
	})
}
