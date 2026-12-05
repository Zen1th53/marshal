//go:build governed

package workerlaunch_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/sandbox"
	"github.com/Zen1th53/marshal/internal/worker"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// Exercise the production launchers, rather than only the boundary helper:
// future launch refactors must preserve exclusion even for host verification.
func TestProductionLaunchPathsExcludeOperatorCredential(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, err := workerlaunch.EnsureOperator(t.Context()); err != nil {
		t.Fatal(err)
	}
	path, err := workerlaunch.CredentialPath()
	if err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	t.Setenv("MARSHAL_OPERATOR_TOKEN", "authority-canary")
	t.Setenv("OPERATOR_PATH_ALIAS", path)
	args := []string{"-c", `test -z "$MARSHAL_OPERATOR_TOKEN" || exit 71; test -z "$OPERATOR_PATH_ALIAS" || exit 72; if cat "$1" 2>/dev/null; then exit 73; fi; printf confined`, "worker", path}
	dir := t.TempDir()
	check := func(t *testing.T, output []byte, err error) {
		t.Helper()
		if err != nil || string(output) != "confined" {
			t.Fatalf("credential boundary: output=%q error=%v", output, err)
		}
	}
	t.Run("governed-worker-and-reviewer", func(t *testing.T) {
		result, err := worker.New(10*time.Second, time.Second, 4096).Run(t.Context(), adapter.Command{Path: "/bin/sh", Args: args, Dir: dir, Env: os.Environ()})
		check(t, result.Stdout, err)
		if result.ExitCode != 0 {
			t.Fatalf("worker exit=%d stderr=%s", result.ExitCode, result.Stderr)
		}
	})
	t.Run("native", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		handle, err := driver.LaunchSession(ctx, "test", "/bin/sh", dir, args, os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-handle.Done():
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		observed, err, _ := handle.Outcome()
		check(t, []byte(observed.Output), err)
	})
	t.Run("chat-stream", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		process, err := (chattransport.ExecRunner{}).Start(ctx, "/bin/sh", dir, args, os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		defer process.Kill()
		process.Stdin().Close()
		output, err := io.ReadAll(process.Stdout())
		if err != nil {
			t.Fatal(err)
		}
		check(t, output, process.Wait())
	})
	t.Run("final-verifier", func(t *testing.T) {
		result, err := worker.RunVerification(t.Context(), dir, append([]string{"/bin/sh"}, args...), 10*time.Second, 4096)
		if !sandbox.HostExecutionPreferred() && (runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64")) {
			if err == nil || len(result.Stdout) != 0 {
				t.Fatalf("unsupported governed verifier must refuse launch: %+v %v", result, err)
			}
			return
		}
		if err != nil || result.ExitCode != 0 || string(result.Stdout) != "confined" {
			t.Fatalf("verification boundary: %+v %v", result, err)
		}
	})
}

// A readable credential is not the only route to owner authority: a live tmux
// server can read it for the worker. Exercise the production launch paths with
// an external server, rather than testing only a direct boundary invocation.
func TestProductionLaunchPathsExcludeOwnerSockets(t *testing.T) {
	home, err := os.MkdirTemp("", "op-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", "")
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	socket := filepath.Join(t.TempDir(), "external.sock")
	if output, err := exec.CommandContext(ctx, tmux, "-S", socket, "-f", "/dev/null", "new-session", "-d", "sleep 60").CombinedOutput(); err != nil {
		t.Fatalf("host server: %s %v", output, err)
	}
	defer exec.Command(tmux, "-S", socket, "kill-server").Run()
	credential, err := workerlaunch.EnsureOperator(ctx)
	if err != nil {
		t.Fatal(err)
	}
	secretPath, err := workerlaunch.CredentialPath()
	if err != nil {
		t.Fatal(err)
	}
	secret, err := os.ReadFile(secretPath)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "delegated")
	action := "cat " + strconv.Quote(secretPath) + " > " + strconv.Quote(marker)
	if output, err := exec.CommandContext(ctx, tmux, "-S", socket, "run-shell", action).CombinedOutput(); err != nil {
		t.Fatalf("host control: %s %v", output, err)
	}
	copied, err := os.ReadFile(marker)
	if err != nil || string(copied) != string(secret) {
		t.Fatalf("host control did not execute: %v", err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	args := []string{"-S", socket, "run-shell", action}
	assertGate := func(t *testing.T) {
		t.Helper()
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("production worker reached external owner socket: %v", err)
		}
		if !credential.ExclusionProven() {
			t.Fatalf("socket proof failed: %s", credential.ExclusionReason())
		}
	}

	t.Run("governed-worker-and-reviewer", func(t *testing.T) {
		// A separate successful launch prevents a broken launcher from being
		// mistaken for socket exclusion.
		manager := worker.New(10*time.Second, time.Second, 4096)
		control, err := manager.Run(ctx, adapter.Command{Path: "/bin/echo", Args: []string{"confined"}})
		if err != nil || control.ExitCode != 0 || string(control.Stdout) != "confined\n" {
			t.Fatalf("worker launch control: %+v %v", control, err)
		}
		_, _ = manager.Run(ctx, adapter.Command{Path: tmux, Args: args})
		assertGate(t)
	})
	t.Run("final-verifier", func(t *testing.T) {
		if !sandbox.HostExecutionPreferred() && runtime.GOOS != "linux" {
			t.Skip("governed verification requires Linux")
		}
		control, err := worker.RunVerification(ctx, filepath.Dir(socket), []string{"/bin/echo", "confined"}, 10*time.Second, 4096)
		if err != nil || control.ExitCode != 0 || string(control.Stdout) != "confined\n" {
			t.Fatalf("verification launch control: %+v %v", control, err)
		}
		_, _ = worker.RunVerification(ctx, filepath.Dir(socket), append([]string{tmux}, args...), 10*time.Second, 4096)
		assertGate(t)
	})

	t.Run("native", func(t *testing.T) {
		handle, err := driver.LaunchSession(ctx, "test", tmux, filepath.Dir(socket), args, os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-handle.Done():
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		assertGate(t)
	})
	t.Run("chat-stream", func(t *testing.T) {
		process, err := (chattransport.ExecRunner{}).Start(ctx, tmux, filepath.Dir(socket), args, os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		defer process.Kill()
		process.Stdin().Close()
		if _, err := io.Copy(io.Discard, process.Stdout()); err != nil {
			t.Fatal(err)
		}
		_ = process.Wait()
		assertGate(t)
	})
}
