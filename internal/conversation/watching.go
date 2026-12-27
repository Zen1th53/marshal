package conversation

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/watch"
)

// NewsKind says what a News is.
type NewsKind string

const (
	NewsStarted   NewsKind = "started"   // a turn runs: Open has the user's message, Follow the reply
	NewsEnded     NewsKind = "ended"     // the turn is over and saved, and none of its questions waits any more
	NewsAsked     NewsKind = "asked"     // Question waits for its answer; again when an answer did not reach the engine
	NewsAnswered  NewsKind = "answered"  // Question has got its answer, Question.Answer, and Question.Words
	NewsWithdrawn NewsKind = "withdrawn" // Question no longer accepts an answer
	NewsWaiting   NewsKind = "waiting"   // what Head.Waiting returns for Conversation has changed; Turn is empty
	NewsVoices    NewsKind = "voices"    // Conversation.GoesOn names other models for the next message, because they were chosen, a message named them or another engine took over; Turn is empty
	NewsMode      NewsKind = "mode"      // the engine is in another permission mode, PermissionMode; Turn is the last one, which is over; see Head.ModeMoved
	NewsRemarked  NewsKind = "remarked"  // Remark was saved below Turn
	NewsSettled   NewsKind = "settled"   // Turn has no CutOff any more: Head.SendAgain or Head.Leave was called, in whichever window
)

// News is one thing that happened in a conversation, whichever window began it.
type News struct {
	Kind         NewsKind
	silence      *watch.Silence
	Conversation string
	Turn         string   // Turn.ID, and Event.Turn of the reply
	Question     Question // with its text and choices, also with NewsAnswered

	Remark         string // the new line with NewsRemarked
	PermissionMode string // as in Turn; only with NewsMode
}

var fromWatchKind = map[watch.Kind]NewsKind{
	watch.Started: NewsStarted, watch.Ended: NewsEnded, watch.Asked: NewsAsked, watch.Answered: NewsAnswered,
	watch.Remarked: NewsRemarked, watch.Withdrawn: NewsWithdrawn, watch.Waiting: NewsWaiting, watch.Moved: NewsMode, watch.Voices: NewsVoices, watch.Settled: NewsSettled,
}

// Watch tells a window what happens in all conversations: first the turns that
// run and the questions that wait now, then every change as it comes. Any number
// can watch, and a slow one holds up nothing. A window's own turns are told as
// well; Event.Turn says which they are. The reply itself comes from Follow. The
// stream is closed when ctx ends and when Marshal closes.
func (h *Head) Watch(ctx context.Context) <-chan News {
	in, out := h.board.Watch(ctx), make(chan News)
	go func() {
		defer close(out)
		for n := range in {
			news := News{silence: n.Silence, Kind: fromWatchKind[n.Kind], Conversation: n.Conversation, Turn: n.Turn, Question: n.Question, PermissionMode: n.Mode, Remark: n.Remark}
			news.Question.Answer, news.Question.Words = n.Answer, n.Words
			select {
			case out <- news:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

// EngineStatus on NewsStarted reads the current wait for one voice. An empty
// seat means the lead. Quiet time begins at dispatch and restarts on every
// engine event. Zero means no active send. Ignore alive unless known is true.
func (n News) EngineStatus(who Seat) (quietSince time.Time, alive, known bool) {
	if n.silence != nil {
		switch who {
		case "", SeatLead:
			return n.silence.Lead.Status()
		case SeatSecond:
			return n.silence.Second.Status()
		}
	}
	return time.Time{}, false, false
}

func (h *Head) processProbe(handle Session) func() bool {
	check := h.needs.Engine.ProcessAlive
	if check == nil {
		return nil
	}
	return func() bool { return check(handle) }
}
