//go:build linux

package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestConsoleManualDeliverySkippedCheck(t *testing.T) {
	for _, tc := range []struct {
		name    string
		skipped bool
		want    vm.RunState
	}{
		{"verified", false, vm.RunDoneChecked},
		{"skipped with verification commit", true, vm.RunDoneUnchecked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := flowRun(marshal.Closed, 1, 1, 0)
			run.Settings.WorkMode = marshal.WorkModeManual
			run.ManualVerificationCommit = "checked"
			run.FinalCheckSkipped = tc.skipped
			in := flowWith(run, nil, nil)
			in.manual, in.lastRun = true, closedManualFlowPanel(in.panel)
			line := flowNowLine(in)
			if !line.ManualDelivered || line.ManualDeliveryChecked != (tc.want == vm.RunDoneChecked) {
				t.Fatalf("delivered=%t checked=%t for skipped=%t", line.ManualDelivered, line.ManualDeliveryChecked, tc.skipped)
			}
			b := vm.Board{LastRun: in.lastRun, Top: flowTop(in), NowLine: line, Plan: flowPlan(in), Inbox: flowInbox(in)}
			applyFromYou(in, &b)
			if got := vm.ProjectConsole(b).Run; got != tc.want {
				t.Fatalf("Console run = %q, want %q", got, tc.want)
			}
		})
	}
}
