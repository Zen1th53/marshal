//go:build linux

package processcheck

import (
	"os"
	"os/exec"
	"slices"
	"testing"
)

func TestDescendantIdentityUsesHostPID(t *testing.T) {
	token := "MARSHAL_PROCESSCHECK_TOKEN=" + t.TempDir()
	child := exec.Command("sleep", "30")
	child.Env = append(os.Environ(), token)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	// A private namespace may report PID 1 even though the host PID differs.
	if got := descendantPIDs(1, token); !slices.Contains(got, child.Process.Pid) {
		t.Fatalf("live descendant was not found: %v", got)
	}
	if got := descendantPIDs(child.Process.Pid, token+"-different"); len(got) != 0 {
		t.Fatalf("unrelated process matched: %v", got)
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	if got := descendantPIDs(1, token); len(got) != 0 {
		t.Fatalf("reaped descendant still found: %v", got)
	}
}
