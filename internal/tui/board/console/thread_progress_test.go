package console

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

func TestThreadProgress(t *testing.T) {
	start := time.Unix(100, 0)
	view := ThreadView{Cols: 80, Rows: 12, Interactive: true, Plain: true, Now: start.Add(5 * time.Second),
		Merges: map[string][]string{"first": {"order-1 merged"}}}
	thread := vm.Thread{Available: true, Turns: []vm.ThreadTurn{
		{ID: "first", Prompt: "Merge it", State: vm.ThreadComplete},
		{ID: "next", Prompt: "Check it", State: vm.ThreadRunning, TurnFigures: vm.TurnFigures{StartedAt: &start},
			Blocks: []vm.ThreadBlock{{ID: 3, Kind: chattransport.EventToolUse, State: vm.ThreadRunning, Text: "Read"}}},
	}}
	layout := view.Layout(thread)
	rows := layout.Render(ThreadScroll{})
	if strings.Count(strings.Join(rows, "\n"), "order-1 merged") != 1 {
		t.Fatal(rows)
	}
	for _, row := range rows {
		if strings.Contains(row, "5s") && strings.Contains(row, "Read") {
			return
		}
	}
	t.Fatal(rows)
}
