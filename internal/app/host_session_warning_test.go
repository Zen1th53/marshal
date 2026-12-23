package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// The facts of a hosted conversation carry the warnings of the machine that
// runs it, and drop them when the machine is calm again.
func TestHostedConversationCarriesTheMachineWarning(t *testing.T) {
	chat, _ := startHosted(t, chattransport.Capabilities{})
	polling, play := tracedPolling(t)
	chat.host.runtime.pollingService.Store(polling)
	play(calmReading(), 40)
	if got := chat.facts().Signals.Warnings; len(got) != 0 {
		t.Fatalf("a calm machine warns: %+v", got)
	}
	low := calmReading()
	low.availGiB = 3
	play(low, 5)
	want := control.HostWarning{Rule: hostRuleLowMemory, Reason: "Memory is running low", Reading: "3 GB of 66 GB memory free",
		Suggestion: "Close programs you do not need, or use fewer workers"}
	if got := chat.facts().Signals.Warnings; len(got) != 1 || got[0] != want {
		t.Fatalf("warnings %+v, want %+v", got, want)
	}
	play(calmReading(), 90)
	if got := chat.facts().Signals.Warnings; len(got) != 0 {
		t.Fatalf("the warning stayed: %+v", got)
	}
}
