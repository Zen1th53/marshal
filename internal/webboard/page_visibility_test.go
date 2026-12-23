package webboard

import (
	"context"
	"encoding/json"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

func TestWorkControlsPreserveTypedBindings(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if output, err := nodeCommand(t, node, "testdata/commands.cjs").CombinedOutput(); err != nil {
		t.Fatalf("work controls: %v\n%s", err, output)
	}
}

func TestActionConfirmationAndReceiptInteractions(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if output, err := nodeCommand(t, node, "testdata/actions.cjs").CombinedOutput(); err != nil {
		t.Fatalf("action interactions: %v\n%s", err, output)
	}
}

func TestConsoleShell(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := nodeCommand(t, node, "testdata/console-shell.cjs").CombinedOutput(); err != nil {
		t.Fatalf("console shell: %v\n%s", err, out)
	}
}

// nodeCommand is a node program that ends before the test run is cut off: the
// run ends without cleaning up, and a script that hangs would stay behind.
func nodeCommand(t *testing.T, node string, args ...string) *exec.Cmd {
	t.Helper()
	ctx := t.Context()
	if end, ok := t.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, end.Add(-min(time.Until(end)/5, 10*time.Second)))
		t.Cleanup(cancel)
	}
	cmd := exec.CommandContext(ctx, node, args...)
	cmd.WaitDelay = time.Second // a child of the script may hold its output
	return cmd
}

func TestArchitectureReviewPage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := nodeCommand(t, node, "testdata/architecture-review.cjs").CombinedOutput(); err != nil {
		t.Fatalf("architecture review panel: %v\n%s", err, out)
	}
}

// A decision card draws every typed choice it offers and sends each by its
// own id; the server mints one token per choice.
func TestDecisionRendersAllAvailableActions(t *testing.T) {
	b := vm.Board{Decision: &vm.Decision{Kind: "ask", Title: "Marshal asks · which", Summary: "s", Revision: "ask:1", Choices: []vm.Choice{
		{ID: "card.choose", Value: "ask:0", Key: "⏎", Label: "one"}, {ID: "card.choose", Value: "ask:1", Key: "c", Label: "two"},
		{ID: "card.choose", Value: "ask:2", Key: "e", Label: "three"}, {ID: "card.choose", Value: "ask:3", Key: "q", Label: "four"},
		{ID: "plan.comment", Key: "k", Label: "comment", Local: true},
	}}}
	f := FromBoard(b)
	keys := ActionKeys(f)
	for _, c := range f.Decision.Choices {
		if got := slices.Contains(keys, ChoiceToken(c.ID, c.Value)); got == c.Local {
			t.Errorf("choice %+v listed=%v", c, got)
		}
	}
	other := f
	d := *f.Decision
	d.Revision = "ask:2"
	other.Decision = &d
	if CardID(other) == CardID(f) {
		t.Fatal("a new revision is the same card")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := nodeCommand(t, node, "testdata/decisions.cjs").CombinedOutput(); err != nil {
		t.Fatalf("decision rendering: %v\n%s", err, out)
	}
}
