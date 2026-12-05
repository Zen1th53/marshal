//go:build governed && darwin

package workerlaunch

import (
	"context"
	"errors"
	"net"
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
	if _, err := prepare(cmd, path); err != nil {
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
mkdir "$CODEX_HOME/sessions" "$CODEX_HOME/thread-writer-locks"
touch "$CODEX_HOME/thread-writer-locks/maintenance.lock" "$CODEX_HOME/thread-writer-locks/thread.lock"
touch "$CODEX_HOME/sessions/rollout.jsonl" "$CODEX_HOME/state_5.sqlite-wal"
case "$TMPDIR" in
	"$STATE"/marshal/codex-tmp-*) ;;
	*) exit 4 ;;
esac
touch "$TMPDIR/scratch"
printf 'refreshed' > "$CODEX_HOME/.auth-aB013z"
mv -f "$CODEX_HOME/.auth-aB013z" "$CODEX_HOME/auth.json"
test "$(cat "$CODEX_HOME/auth.json")" = refreshed
for file in "$CODEX_HOME/config.toml" "$CODEX_HOME/unrelated"; do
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
	if _, err := prepare(nested, path); err != nil {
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
	cleanup, err := prepare(cmd, path)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("outer sandbox only: %v: %s", err, output)
	}
}

func TestDarwinCodexScratchCleanup(t *testing.T) {
	if err := exec.Command("/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", "/usr/bin/true").Run(); err != nil {
		t.Skipf("test runner is already sandboxed: %v", err)
	}
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", home)
	binary := filepath.Join(root, "codex")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\ntouch \"$TMPDIR/scratch\"\nexit 9\n"), 0700); err != nil {
		t.Fatal(err)
	}
	opts := []string{"-c", `default_permissions="marshal_planner"`}
	command := append([]string{binary}, opts...)
	for _, launch := range []struct {
		name string
		run  func() error
	}{
		{"exec startup failure", func() error {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			cmd := exec.CommandContext(ctx, binary, opts...)
			cmd.Dir = root
			_, err := Start(cmd)
			return err
		}},
		{"exec process exit", func() error {
			cmd := exec.Command(binary, opts...)
			cmd.Dir = root
			return Run(cmd)
		}},
		{"tmux command exit", func() error {
			argv, cleanup, err := CommandInDir(command, root, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(cleanup)
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Dir = root
			return cmd.Run()
		}},
	} {
		t.Run(launch.name, func(t *testing.T) {
			err := launch.run()
			if launch.name == "exec startup failure" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("expected startup failure, got %v", err)
				}
			} else if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 9 {
				t.Fatalf("expected the child to exit with status 9, got %v", err)
			}
			if dirs, err := filepath.Glob(filepath.Join(statepath.Path(root, "marshal"), "codex-tmp-*")); err != nil || len(dirs) != 0 {
				t.Fatalf("scratch directories after launch = %q, %v", dirs, err)
			}
		})
	}
}

func TestDarwinCodexKeepsIPNetworking(t *testing.T) {
	if err := exec.Command("/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", "/usr/bin/true").Run(); err != nil {
		t.Skipf("test runner is already sandboxed: %v", err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	root := t.TempDir()
	binary := filepath.Join(root, "codex")
	script := "#!/bin/sh\nexec /usr/bin/nc -z -w 2 127.0.0.1 " + strconv.Itoa(listener.Addr().(*net.TCPAddr).Port) + "\n"
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "-c", `default_permissions="marshal_planner"`)
	cmd.Dir = root
	cleanup, err := prepare(cmd, filepath.Join(credentialDirectory(t), "credential"))
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Codex tool cannot use the outer profile's IP access: %v: %s", err, out)
	}
}
