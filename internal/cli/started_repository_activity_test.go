package cli

import (
	"reflect"
	"strings"
	"testing"
)

// The child reads the line ahead of native provider arguments, never as a
// session name, and a session relaunch does not repeat it.
func TestStartedRepositoryFlagIsReadAndNotRelaunched(t *testing.T) {
	line := "Started a new Git repository for this project in ~/Desktop/x (first commit: empty)."
	argv := tuiChildArgv("marshal", line, []string{"--codex", "resume", "--last"})
	if argv[2] != telemetryChildFlag {
		t.Fatalf("child flag moved: %q", argv)
	}
	options := parseWorkspaceArgs(argv[3:])
	if options.startedRepository != line || options.sessionID != "default-session" || !reflect.DeepEqual(options.nativeCodex, []string{"resume", "--last"}) {
		t.Fatalf("options %+v", options)
	}
	if got := tuiChildArgv("marshal", "", []string{"S1"}); !reflect.DeepEqual(got, []string{"marshal", "tui", telemetryChildFlag, "S1"}) {
		t.Fatalf("no started line changed the command: %q", got)
	}
	for _, a := range relaunchArgs("marshal", argv[3:], "SESSION-2", true) {
		if strings.HasPrefix(a, startedRepositoryFlag) {
			t.Fatalf("relaunch repeats the started line: %q", a)
		}
	}
}
