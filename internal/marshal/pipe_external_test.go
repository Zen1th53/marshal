//go:build external && unix

package marshal

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestDesktopClosedOutput(t *testing.T) {
	if os.Getenv("MARSHAL_TEST_CLOSED_OUTPUT") == "1" {
		os.Exit(Run(nil, os.Stdout, os.Stderr))
	}

	// Leave stdin open so neither a stop line nor EOF can hide a missed EPIPE.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	state := t.TempDir()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDesktopClosedOutput$")
	cmd.Dir = t.TempDir()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = []string{
		"MARSHAL_TEST_CLOSED_OUTPUT=1", stateVariable + "=" + state,
		"HOME=" + t.TempDir(), "PATH=" + t.TempDir(), "MARSHAL_WEB_OPEN=0",
		"MARSHAL_CLOUD_ENDPOINT=off", "MARSHAL_NO_UPDATE_CHECK=1",
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	// Close both readers before launch so even the first write has no reader.
	broken := func() *os.File {
		read, write, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		read.Close()
		t.Cleanup(func() { write.Close() })
		return write
	}
	cmd.Stdout, cmd.Stderr = broken(), broken()
	if err := cmd.Run(); err != nil {
		t.Errorf("headless Marshal: %v", err)
	}
	for _, pattern := range []string{"running/*.run", "reports/crash-*.trace"} {
		left, err := filepath.Glob(filepath.Join(state, pattern))
		if err != nil || len(left) != 0 {
			t.Errorf("after shutdown: %v %v", left, err)
		}
	}
}
