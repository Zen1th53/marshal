//go:build linux

package app

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/processgroup"
)

// A new host ends the processes that a crashed one left, by their identity, and
// tells the owner about one that it cannot prove.
func TestServeHostEndsWhatACrashedHostLeft(t *testing.T) {
	hostTestHome(t)
	r := childrenTestRuntime(t)
	crashed := openChildren(t, r)
	cmd := exec.Command("/bin/sh", "-c", "setsid sleep 300 & wait")
	release, err := processgroup.WrapOwned(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if err := processgroup.Start(cmd); err != nil {
		t.Fatal(err)
	}
	file := readChildren(t, crashed, func(f hostChildrenFile) bool { return len(f.Children) == 1 && len(f.Children[0].Below) >= 2 })
	child := file.Children[0]
	t.Cleanup(func() { _, _ = processgroup.StopOwned(child.Supervisor, processgroup.StopOptions{Known: child.Below}) })
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	release()
	crashed.Close()
	file.Host = processgroup.Reference{PID: os.Getpid(), Start: file.Host.Start + "1"} // a host that is gone
	writeChildren(t, r, "crashed", file)

	unproven := sleeper(t)
	other := file
	other.Boot = ""
	other.Children = []processgroup.ChildRecord{{Program: "sleep", Supervisor: unproven}}
	writeChildren(t, r, "unproven", other)
	root := r.ProjectRoot()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}

	h := serveTestHost(t, root)
	if running, err := processgroup.RunningOf(child); err != nil || len(running) != 0 {
		t.Errorf("still running: %+v, %v", running, err)
	}
	if !childRuns(unproven) {
		t.Error("a process without proof was stopped")
	}
	if len(h.told) != 1 || !strings.Contains(h.told[0], "sleep") || !strings.Contains(h.told[0], "did not stop it") {
		t.Errorf("the owner reads %q", h.told)
	}
}
