package workerlaunch_test

import (
	"context"
	"io"
	"os"
	"runtime"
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
		check(t, result.Stdout, err)
	})
}
