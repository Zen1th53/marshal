package marshal

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/work"
)

// main had changed after another Accept, and the connection was made again, which is the normal
// course. Logs counted that among the errors.
func TestAConnectionMadeAgainIsNoFailure(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	r.noteMerge("run", "", false, work.Delivery{}, fmt.Errorf("The connection no longer fits. %w", work.ErrConnectingAgain))
	r.noteOrdered(work.Happening{What: "merge", Title: "Greet", Text: "has to wait: The connection no longer fits.", Chat: true})
	r.noteMerge("run", "", false, work.Delivery{}, errors.New("There is a conflict."))
	lines, err := r.opened.LastLines(50)
	if err != nil {
		t.Fatal(err)
	}
	putOff, failed := 0, 0
	for _, l := range lines {
		if l.Kind != "merge" {
			continue
		}
		if strings.Contains(lineShown(l), "has to wait: The connection no longer fits.") && l.Text == "Accept has to wait." {
			putOff++
		}
		if strings.Contains(lineShown(l), "failed") {
			failed++
		}
	}
	if putOff != 2 || failed != 1 {
		t.Errorf("%d waiting, %d failed: %+v", putOff, failed, lines)
	}
}

// Accept asked to choose first whether the branch is connected, which is right. Activity and Logs
// called that a failed merge, in red.
func TestAnAcceptThatAsksForAChoiceIsNoFailure(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	r.noteMerge("run", "", false, work.Delivery{}, fmt.Errorf("Nothing was merged yet. Choose whether to connect the branch.%w", asked{}))
	lines, err := r.opened.LastLines(50)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lines {
		if l.Kind == "merge" {
			if l.Text != "Accept has to wait." || strings.Contains(lineShown(l), "failed") {
				t.Errorf("shown as %q: %q", l.Text, lineShown(l))
			}
			return
		}
	}
	t.Error("nothing is said")
}

// asked is what an Accept gives while a choice is open: it has no words of its own.
type asked struct{}

func (asked) Error() string { return "" }
func (asked) Unwrap() error { return work.ErrNotYet }
