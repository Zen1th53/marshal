package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/hostwatch"
)

func TestHostViewShowsHeatLevelWithoutDegrees(t *testing.T) {
	const none = "no package temperature sensor"
	for _, c := range []struct {
		name   string
		sample hostwatch.Sample
		want   string
		not    []string
	}{
		{"level only", hostwatch.Sample{ThermalPressure: "heavy"}, "heat heavy · degrees unknown", []string{none, "°C"}},
		{"nothing known", hostwatch.Sample{}, none, []string{"heat"}},
		{"degrees known", hostwatch.Sample{ThermalPressure: "heavy", CPUPackageTempC: 71, CPUPackageTempCKnown: true}, "package 71 °C", []string{none, "degrees unknown"}},
	} {
		c.sample.At = time.Unix(1000, 0)
		snap := hostSnapshot{Policy: hostwatch.DefaultPolicy(), Samples: []hostwatch.Sample{c.sample}}
		for _, width := range []int{60, 120} {
			v := boardVisual{theme: NewTheme(ThemeNoColor, true, false)}
			got := strings.Join(v.hostCPU(snap, width), "\n")
			if !strings.Contains(got, c.want) {
				t.Errorf("%s, width %d: no %q in\n%s", c.name, width, c.want, got)
			}
			for _, not := range c.not {
				if strings.Contains(got, not) {
					t.Errorf("%s, width %d: %q in\n%s", c.name, width, not, got)
				}
			}
		}
	}
}
