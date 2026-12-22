//go:build governed

package workerlaunch_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/sandbox"
	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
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

// A readable credential is not the only route to owner authority: a program of
// the owner that takes orders through a socket can read it for the worker, as a
// live tmux server would. Exercise the production launch paths with such a
// program, rather than testing only a direct boundary invocation.
func TestProductionLaunchPathsExcludeOwnerSockets(t *testing.T) {
	home, err := os.MkdirTemp("", "op-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", "")
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	directory := tmuxshim.SocketDir(t)
	socket := tmuxshim.ListenSocket(t, filepath.Join(directory, "external.sock"))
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
	order := "cat " + strconv.Quote(secretPath) + " > " + strconv.Quote(marker)
	if err := socket.Run(order); err != nil {
		t.Fatalf("host control: %v", err)
	}
	copied, err := os.ReadFile(marker)
	if err != nil || string(copied) != string(secret) {
		t.Fatalf("host control did not execute: %v", err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	argv := tmuxshim.SocketClient(t, socket.Path, order)
	// The verifier sees only the folder it checks, so its client lives there.
	client := filepath.Join(directory, "client")
	program, err := os.ReadFile(argv[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(client, program, 0700); err != nil {
		t.Fatal(err)
	}
	args := argv[1:]
	// The client's own report of the refusal shows that the launch worked and
	// that the socket, not something else, was out of reach.
	assertGate := func(t *testing.T, check error) {
		t.Helper()
		// Removing it keeps one breach from failing the next launch path too.
		if err := os.Remove(marker); !os.IsNotExist(err) {
			t.Fatalf("production worker reached external owner socket: %v", err)
		}
		if check != nil {
			t.Fatal(check)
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
		result, _ := manager.Run(ctx, adapter.Command{Path: client, Args: args})
		assertGate(t, socket.CheckRefused(result.Stdout))
	})
	t.Run("final-verifier", func(t *testing.T) {
		if !sandbox.HostExecutionPreferred() && runtime.GOOS != "linux" {
			t.Skip("governed verification requires Linux")
		}
		control, err := worker.RunVerification(ctx, directory, []string{"/bin/echo", "confined"}, 10*time.Second, 4096)
		if err != nil || control.ExitCode != 0 || string(control.Stdout) != "confined\n" {
			t.Fatalf("verification launch control: %+v %v", control, err)
		}
		result, err := worker.RunVerification(ctx, directory, append([]string{client}, args...), 10*time.Second, 4096)
		// The sandboxed verifier refuses to create a Unix socket at all, and
		// ends the run with its own report before the client can print one.
		if err != nil && strings.Contains(err.Error(), "verification socket refused") {
			if !strings.Contains(err.Error(), fmt.Sprintf("socket-family-%d-", syscall.AF_UNIX)) {
				t.Fatalf("verifier refused something other than a Unix socket: %v", err)
			}
			assertGate(t, socket.CheckUntouched())
			return
		}
		assertGate(t, socket.CheckRefused(result.Stdout))
	})

	t.Run("native", func(t *testing.T) {
		handle, err := driver.LaunchSession(ctx, "test", client, directory, args, os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-handle.Done():
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		observed, _, _ := handle.Outcome()
		assertGate(t, socket.CheckRefused([]byte(observed.Output)))
	})
	t.Run("chat-stream", func(t *testing.T) {
		process, err := (chattransport.ExecRunner{}).Start(ctx, client, directory, args, os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		defer process.Kill()
		process.Stdin().Close()
		output, err := io.ReadAll(process.Stdout())
		if err != nil {
			t.Fatal(err)
		}
		_ = process.Wait()
		assertGate(t, socket.CheckRefused(output))
	})
}
