package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/tmux"
)

func TestTUIChildFailureReachesParentTerminal(t *testing.T) {
	dir := gitDirectory(t)
	if _, stderr, code := runCLI(t, dir, "init"); code != 0 {
		t.Fatal(stderr)
	}
	fake := filepath.Join(t.TempDir(), "tmux")
	// Execute the real child command after invalidating the child's startup
	// preconditions. A handled refusal must be visible and stay local.
	script := fmt.Sprintf(`#!/bin/sh
case "$1" in
 has-session) exit 1 ;;
 new-session)
   rm -- %q
   shift 8
   while [ "$1" = -e ]; do
     case "$2" in MARSHAL_TUI_INSTANCE=*) export "$2";; esac
     shift 2
   done
   MARSHAL_TEST_TUI_PROCESS=1 TMUX=isolated MARSHAL_TEST_TMUX_BINARY="$0" "$@"
   exit 0 ;;
 attach-session) echo '[exited]' ;;
esac
`, filepath.Join(dir, "CAPABILITIES.yaml"))
	if err := os.WriteFile(fake, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(fake)
	t.Cleanup(tmux.ResetBinaryPath)
	t.Setenv("TMUX", "")
	var stdout, stderr bytes.Buffer
	c := &command{root: dir, stdout: &stdout, stderr: &stderr}
	err := c.launchOrAttachTmux(t.Context(), dir, nil)
	if err == nil {
		t.Fatalf("child refusal returned success: %q %q", &stdout, &stderr)
	}
	for _, want := range []string{"Marshal isn't set up in this project yet.", "Run `marshal init` here."} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q in error: %v", want, err)
		}
	}
	if _, reportable := bugreport.AsReportable(err); reportable || strings.Contains(stdout.String(), "[exited]") {
		t.Fatalf("attached to or offered to report a refused TUI: %s %v", &stdout, err)
	}
}
