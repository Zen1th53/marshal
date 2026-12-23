package app

import (
	"slices"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// allowedCall is a tool call that the owner allowed and that is not over yet.
type allowedCall struct {
	id, call string
	turn     chattransport.TurnID
	over     []func()
}

// allow tells the views that the owner allowed a tool call. It runs before the
// provider hears of it, so that nothing the call does can come first.
func (t *hostChatTurns) allow(seen chattransport.Observation) {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := allowedCall{id: seen.Ask.ID, call: seen.Call, turn: seen.Turn}
	for v := range t.views {
		if allowed := v.observed().Allowed; allowed != nil {
			if over := allowed(*seen.Ask); over != nil {
				c.over = append(c.over, over)
			}
		}
	}
	if len(c.over) > 0 {
		t.allowed = append(t.allowed, c)
	}
}

// callsOver ends the allowed calls that a step of the provider says are done: the
// call by its result, and what is left of a turn by its end.
func (t *hostChatTurns) callsOver(seen chattransport.Observation) {
	switch seen.Event.Kind {
	case chattransport.EventToolResult:
		t.endCalls(func(c allowedCall) bool {
			return slices.ContainsFunc([]string{seen.Call, seen.Event.ToolID}, func(id string) bool { return id != "" && (id == c.call || id == c.id) })
		})
	case chattransport.EventResult:
		turn := seen.Turn
		if turn == "" {
			turn = chattransport.TurnID(seen.Event.TurnID)
		}
		t.endCalls(func(c allowedCall) bool { return turn == "" || c.turn == "" || c.turn == turn })
	}
}

func (t *hostChatTurns) endCalls(done func(allowedCall) bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.allowed = slices.DeleteFunc(t.allowed, func(c allowedCall) bool {
		if !done(c) {
			return false
		}
		for _, over := range c.over {
			over()
		}
		return true
	})
}
