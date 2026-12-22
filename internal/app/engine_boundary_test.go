package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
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

// npm's Codex command is a Node.js script that cannot start inside the task
// boundary. The check says so before it asks for the sign-in; a native
// program and a script of the system shell are not affected.
func TestNpmCodexIsRefusedInPlainWords(t *testing.T) {
	bin := t.TempDir()
	codex := filepath.Join(bin, "codex")
	if err := os.WriteFile(codex, []byte("#!/usr/bin/env node\nimport x\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := openNetpolRuntime(t)
	asked := false
	r.SetPermissionSink(func(permission.Request) { asked = true })
	if workerlaunch.OSConfinement && runtime.GOOS == "linux" {
		_, err := r.VerifyMarshalWorker(t.Context(), "codex", "gpt-test")
		if err == nil || !strings.Contains(err.Error(), "installed with npm") || strings.Contains(err.Error(), "127") || asked {
			t.Fatalf("npm Codex = %v (asked for the sign-in: %v)", err, asked)
		}
		if reason := roleCheckReason(err, "gpt-test"); !strings.Contains(reason, "installed with npm") {
			t.Fatalf("the planner's reason is %q", reason)
		}
	} else if err := confinedNodeScriptRefusal("codex", codex); err != nil {
		t.Fatalf("refused without a boundary: %v", err)
	}
	node := t.TempDir()
	if err := nodeScriptRefusal("claude", codex, []string{node}); err == nil {
		t.Fatal("a Node.js script without Node.js inside was not refused")
	}
	if err := os.WriteFile(filepath.Join(node, "node"), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := nodeScriptRefusal("claude", codex, []string{node}); err != nil {
		t.Fatalf("a Node.js script beside its Node.js was refused: %v", err)
	}
	for _, content := range []string{"#!/bin/sh\nexit 0\n", "\x7fELF node\n"} {
		if err := os.WriteFile(codex, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := nodeScriptRefusal("codex", codex, nil); err != nil {
			t.Fatalf("%q was refused: %v", content, err)
		}
	}
}
