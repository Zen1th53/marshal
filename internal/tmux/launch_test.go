package tmux

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

func TestRespawnSeparatesOperatorAndWorkerAuthority(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, err := workerlaunch.EnsureOperator(t.Context()); err != nil {
		t.Fatal(err)
	}
	credential, _ := workerlaunch.CredentialPath()
	dir := t.TempDir()
	fake := filepath.Join(dir, "tmux")
	// Execute the respawn argv after removing tmux's options. Like tmux,
	// -e K=V sets K in the pane, so a token passed that way is still seen.
	script := "#!/bin/sh\nshift\nwhile [ \"$#\" -gt 0 ]; do\ncase \"$1\" in\n-t|-c) shift 2 ;;\n-e) export \"$2\"; shift 2 ;;\n-k) shift ;;\n*) break ;;\nesac\ndone\nexec \"$@\"\n"
	if err := os.WriteFile(fake, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	SetBinaryPath(fake)
	defer ResetBinaryPath()
	t.Setenv("MARSHAL_OPERATOR_TOKEN", "server-canary")
	operator := []string{"/bin/sh", "-c", `test -r "$1" && test "$MARSHAL_OPERATOR_TOKEN" = server-canary`, "operator", credential}
	if err := RespawnOperatorWindowIn(t.Context(), "%1", dir, nil, operator); err != nil {
		t.Fatalf("trusted client lost operator authority: %v", err)
	}
	worker := []string{"/bin/sh", "-c", `test -z "$MARSHAL_OPERATOR_TOKEN" && { [ "$2" = false ] || test ! -r "$1"; }`, "worker", credential, strconv.FormatBool(workerlaunch.OSConfinement)}
	if err := RespawnPaneIn(t.Context(), "%1", dir, worker); err != nil {
		t.Fatalf("worker respawn did not isolate operator authority: %v", err)
	}
}

func TestLargeWindowCommandPreservesLiteralArguments(t *testing.T) {
	for _, respawn := range []bool{false, true} {
		name := "new"
		if respawn {
			name = "respawn"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TMPDIR", dir)
			fake := filepath.Join(dir, "tmux")
			// Model tmux's bounded command message, then run the pane command.
			script := `#!/bin/sh
size=0
for arg do size=$((size + ${#arg} + 1)); done
if [ "$size" -ge 16384 ]; then echo 'command too long' >&2; exit 1; fi
shift
while [ "$#" -gt 0 ]; do
  case "$1" in
    -t|-n|-c|-e) shift 2 ;;
    -k|-d) shift ;;
    *) break ;;
  esac
done
exec "$@"
`
			if err := os.WriteFile(fake, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			SetBinaryPath(fake)
			defer ResetBinaryPath()
			output := filepath.Join(dir, "output")
			injected := filepath.Join(dir, "injected")
			prompt := strings.Repeat("MARSHAL PROTOCOL\n", 1600) + "'\"; touch " + injected + "\n$(false) `false` \\ end"
			command := []string{"/bin/sh", "-c", `printf '%s' "$1" > "$2"`, "fixture", prompt, output}
			var err error
			if respawn {
				err = RespawnPaneIn(context.Background(), "%1", dir, command)
			} else {
				err = NewWindow(context.Background(), "test", "chat", dir, nil, command)
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(output)
			if err != nil || string(got) != prompt {
				t.Fatalf("prompt changed: bytes=%d, err=%v", len(got), err)
			}
			if _, err := os.Stat(injected); !os.IsNotExist(err) {
				t.Fatalf("prompt executed as shell code: %v", err)
			}
			leftovers, err := filepath.Glob(filepath.Join(dir, "marshal-tmux-launch-*"))
			if err != nil || len(leftovers) != 0 {
				t.Fatalf("launch files were not removed: %v, %v", leftovers, err)
			}
		})
	}
}

func TestLargeWindowCommandCleansUpAfterLaunchFailure(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	fake := filepath.Join(dir, "tmux")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	SetBinaryPath(fake)
	defer ResetBinaryPath()
	if err := NewWindow(context.Background(), "test", "chat", dir, nil, []string{"codex", strings.Repeat("prompt", 4000)}); err == nil {
		t.Fatal("launch failure was lost")
	}
	leftovers, err := filepath.Glob(filepath.Join(dir, "marshal-tmux-launch-*"))
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("failed launch left files: %v, %v", leftovers, err)
	}
}
