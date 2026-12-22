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

// A Node.js script that cannot start inside the task boundary is refused in
// plain words, before the sign-in is asked for. One whose files the boundary
// shows, a shell script and a native program are not.
func TestNodeScriptWithoutItsFilesIsRefusedInPlainWords(t *testing.T) {
	bin := t.TempDir()
	codex := filepath.Join(bin, "codex")
	script := func(content string) {
		t.Helper()
		if err := os.WriteFile(codex, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	script("#!/usr/bin/env node\nimport x\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if workerlaunch.OSConfinement && runtime.GOOS == "linux" {
		r := openNetpolRuntime(t)
		asked := false
		r.SetPermissionSink(func(permission.Request) { asked = true })
		_, err := r.VerifyMarshalWorker(t.Context(), "codex", "gpt-test")
		if err == nil || !strings.Contains(err.Error(), "is a Node.js script") || strings.Contains(err.Error(), "127") || asked {
			t.Fatalf("npm Codex = %v (asked for the sign-in: %v)", err, asked)
		}
		if reason := roleCheckReason(err, "gpt-test"); !strings.Contains(reason, "is a Node.js script") {
			t.Fatalf("the planner's reason is %q", reason)
		}
	} else if err := confinedNodeScriptRefusal("codex", codex); err != nil {
		t.Fatalf("refused without a boundary: %v", err)
	}
	withNode, without := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(withNode, "node"), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	installed, err := filepath.EvalSymlinks(bin)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, provider string
		path, visible  string
		refused        bool
	}{
		{"system Node.js and system package", "codex", withNode, installed, false},
		{"system package, Node.js elsewhere", "codex", without, installed, true},
		{"system Node.js, package elsewhere", "codex", withNode, without, true},
		{"one-file script with system Node.js", "claude", withNode, without, false},
		{"one-file script without Node.js", "claude", without, without, true},
	} {
		if err := nodeScriptRefusal(tc.provider, codex, []string{tc.path}, []string{tc.visible}); (err != nil) != tc.refused {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	for _, content := range []string{"#!/bin/sh\nexit 0\n", "\x7fELF node\n"} {
		script(content)
		if err := nodeScriptRefusal("codex", codex, nil, nil); err != nil {
			t.Fatalf("%q was refused: %v", content, err)
		}
	}
}

// A lookup that failed in a command Codex ran is not Codex's own.
func TestCommandLookupFailureIsNotTheEngines(t *testing.T) {
	own, commands := codexDiagnostics([]byte(`{"type":"item.completed","item":{"type":"command_execution","aggregated_output":"failed to lookup address information","exit_code":6}}`))
	if got := EngineBoundaryRefusal("codex", own, commands); own != "" || got != "" {
		t.Fatalf("own = %q, refusal = %q", own, got)
	}
}
