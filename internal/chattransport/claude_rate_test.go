package chattransport

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/usage"
)

// Every process has its own totals: the reply after an exit is not compared
// with the process before it.
func TestClaudeMeasuresRepliesPerProcess(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	c, r, p := startClaude(t, "")
	reply := func(p *fakeProc, result string) {
		t.Helper()
		p.emit(t, `{"type":"system","subtype":"init","session_id":"rate-per-process","model":"claude-opus"}`, result)
		for next(t, c.Events()).Kind != EventResult {
		}
	}
	want := func(rate float64, samples int) {
		t.Helper()
		if got, n, _ := usage.ClaudeTurnRate(c.SessionID()); got != rate || n != samples {
			t.Fatalf("speed %v over %d replies, want %v over %d", got, n, rate, samples)
		}
	}
	reply(p, `{"type":"result","subtype":"success","session_id":"rate-per-process","duration_api_ms":2000,"modelUsage":{"claude-opus":{"outputTokens":100}}}`)
	want(50, 1)

	p.exit()
	for next(t, c.Events()).Kind != EventExit {
	}
	if err := c.Send(context.Background(), Turn{ID: "again", Text: "again"}); err != nil {
		t.Fatal(err)
	}
	p = <-r.started
	reply(p, `{"type":"result","subtype":"success","session_id":"rate-per-process","duration_api_ms":9000,"modelUsage":{"claude-opus":{"outputTokens":5000}}}`)
	want(50, 1)
	reply(p, `{"type":"result","subtype":"success","session_id":"rate-per-process","duration_api_ms":11000,"modelUsage":{"claude-opus":{"outputTokens":5300}}}`)
	want(100, 2)
}
