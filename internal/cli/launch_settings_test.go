package cli

import (
	"reflect"
	"testing"
)

// MARSHAL_OPENCODE_MODEL set for one launch (`MARSHAL_OPENCODE_MODEL=… marshal`)
// must reach the control centre, which runs on Marshal's own tmux server and
// so does not inherit the launching shell's environment.
func TestLaunchSettingsReachTheControlCentreChild(t *testing.T) {
	argv := []string{"marshal", "tui", telemetryChildFlag}
	env := map[string]string{"MARSHAL_OPENCODE_MODEL": " opencode/some-free-model ", "OTHER": "x"}
	got := withLaunchSettings(argv, func(k string) string { return env[k] })
	want := []string{"env", "MARSHAL_OPENCODE_MODEL=opencode/some-free-model", "marshal", "tui", telemetryChildFlag}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("child argv: %q, want %q", got, want)
	}
	if got := withLaunchSettings(argv, func(string) string { return "" }); !reflect.DeepEqual(got, argv) {
		t.Fatalf("argv changed with no launch setting: %q", got)
	}
}
