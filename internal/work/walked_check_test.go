//go:build unix

package work

import (
	"context"
	"strings"
	"testing"
)

// A project that was no tree before has no accepted map. Every worker was told to run the tree
// check there, and every report said that the project could not be checked.
func TestNoCheckIsOrderedThatCannotBeMade(t *testing.T) {
	const nothing = "The project tree check could not verify this project because no map was accepted yet."
	for _, refused := range []bool{false, true} {
		var found TreeFindings
		if refused {
			found = TreeFindings{{File: "price/node.json", Line: 1, Rule: "— The card cannot be read.", Fix: "Correct the card."}}
		}
		h, _ := playedWorker(t, oldShop, "price", "price", found, "")
		var orders []string
		h.needs.Engine.Send = func(_ context.Context, _ Session, m Message) <-chan Event { // it does what it is told
			orders = append(orders, m.Text)
			report := "I updated price/price.go."
			if strings.Contains(strings.ToLower(m.Text), "run the tree check") {
				report += " " + nothing
			}
			ch := make(chan Event, 2)
			ch <- Event{Kind: TextPiece, Text: report}
			ch <- Event{Kind: Finished}
			close(ch)
			return ch
		}
		h.needs.CheckTree = func(context.Context, TreeChange) (string, error) {
			if len(orders) < 2 && refused {
				return "", found
			}
			return "", nil
		}
		if run := built(t, h, "price"); strings.Contains(run.Report, nothing) {
			t.Errorf("refused %v: the report says: %s", refused, run.Report)
		}
		if !strings.Contains(orders[0], "could not verify") {
			t.Error("the worker is not asked what it left open")
		}
	}
	t.Run("and one that can be made still is", func(t *testing.T) {
		h, sent := playedWorker(t, oldShop, "price", "price", nil, "Done.")
		h.needs.CanCheckTree = func() bool { return true }
		if built(t, h, "price"); !strings.Contains((*sent)[0], "\nRun the tree check and report what you could not verify. Request only") {
			t.Error((*sent)[0])
		}
	})
}
