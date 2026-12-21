package webboard

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestFrameMasksPrivateLogFields(t *testing.T) {
	b := fixtureRunning()
	token := strings.Repeat("a", 19) + strings.Repeat("b", 24)
	private := " ?t=" + token + " --password violet"
	const masked = " ?t=… --password [redacted]"
	b.Lanes.Items[0].Name = "worker" + private
	b.Lanes.Items[0].Task = "task" + private
	b.Steps.Items[0].Text = "step" + private
	safe := marshal.ManualAttempt{RequestID: "first", RunID: "run", TaskID: b.Tasks[0].ID,
		Stage: "write", Phase: "finished", Outcome: "done"}
	attempt := marshal.ManualAttempt{RequestID: "second", RunID: "run", TaskID: b.Tasks[0].ID,
		Stage: "review" + private, Phase: "finished" + private, Outcome: "done" + private}
	b.Tasks[0].ManualAttempts = []marshal.ManualAttempt{safe, attempt}

	f := FromBoard(b)
	// Check the projection before encodeFrame's extra token parameter masking.
	body, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), token) || strings.Contains(string(body), "violet") {
		t.Fatal("private log value reached the serialized frame")
	}
	if f.Lanes.Items[0].Name != "worker"+masked || f.Lanes.Items[0].Task != "task"+masked || f.Steps.Items[0].Text != "step"+masked {
		t.Error("lane or step lost ordinary text or failed to mask private values")
	}
	want := attempt
	want.Stage, want.Phase, want.Outcome = "review"+masked, "finished"+masked, "done"+masked
	if got := f.Tasks[0].ManualAttempts; len(got) != 2 || got[0] != safe || got[1] != want {
		t.Error("unexpected Manual attempt details or IDs")
	}
	if b.Tasks[0].ManualAttempts[1] != attempt || b.Lanes.Items[0].Name != "worker"+private ||
		b.Lanes.Items[0].Task != "task"+private || b.Steps.Items[0].Text != "step"+private {
		t.Error("FromBoard modified the source board")
	}
}
