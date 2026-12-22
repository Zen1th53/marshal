package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

func TestStartupSeatbeltRequiresGovernedDarwinBoundary(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if !workerlaunch.OSConfinement || runtime.GOOS != "darwin" {
		if SeatbeltAvailable() {
			t.Fatal("reported Seatbelt outside governed macOS")
		}
		return
	}
	if err := exec.Command("/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", "/usr/bin/true").Run(); err != nil {
		t.Skipf("cannot apply Seatbelt on this runner: %v", err)
	}
	dir := filepath.Join(home, ".marshal-operator")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "credential"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if !SeatbeltAvailable() {
		t.Fatal("confined startup probe failed")
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if SeatbeltAvailable() {
		t.Fatal("startup accepted an unsafe operator directory")
	}
}

func TestGovernedDarwinRefusesWorkerAdapter(t *testing.T) {
	if !workerlaunch.OSConfinement || runtime.GOOS != "darwin" {
		t.Skip("requires governed macOS")
	}
	if SandboxEnforcementAvailable() || EgressEnforcementAvailable() {
		t.Fatal("unexpected Linux worker isolation on macOS")
	}
	dir := t.TempDir()
	if err := os.Symlink("/usr/bin/true", filepath.Join(dir, "codex")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	r := &Runtime{}
	for _, network := range []bool{false, true} {
		adapter, _, err := r.resolveAdapter(context.Background(), "codex", model.Task{}, dir, "worker", network, "", "")
		if adapter != nil || !errors.Is(err, model.ErrUnavailable) || !strings.Contains(err.Error(), "required isolation") {
			t.Fatalf("network=%t: expected worker isolation refusal, got %v", network, err)
		}
	}
}
