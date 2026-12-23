//go:build linux

package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// After a delivery every request that needs an answer makes the top line YOUR
// TURN. What belongs to the finished run or holds nothing up does not.
func TestTopLineOfAFinishedRunWithEachRequest(t *testing.T) {
	inbox := func(r permission.Request) func(*flowIn) {
		return func(in *flowIn) { in.v.board.Inbox = append(in.v.board.Inbox, boardmodel.NewInboxItem(r)) }
	}
	memory := "YOUR TURN"
	if marshal.ManualSafeguardsOptional {
		memory = "READY" // offered in Manual, nothing waits on it
	}
	for name, c := range map[string]struct {
		add  func(*flowIn)
		want string
	}{
		"nothing":          {func(*flowIn) {}, "READY"},
		"what is next":     {func(in *flowIn) { in.v.next = &nextCard{RunID: "R-1"} }, "READY"},
		"changed files":    {func(in *flowIn) { in.v.guard = &guardAlert{paths: []string{"a.go"}} }, "YOUR TURN"},
		"the Marshal asks": {func(in *flowIn) { in.v.ask = &askCard{Question: "Which colour?"} }, "YOUR TURN"},
		"requirements":     {func(in *flowIn) { in.v.req = &reqCard{} }, "YOUR TURN"},
		"a plan change":    {func(in *flowIn) { in.v.change = &changeCard{runID: "R-1"} }, "YOUR TURN"},
		"a plan":           {func(in *flowIn) { in.v.gates = []ownerGate{{key: "p", kind: "plan", title: "approve it"}} }, "YOUR TURN"},
		"an answered plan": {func(in *flowIn) { in.v.gates = []ownerGate{{key: "p", kind: "plan", title: "approve it", sent: true}} }, "READY"},
		"network access":   {inbox(permission.Request{Kind: "egress", Object: "example.invalid:443"}), "YOUR TURN"},
		"a tool":           {inbox(permission.Request{Kind: "marshal-command", Object: "/marshal merge a", TaskID: "a"}), "YOUR TURN"},
		"a memory":         {inbox(permission.Request{Kind: "memory", Object: "synthetic note"}), memory},
		"memory and network": {func(in *flowIn) {
			inbox(permission.Request{Kind: "memory", Object: "synthetic note"})(in)
			inbox(permission.Request{Kind: "egress", Object: "example.invalid:443"})(in)
		}, "YOUR TURN"},
	} {
		run := flowRun(marshal.Closed, 1, 1, 0)
		run.Settings.WorkMode = marshal.WorkModeManual
		in := flowWith(run, nil, nil)
		in.manual, in.lastRun = true, true
		c.add(&in)
		if got := flowTop(in).State; got != c.want {
			t.Errorf("%s: the top line says %s, want %s", name, got, c.want)
		}
	}
}
