package webboard

import (
	"encoding/json"
	"os/exec"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

func TestConsoleFirstUse(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	card := firstUseFrame([]vm.ProviderLimits{
		{Provider: "claude", Dispatch: true, State: vm.LimitUsable},
		{Provider: "agy", Dispatch: true, State: vm.LimitUsable, Stale: true},
		{Provider: "codex", Dispatch: true, State: vm.LimitNotInstalled, Stale: true},
	}, firstUseSetup{})
	fixture, err := json.Marshal(card)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, "testdata/console-first.cjs", string(fixture)).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
