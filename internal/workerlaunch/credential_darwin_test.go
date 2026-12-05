//go:build darwin

package workerlaunch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/statepath"
)

// A confined worker must reach the system DNS resolver, or every provider
// fails with ENOTFOUND before it can call its API.
func TestWorkerCanReachDarwinResolver(t *testing.T) {
	if _, err := os.Stat(darwinResolverSocket); err != nil {
		t.Skipf("resolver socket unavailable: %v", err)
	}
	path := filepath.Join(credentialDirectory(t), "credential")
	if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/usr/bin/python3", "-I", "-c", `import socket,sys
s=socket.socket(socket.AF_UNIX)
s.settimeout(5)
s.connect(sys.argv[1])
s.close()`, darwinResolverSocket)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME")}
	if err := prepare(cmd, path); err != nil {
		t.Fatal(err)
	}
	profile := cmd.Args[2]
	quotedResolver := strconv.Quote(darwinResolverSocket)
	for _, required := range []string{
		`(allow network-outbound (literal ` + quotedResolver + `))`,
		`(deny file-write* (literal ` + quotedResolver + `))`,
		`(deny file-write-unlink (literal "/private/var/run"))`,
	} {
		if !strings.Contains(profile, required) {
			t.Fatalf("Darwin profile missing resolver boundary %q", required)
		}
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("confined worker cannot reach the DNS resolver: %v: %s", err, output)
	}
}

func TestDarwinCodexUsesMarshalProfile(t *testing.T) {
	if err := exec.Command("/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", "/usr/bin/true").Run(); err != nil {
		t.Skipf("test runner is already sandboxed: %v", err)
	}
	path := filepath.Join(credentialDirectory(t), "credential")
	if err := os.WriteFile(path, []byte("credential"), 0600); err != nil {
		t.Fatal(err)
	}
	root, bin := t.TempDir(), t.TempDir()
	codexHome, sharedTemp := t.TempDir(), t.TempDir()
	for _, name := range []string{"config.toml", "auth.json", "unrelated"} {
		if err := os.WriteFile(filepath.Join(codexHome, name), []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(root, statepath.DirName)
	if err := os.MkdirAll(filepath.Join(state, "marshal"), 0700); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(state, "state.db")
	if err := os.WriteFile(db, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	codex := filepath.Join(bin, "codex")
	script := `#!/bin/sh
set -eu
test "$1" = "-c"
test "$2" = 'sandbox_mode="danger-full-access"'
test ! -r "$STATE/state.db"
if (printf 'modified' > "$STATE/state.db") 2>/dev/null; then exit 7; fi
mkdir -p "$STATE/marshal/plan/tasks" "$STATE/proposals"
for file in "$STATE/marshal/plan/REQUIREMENTS.md" "$STATE/marshal/plan/00_INDEX.md" \
	"$STATE/marshal/plan/tasks/task-1.md" "$STATE/marshal/plan-draft.json" "$STATE/marshal/plan-draft.json.ready"; do
	printf '%s\n' 'planner output' > "$file"
done
printf '%s\n' '{"action":"memory","id":"candidate"}' > "$TMPDIR/proposal"
mv "$TMPDIR/proposal" "$STATE/proposals/request.json"
for file in "$STATE/marshal/unrelated.json" "$STATE/marshal/plan/unrelated.md" \
	"$STATE/marshal/plan/tasks/unrelated.txt" "$STATE/proposals/unrelated.txt"; do
	if touch "$file" 2>/dev/null; then exit 8; fi
done
mkdir "$CODEX_HOME/sessions"
touch "$CODEX_HOME/sessions/rollout.jsonl" "$CODEX_HOME/state_5.sqlite-wal"
case "$TMPDIR" in
	"$STATE"/marshal/codex-tmp-*) ;;
	*) exit 4 ;;
esac
touch "$TMPDIR/scratch"
for file in "$CODEX_HOME/config.toml" "$CODEX_HOME/auth.json" "$CODEX_HOME/unrelated"; do
	test "$(cat "$file")" = "original"
	if (printf 'modified' > "$file") 2>/dev/null; then exit 5; fi
done
if touch "$SHARED_TMPDIR/scratch" 2>/dev/null; then exit 6; fi
if touch "$PWD/source" 2>/dev/null; then exit 3; fi
`
	if err := os.WriteFile(codex, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	nested := exec.Command("/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", "/usr/bin/true")
	if err := prepare(nested, path); err != nil {
		t.Fatal(err)
	}
	if output, err := nested.CombinedOutput(); err == nil || !strings.Contains(string(output), "sandbox_apply: Operation not permitted") {
		t.Fatalf("nested sandbox: %v: %s", err, output)
	}
	cmd := exec.Command(codex, "-c", `default_permissions="marshal_planner"`, "exec")
	cmd.Dir = root
	state, err := filepath.EvalSymlinks(state)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(os.Environ(), "STATE="+state, "CODEX_HOME="+codexHome, "TMPDIR="+sharedTemp, "SHARED_TMPDIR="+sharedTemp)
	// The launch scrubs variables that point at the operator credential.
	if err := prepare(cmd, path); err != nil {
		t.Fatal(err)
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("outer sandbox only: %v: %s", err, output)
	}
}
