//go:build governed

package model

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestLaneCapIgnoresLegacyConcurrency(t *testing.T) {
	r := run(task("T-1", marshal.Dispatched))
	_, cap := marshal.EffectiveWorkerLimits(marshal.DefaultSettings())
	if got, want := Project(Snapshot{RunID: "R1", Run: r}, nil).Run.LaneCap, cap; got != want {
		t.Fatalf("unset cap = %d, want the default concurrency %d", got, want)
	}
}
