//go:build linux

package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// A value only the workspace knows to be secret leaves the host in none of the
// words about a worker.
func TestHostViewMasksWhatAWorkerDoes(t *testing.T) {
	const secret = "synthetic-value-4821"
	window, _ := attachedWindows(t).open(true)
	window.mu.Lock()
	window.state.KnownSecrets = []string{secret}
	window.mu.Unlock()
	m := window.marshalSession()
	m.mu.Lock()
	m.runID = "RUN-1"
	m.mu.Unlock()
	worker := boardmodel.Worker{ID: "claude-1", TaskID: "T1", Last: "last " + secret, Wait: "wait " + secret}
	worker.Liveness.LastAction, worker.Liveness.Note = "action "+secret, "note "+secret
	worker.Liveness.LaneActivity = marshal.LaneActivity{Doing: "running " + secret, TodoTotal: 1, TodoNow: "todo " + secret, Notice: "notice " + secret}
	window.attached.mu.Lock()
	window.attached.view = hostView{Host: "h", RunID: "RUN-1", Workers: []boardmodel.Worker{worker}}
	window.attached.mu.Unlock()
	window.hostWriter = &hostViewWriter{soon: make(chan struct{}, 1), id: "h"}
	raw, err := json.Marshal(window.hostViewNow())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Errorf("the value is in the frame: %s", raw)
	}
	for _, word := range []string{"last ", "wait ", "action ", "note ", "running ", "todo ", "notice "} {
		if !strings.Contains(string(raw), word) {
			t.Errorf("%q is lost: %s", word, raw)
		}
	}
}
