package conversation

import (
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/reply"
)

// What other goroutines and the running turn read of each other.

// given returns the answer a question has got and what the user wrote with it.
func (live *running) given(question string) (answer, words string) {
	answer = live.desk.Given(question)
	live.mu.Lock()
	defer live.mu.Unlock()
	return answer, live.words[question]
}

func (live *running) wrote(question, words string) {
	live.mu.Lock()
	defer live.mu.Unlock()
	live.words[question] = words
}

// byUser reports whether the user pressed Stop. A turn also ends when Marshal or the
// window that sent the message is closed.
func (live *running) byUser() bool { return live.stoppedByUser(SeatLead) }

// stoppedByUser is byUser for the reply of one of two models.
func (live *running) stoppedByUser(who Seat) bool {
	live.mu.Lock()
	defer live.mu.Unlock()
	return live.held || live.halted[who]
}

type request struct {
	Question
	target EngineChoice
}

func (live *running) noteAsked(q Question, target EngineChoice) {
	live.mu.Lock()
	defer live.mu.Unlock()
	live.asked[q.ID] = request{q, target}
}

// replies says that the engine has got the message, so that something can be added.
func (live *running) replies(handle Session, mode string, m Message, revision string) {
	live.adding.Lock()
	defer live.adding.Unlock()
	live.handle, live.mode, live.revision = handle, mode, revision
	live.target = EngineChoice{Engine: m.Engine, Account: m.Account, Model: m.Model, Effort: m.Effort, PermissionMode: m.PermissionMode}
}

// replied says that the reply is over. It returns what was added too late for
// the reply to have shown it.
func (live *running) replied() []reply.Part {
	live.adding.Lock()
	defer live.adding.Unlock()
	live.handle = nil
	var parts []reply.Part
	for {
		select {
		case a := <-live.added:
			parts = append(parts, reply.Part{Added: &a})
			live.tell(Event{Kind: AddedToTurn, Added: added(a)})
		default:
			return parts
		}
	}
}

func (live *running) writtenAt() time.Time {
	if live.queued {
		return live.queuedAt
	}
	return live.sent
}

// repeats is what the engine is told when it, or another one, had the message before.
func (live *running) repeats(p Replay, t Turn) string {
	if live.arrived != "" && p.Check(append([]string{live.turn}, t.sources()...), live.writtenAt(), t.Text, live.arrived) {
		return reply.Limited(live.arrived)
	}
	if live.again {
		return reply.Lost()
	}
	return ""
}

func inFront(texts ...string) string {
	var all []string
	for _, text := range texts {
		if text != "" {
			all = append(all, text)
		}
	}
	return strings.Join(all, "\n\n")
}
