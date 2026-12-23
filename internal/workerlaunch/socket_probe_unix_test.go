//go:build governed && unix

package workerlaunch

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
)

func TestSocketExclusionProbe(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	err := probeSocketExclusion(t.Context())
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		if err != nil {
			t.Fatal(err)
		}
	}

	credential, err := EnsureOperator(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !credential.socketExclusionPassed {
		t.Fatal("operator startup did not record the socket exclusion result")
	}
	if !credential.ExclusionProven() {
		t.Fatal("proven allowlist did not enable mutations")
	}
}

func TestSocketProbeCannotRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := probeSocketExclusion(ctx); err == nil {
		t.Fatal("cancelled probe passed")
	}
	credential := &Credential{secret: "test", socketExclusionPassed: true, socketExclusionFailure: context.Canceled}
	if credential.ExclusionProven() || credential.Authorizes("Bearer test") {
		t.Fatal("a probe alone enabled mutations without a complete allowlist")
	}
}

func TestSocketProbeBesideWorkerGrant(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	directory := tmuxshim.SocketDir(t)
	socket := filepath.Join(directory, "api.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	revoke, err := RegisterWorkerSocket(socket)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	err = probeSocketDirectory(t.Context(), directory)
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		if err != nil {
			t.Fatal(err)
		}
	} else if err == nil || !strings.Contains(err.Error(), "worker reached non-allowlisted socket") {
		t.Fatalf("expected reachable neighboring broker on incomplete boundary, got %v", err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 1 || entries[0].Name() != "api.sock" {
		t.Fatalf("probe did not clean up neighboring listener: %v %v", entries, err)
	}
	if err := probeSocketDirectory(t.Context(), filepath.Join(directory, "missing")); err == nil {
		t.Fatal("unavailable neighboring probe attested exclusion")
	}
}

func TestSocketProbeRejectsAccessibleSocket(t *testing.T) {
	// The helper must fail against a real unconfined socket, rather than merely
	// reporting success because it started or failed to execute its dial.
	directory := tmuxshim.SocketDir(t)
	socket := filepath.Join(directory, "broker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	cmd := exec.CommandContext(t.Context(), os.Args[0], socketProbeArg, socket)
	if output, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("reachable broker passed exclusion: %s", output)
	}
}

func TestSocketProbeRejectsDeadListener(t *testing.T) {
	socket := filepath.Join(tmuxshim.SocketDir(t), "broker.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], socketProbeArg, socket)
	if output, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(output), "probe inconclusive") {
		t.Fatalf("dead listener attested confinement: %s %v", output, err)
	}
}

func TestSocketProbeRequiresReachableGrant(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	socket := filepath.Join(tmuxshim.SocketDir(t), "api.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	revoke, err := RegisterWorkerSocket(socket)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	if err := probeAllowedSocket(t.Context(), socket); err != nil {
		t.Fatalf("live registered transport failed positive control: %v", err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := probeSocketExclusion(t.Context()); err == nil || !strings.Contains(err.Error(), "allowlist control") {
		t.Fatalf("dead registered transport passed startup proof: %v", err)
	}
}

func TestSocketPositiveControlRequiresGrant(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("general pathname socket exclusion is not implemented on this platform")
	}
	t.Setenv("HOME", t.TempDir())
	socket := filepath.Join(tmuxshim.SocketDir(t), "broker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := probeAllowedSocket(t.Context(), socket); err == nil {
		t.Fatal("positive control reached unregistered broker")
	}
	revoke, err := RegisterWorkerSocket(socket)
	if err != nil {
		t.Fatal(err)
	}
	if err := probeAllowedSocket(t.Context(), socket); err != nil {
		t.Fatal(err)
	}
	revoke()
	if err := probeAllowedSocket(t.Context(), socket); err == nil {
		t.Fatal("positive control reached revoked transport")
	}
}
