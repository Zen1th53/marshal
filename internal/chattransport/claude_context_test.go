//go:build governed

package chattransport

import (
	"context"
	"testing"
)

// Claude answers /context without a model and then reports no model time in
// place of the total. That turn has no usage, and the reply after it is counted
// from the reply before.
func TestClaudeContextBetweenTwoReplies(t *testing.T) {
	c, _, p := startClaude(t, "")
	for _, turn := range []struct {
		id, result string
		tokens, ms int64
	}{
		{"first", `{"type":"result","subtype":"success","session_id":"context","duration_api_ms":2000,"modelUsage":{"claude-opus":{"outputTokens":100}}}`, 100, 2000},
		{"/context", `{"type":"result","subtype":"success","session_id":"context","duration_api_ms":0,"modelUsage":{"claude-opus":{"outputTokens":100}}}`, 0, 0},
		{"second", `{"type":"result","subtype":"success","session_id":"context","duration_api_ms":5000,"modelUsage":{"claude-opus":{"outputTokens":350}}}`, 250, 3000},
	} {
		if err := c.Send(context.Background(), Turn{ID: turn.id, Text: turn.id}); err != nil {
			t.Fatal(err)
		}
		p.readTurn(t)
		p.emit(t, `{"type":"system","subtype":"init","session_id":"context","model":"claude-opus"}`, turn.result)
		e := next(t, c.Events())
		for e.Kind != EventResult {
			e = next(t, c.Events())
		}
		if e.TurnID != turn.id || e.IsError {
			t.Fatalf("%s: result %+v", turn.id, e)
		}
		switch {
		case turn.tokens == 0:
			if e.Usage != nil {
				t.Fatalf("%s used %+v, but no model", turn.id, e.Usage)
			}
		case e.Usage == nil || *e.Usage.OutputTokens != turn.tokens || *e.Usage.ModelMs != turn.ms:
			t.Fatalf("%s: usage %+v, want %d tokens in %d ms", turn.id, e.Usage, turn.tokens, turn.ms)
		}
	}
}
