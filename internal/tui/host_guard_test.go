package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// fakeCapSink records the guard's Activity lines.
type fakeCapSink struct {
	why   string
	cap   int
	lines []string
}

func (f *fakeCapSink) Dispatching() (int, string) {
	if f.why != "" {
		return 0, f.why
	}
	return f.cap, ""
}
func (f *fakeCapSink) Activity(msg string) { f.lines = append(f.lines, msg) }

// The workspace sink reads the dispatching run and writes Activity lines; it
// asks the owner for nothing.
func TestWorkspaceLaneCapSink(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	sink := workspaceLaneCapSink{w}
	if _, why := sink.Dispatching(); why == "" {
		t.Fatal("no run, yet the sink reports one dispatching")
	}
	w.mu.Lock()
	w.state.Marshal = &MarshalPanel{RunID: "R-1", State: marshal.Dispatching, run: marshal.Run{State: marshal.Dispatching}}
	w.mu.Unlock()
	_, want := marshal.EffectiveWorkerLimits(marshal.Settings{})
	if n, why := sink.Dispatching(); why != "" || n != want {
		t.Fatalf("Dispatching = %d %q", n, why)
	}
	if got := len(w.permissions.queue.Take(false)); got != 0 {
		t.Fatalf("the sink queued %d requests", got)
	}
}
