package conversation

import (
	"strings"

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

func (live *running) noteAsked(q Question) {
	live.mu.Lock()
	defer live.mu.Unlock()
	live.asked[q.ID] = q
}

// reach says how an answer reaches the engine.
func (live *running) reach(pass func(question, choice string) error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	live.pass = pass
}

// passOn gives an answer to who asked: Marshal itself or the engine.
func (live *running) passOn(question, choice string) error {
	live.mu.Lock()
	own, pass := live.asking[question], live.pass
	live.mu.Unlock()
	if own != nil {
		own <- choice // there is room for the one answer
		return nil
	}
	return pass(question, choice)
}

// replies says that the engine has got the message, so that something can be added.
func (live *running) replies(handle Session, m Message) {
	live.adding.Lock()
	defer live.adding.Unlock()
	live.handle = handle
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

// repeats is what the engine is told when it, or another one, had the message before.
func (live *running) repeats() string {
	if live.arrived != "" {
		return live.arrived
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
