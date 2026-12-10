package tmux

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/tmux/tmuxtest"
)

// The person's opt-outs on the `marshal` command line must reach the control
// centre inside tmux even when the tmux server was already running without
// them: the server gives a new session, window or respawn its own environment,
// not the launching client's. Uses a real tmux on an isolated socket directory.
func TestOperatorLaunchesCarryCodexHomePastRunningServer(t *testing.T) {
	_ = tmuxtest.New(t)
	base, err := os.MkdirTemp("", "mxenv")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(base)
	root := filepath.Join(base, "root")
	for _, dir := range []string{root} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// The server starts without the opt-outs, as a server started by an
	// earlier launch, another project or the person's own tmux would.
	start := exec.Command(tmuxtest.RealBinary(), "new-session", "-d", "-s", "first", "sleep 60")
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "MARSHAL_CLOUD_ENDPOINT=") && !strings.HasPrefix(e, "MARSHAL_NO_UPDATE_CHECK=") && !strings.HasPrefix(e, "MARSHAL_WEB_OPEN=") {
			if !strings.HasPrefix(e, "CODEX_HOME=") && !strings.HasPrefix(e, RoleTurnTimeoutEnv+"=") {
				start.Env = append(start.Env, e)
			}
		}
	}
	start.Env = append(start.Env, "CODEX_HOME=/old/server/home")
	if out, err := start.CombinedOutput(); err != nil {
		t.Skipf("tmux server unavailable: %v %s", err, out)
	}
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
	t.Setenv("MARSHAL_NO_UPDATE_CHECK", "1")
	t.Setenv("MARSHAL_WEB_OPEN", "0")
	t.Setenv("CODEX_HOME", "/caller/home with spaces")
	t.Setenv(RoleTurnTimeoutEnv, "")
	env := LauncherEnv()
	if strings.Join(env, " ") != "MARSHAL_CLOUD_ENDPOINT=off MARSHAL_NO_UPDATE_CHECK=1 MARSHAL_WEB_OPEN=0 "+RoleTurnTimeoutEnv+"= CODEX_HOME=/caller/home with spaces" {
		t.Fatalf("LauncherEnv = %q", env)
	}
	probe := func(name string) []string {
		return []string{"/bin/sh", "-c", `printf '%s|%s|%s|%s' "$MARSHAL_CLOUD_ENDPOINT" "$MARSHAL_NO_UPDATE_CHECK" "$MARSHAL_WEB_OPEN" "$CODEX_HOME" > "$0.tmp" && mv "$0.tmp" "$0"; sleep 30`, filepath.Join(root, name)}
	}
	ctx := context.Background()
	if err := NewOperatorSession(ctx, "second", root, "main", env, probe("session.out")); err != nil {
		t.Fatal(err)
	}
	if err := NewOperatorWindowWithEnv(ctx, "first", "win", root, env, probe("window.out")); err != nil {
		t.Fatal(err)
	}
	if err := RespawnOperatorWindowIn(ctx, "first:0", root, env, probe("respawn.out")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"session.out", "window.out", "respawn.out"} {
		path := filepath.Join(root, name)
		var got []byte
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if got, err = os.ReadFile(path); err == nil {
				break
			}
		}
		if string(got) != "off|1|0|/caller/home with spaces" {
			t.Fatalf("%s: child saw MARSHAL_CLOUD_ENDPOINT|MARSHAL_NO_UPDATE_CHECK|MARSHAL_WEB_OPEN|CODEX_HOME = %q, want %q", name, got, "off|1|0|/caller/home with spaces")
		}
	}
}

func TestLauncherEnvLeavesUnsetVariablesOut(t *testing.T) {
	for _, key := range []string{RoleTurnTimeoutEnv, "CODEX_HOME"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "")
	os.Unsetenv("MARSHAL_CLOUD_ENDPOINT")
	t.Setenv("MARSHAL_NO_UPDATE_CHECK", "")
	t.Setenv("MARSHAL_WEB_OPEN", "")
	os.Unsetenv("MARSHAL_WEB_OPEN")
	if got := strings.Join(LauncherEnv(), " "); got != "MARSHAL_NO_UPDATE_CHECK=" {
		t.Fatalf("LauncherEnv = %q, want only the set (empty) update opt-out", got)
	}
	if got := strings.Join(envArgs([]string{"A=1", "", "B="}), " "); got != "-e A=1 -e B=" {
		t.Fatalf("envArgs = %q", got)
	}
}
