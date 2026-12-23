package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/hostwatch"
)

// Fresh readings replace the guard's own warnings. Notes of other kinds stay
// where they are, and what the caller gave is not changed.
func TestFreshHostWarningsKeepOtherNotes(t *testing.T) {
	note := control.HostWarning{Rule: "disk_full", Reason: "The disk is almost full"}
	old := control.HostWarning{Rule: control.Ref(hostRuleLowMemory), Reason: "Memory is running low", Reading: "1 GB of memory free"}
	told := []control.HostWarning{old, note}
	hot := control.HostObservation{Sample: hostwatch.Sample{CPUPackageTempC: 96, CPUPackageTempCKnown: true}, State: hostwatch.State{ActiveRules: map[string]bool{hostRuleHot: true}}}
	for _, c := range []struct {
		name string
		told []control.HostWarning
		now  control.HostObservation
		want []string
	}{
		{"it is over", told, control.HostObservation{}, []string{"disk_full"}},
		{"another one now", told, hot, []string{"disk_full", hostRuleHot}},
		{"the first one", nil, hot, []string{hostRuleHot}},
		{"nothing at all", nil, control.HostObservation{}, nil},
	} {
		got := FreshHostWarnings(c.told, c.now)
		if len(got) != len(c.want) {
			t.Errorf("%s: %+v", c.name, got)
			continue
		}
		for i, rule := range c.want {
			if string(got[i].Rule) != rule {
				t.Errorf("%s: %+v, want %v", c.name, got, c.want)
			}
		}
	}
	if got := FreshHostWarnings(told, hot); got[1].Reading != "CPU at 96 °C" || got[0] != note {
		t.Errorf("the warnings are %+v", got)
	}
	if told[0] != old || told[1] != note {
		t.Errorf("the caller's own list changed: %+v", told)
	}
}
