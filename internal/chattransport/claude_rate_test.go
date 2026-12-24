//go:build governed

package chattransport

import (
	"context"
	"testing"
)

// Every process has its own totals: the reply after an exit is not compared
// with the process before it.
func TestClaudeMeasuresRepliesPerProcess(t *testing.T) {
	c, r, p := startClaude(t, "")
	reply := func(p *fakeProc, result string, tokens, ms int64) {
		t.Helper()
		p.emit(t, `{"type":"system","subtype":"init","session_id":"rate-per-process","model":"claude-opus"}`, result)
		e := next(t, c.Events())
		for e.Kind != EventResult {
			e = next(t, c.Events())
		}
		if tokens == 0 {
			if e.Usage != nil {
				t.Fatalf("an unknown usage is given as %d tokens in %d ms", *e.Usage.OutputTokens, *e.Usage.ModelMs)
			}
			return
		}
		if e.Usage == nil || *e.Usage.OutputTokens != tokens || *e.Usage.ModelMs != ms {
			t.Fatalf("usage %+v, want %d tokens in %d ms", e.Usage, tokens, ms)
		}
	}
	reply(p, `{"type":"result","subtype":"success","session_id":"rate-per-process","duration_api_ms":2000,"modelUsage":{"claude-opus":{"outputTokens":100}}}`, 100, 2000)

	p.exit()
	for next(t, c.Events()).Kind != EventExit {
	}
	if err := c.Send(context.Background(), Turn{ID: "again", Text: "again"}); err != nil {
		t.Fatal(err)
	}
	p = <-r.started
	reply(p, `{"type":"result","subtype":"success","session_id":"rate-per-process","duration_api_ms":9000,"modelUsage":{"claude-opus":{"outputTokens":5000}}}`, 0, 0)
	reply(p, `{"type":"result","subtype":"success","session_id":"rate-per-process","duration_api_ms":11000,"modelUsage":{"claude-opus":{"outputTokens":5300}}}`, 300, 2000)
}
