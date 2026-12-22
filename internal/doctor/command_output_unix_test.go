//go:build unix

package doctor

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/testutil/processcheck"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
	"golang.org/x/sys/unix"
)

func TestCommandOutputDiagnostics(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	out, err := runBounded(t.Context(), commandOutput, "/bin/sh", "-c", "echo version; echo warning >&2")
	if err != nil || out != "version\n" {
		t.Fatalf("success = %q, %v", out, err)
	}
	out, err = runBounded(t.Context(), commandOutput, "/bin/sh", "-c", "echo partial; echo unavailable >&2; exit 3")
	var exit *exec.ExitError
	if out != "" || !errors.As(err, &exit) || exit.ExitCode() != 3 || !strings.HasSuffix(err.Error(), ": unavailable") {
		t.Fatalf("failure = %q, %v", out, err)
	}
}

func TestCommandOutputRefusesInvalidBoundary(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, ".marshal-operator"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := runBounded(t.Context(), commandOutput, "/bin/sh", "-c", "echo ran"); err == nil || out != "" {
		t.Fatalf("invalid credential boundary allowed probe: %q, %v", out, err)
	}
}

func TestCommandOutputStreamLimit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, redirect := range []string{"", " >&2"} {
		out, err := runBounded(t.Context(), commandOutput, "/bin/sh", "-c", "head -c 1048577 /dev/zero"+redirect)
		if out != "" || !errors.Is(err, workerlaunch.ErrProviderOutputLimit) {
			t.Fatalf("redirect %q: output length %d, limit error = %t", redirect, len(out), errors.Is(err, workerlaunch.ErrProviderOutputLimit))
		}
	}
}

func TestCommandOutputInheritedPipes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, tc := range []struct {
		name, finish string
	}{
		{"success", "exit 0"},
		{"failure", "exit 3"},
		{"cancel", "wait"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lifetime := processcheck.NewLifetimePipe(t, "probe descendant")
			// Keep the descendant blocked with both output pipes open. Closing
			// the gate on test failure also releases a leaked fixture.
			dir := t.TempDir()
			gate, ready := filepath.Join(dir, "gate"), filepath.Join(dir, "ready")
			for _, path := range []string{gate, ready} {
				if err := unix.Mkfifo(path, 0600); err != nil {
					t.Fatal(err)
				}
			}
			writer, err := os.OpenFile(gate, os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Close()
			const script = `
set -e
(
    exec 4<"$2" 3>"$1"
    printf x >&3
    echo ready >"$3"
    read -r line <&4
) &
read -r ready <"$3"
echo version
echo diagnostic >&2
`
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var out string
			var probeErr error
			done := make(chan struct{})
			go func() {
				defer close(done)
				out, probeErr = runBounded(ctx, commandOutput, "/bin/sh", "-c", script+tc.finish, "probe", lifetime.Path, gate, ready)
			}()
			lifetime.WaitStarted(t, 3*time.Second)
			if tc.name == "cancel" {
				cancel()
			}
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("probe still waiting on inherited descriptors")
			}
			lifetime.WaitExited(t, time.Second)
			switch tc.name {
			case "success":
				if probeErr != nil || out != "version\n" {
					t.Fatalf("success = %q, %v", out, probeErr)
				}
			case "failure":
				var exit *exec.ExitError
				if out != "" || !errors.As(probeErr, &exit) || exit.ExitCode() != 3 || !strings.Contains(probeErr.Error(), "diagnostic") {
					t.Fatalf("failure = %q, %v", out, probeErr)
				}
			case "cancel":
				if out != "" || !errors.Is(probeErr, context.Canceled) {
					t.Fatalf("cancellation = %q, %v", out, probeErr)
				}
			}
		})
	}
}

// A program that exits at once and leaves a child holding its output must be
// answered within the probe's bound, with what it printed.
func TestProbeReturnsWhileAChildHoldsItsOutput(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	standIn := filepath.Join(t.TempDir(), "standin")
	if err := os.WriteFile(standIn, []byte("#!/bin/sh\nsleep 60 &\necho version\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, probe := range map[string]func(context.Context, string, ...string) (string, error){
		"command": commandOutput,
		"git":     gitProbeOutput,
	} {
		started := time.Now()
		out, err := runBounded(t.Context(), probe, standIn)
		if err != nil || out != "version\n" || time.Since(started) > 6*time.Second {
			t.Errorf("%s probe = %q, %v after %s", name, out, err, time.Since(started))
		}
	}
}
