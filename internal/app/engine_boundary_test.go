package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/verification"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// A final check whose engine could not start its sandbox, or find its server,
// inside the governed boundary says that in one sentence. Anywhere else the
// same words are reported as they were.
func TestFinalCheckNamesTheBoundaryThatStoppedTheEngine(t *testing.T) {
	confined := workerlaunch.OSConfinement && runtime.GOOS == "linux"
	const verdict = `printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"head\":\"expected\",\"verdict\":\"fail\",\"findings\":[\"could not read the files\"]}"}}'` + "\n"
	for _, tc := range []struct{ name, script, want, never string }{
		{"own sandbox", `printf '%s\n' '{"type":"item.completed","item":{"type":"command_execution","command":"git show","aggregated_output":"bwrap: Failed to make / slave: Permission denied\n","exit_code":1,"status":"failed"}}'` + "\n" + verdict,
			"Codex could not start its own sandbox", ""},
		{"name lookup", `printf '%s\n' '{"type":"error","message":"account/read failed: workspace routing discovery timed out (code -32603)"}'` + "\nexit 1\n",
			"Codex could not look up its server's address", "exit status 1"},
		// The model's own words are not evidence.
		{"model prose", `printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"head\":\"expected\",\"verdict\":\"fail\",\"findings\":[\"bwrap: Failed to make / slave: Permission denied\"]}"}}'` + "\n",
			"", "Codex could not"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "codex"), []byte("#!/bin/sh\n"+tc.script), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
			cli := &MarshalCLI{Provider: "codex", Dir: root}
			_, err := cli.VerifyEvidence(requiredMarshalTestContext(t, cli), marshal.Run{}, "expected", verification.Session{})
			if err == nil {
				t.Fatal("a refused final check passed")
			}
			first, _, _ := strings.Cut(err.Error(), "\n")
			if !confined {
				if strings.Contains(err.Error(), "governed edition's boundary") {
					t.Fatalf("unconfined failure blames the boundary: %v", err)
				}
				return
			}
			if !strings.Contains(first, tc.want) || tc.want != "" && !strings.Contains(first, "the default edition runs Codex without that boundary") {
				t.Fatalf("final check says %q, want %q", first, tc.want)
			}
			if tc.never != "" && strings.Contains(err.Error(), tc.never) {
				t.Fatalf("final check says %q", err)
			}
		})
	}
}
