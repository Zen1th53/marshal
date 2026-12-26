package marshal

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
)

// The terminal is told at once which engines there are, with a word that more is coming, and
// then their models.
func TestTerminalIsToldEarly(t *testing.T) {
	alone(t)
	e := slow{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9)}, make(chan struct{}), new(atomic.Int32)}
	r := beginWith(t, e, t.TempDir(), t.TempDir())
	defer r.close()
	needs := r.needsOfTerminal(nil)
	began := time.Now()
	all, _, err := needs.Engines(t.Context())
	if err != nil || len(all) == 0 || !all[0].Coming || time.Since(began) > 2*time.Second {
		t.Fatalf("after %v: %+v %v", time.Since(began), all, err)
	}
	close(e.may)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		all, _, err = needs.Engines(t.Context())
		if err == nil && len(all) > 0 && !all[0].Coming && len(all[0].Models) > 0 {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("the models did not come: %+v %v", all, err)
		}
	}
}
