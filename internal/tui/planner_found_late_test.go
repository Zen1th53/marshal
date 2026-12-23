//go:build linux

package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

// The launch screen is open because no engine can plan. An engine that can
// plan closes it and starts the held chat once; one that cannot changes nothing.
func TestEngineFoundWhileTheLaunchScreenIsOpen(t *testing.T) {
	reset := time.Now().Add(3 * time.Hour)
	for name, tc := range map[string]struct {
		left  float64
		saved string
	}{
		"can plan":     {94, "claude"},
		"still cannot": {0, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("PATH", t.TempDir())
			t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
			installPickerStubs(t, "codex")
			w := pickerWorkspace(t, quotaLeft("codex", 0, reset))
			starts := 0
			w.launch.pending = append(w.launch.pending, func() { starts++ })
			if !w.decideMarshalPicker(t.Context()) || !w.pickerOpen() {
				t.Fatal("the launch screen did not open")
			}

			installPickerStubs(t, "claude")
			InvalidateProbeCache()
			t.Cleanup(InvalidateProbeCache)
			w.usage.readFn = func(time.Time) []usage.Quota {
				return []usage.Quota{quotaLeft("codex", 0, reset), quotaLeft("claude", tc.left, reset)}
			}
			for range 2 {
				w.choosePlannerNow(t.Context())
			}
			found := tc.saved != ""
			if w.pickerOpen() == found {
				t.Errorf("the screen is open: %v", w.pickerOpen())
			}
			if got := loadDefaultProvider(w.providerRoot()); got != tc.saved {
				t.Errorf("saved engine %q, want %q", got, tc.saved)
			}
			want := 0
			if found {
				want = 1
			}
			if starts != want {
				t.Errorf("the chat started %d times, want %d", starts, want)
			}
			if held := len(w.launch.pending); held != 1-want {
				t.Errorf("%d starts are held", held)
			}
		})
	}
}
