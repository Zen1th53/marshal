//go:build linux

package processcheck

import (
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"
)

func TestDescendantIdentityUsesHostPID(t *testing.T) {
	token := "MARSHAL_PROCESSCHECK_TOKEN=" + t.TempDir()
	child := exec.Command("sleep", "30")
	child.Env = append(os.Environ(), token)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	waitForDescendants := func(ready func([]int) bool, failure string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			got := descendantPIDs(1, token)
			if ready(got) {
				return
			}
			if !time.Now().Before(deadline) {
				t.Fatalf("%s: %v", failure, got)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	// A private namespace may report PID 1 even though the host PID differs.
	waitForDescendants(func(got []int) bool {
		return slices.Contains(got, child.Process.Pid)
	}, "live descendant was not found")
	if got := descendantPIDs(child.Process.Pid, token+"-different"); len(got) != 0 {
		t.Fatalf("unrelated process matched: %v", got)
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	waitForDescendants(func(got []int) bool {
		return len(got) == 0
	}, "reaped descendant still found")
}
