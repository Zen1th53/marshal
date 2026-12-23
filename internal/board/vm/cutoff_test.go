package vm

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// A build that ended early says who ended it, what its worker said last and
// where its files are.
func TestCutOffSaysWhoStoppedItAndWhatIsLeft(t *testing.T) {
	task := marshal.Task{PlanTaskID: "order-1", State: marshal.Queued}
	a := marshal.ManualAttempt{TaskID: "order-1", Stage: "build", Phase: "building", Finished: time.Now(), Outcome: marshal.ManualInterrupted}
	if !a.KeepReply("I wrote\nthe file · as asked") || a.KeepReply("again") || !a.KeepCheckout("/p/work/order-1") {
		t.Fatalf("phase = %q", a.Phase)
	}
	c := CutOffBuild(task, []marshal.ManualAttempt{a}, "/p")
	if c == nil || c.Kept != "work/order-1" || !c.Finished || c.Reply != "I wrote the file · as asked" || c.Stopped {
		t.Fatalf("cut off = %+v", c)
	}
	if label := c.Label(); !strings.Contains(label, "not checked: I wrote the file") || !strings.Contains(label, "kept in work/order-1") {
		t.Errorf("label = %q", label)
	}
	a.Outcome = marshal.ManualStopped
	c = CutOffBuild(task, []marshal.ManualAttempt{a}, "/p")
	if c == nil || c.Ask("order-1") != "you stopped the build of order-1: build it again" || c.Note() != StoppedNote {
		t.Fatalf("stopped = %+v", c)
	}
}
