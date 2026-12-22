//go:build darwin

package processgroup

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestStopAndKillLeaveNothing(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		hung bool
		stop func(*exec.Cmd) error
	}{{"stop", false, Stop}, {"kill", false, Kill}, {"kill a hung supervisor", true, Kill}} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			cmd, tree := startOwned(t)
			if test.hung {
				if err := cmd.Process.Signal(syscall.SIGSTOP); err != nil {
					t.Fatal(err)
				}
			}
			if err := test.stop(cmd); err != nil {
				t.Fatal(err)
			}
			waitGoneRefs(t, tree.all()...)
		})
	}
}

// startOrphaningWorker runs a worker whose tool sits in its own session and
// has lost its parent, so nothing but its recorded identity leads to it.
func startOrphaningWorker(t *testing.T, then string) (*exec.Cmd, Reference) {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("/bin/sh", "-c", `"$0" `+ownedTestRole+` launcher "$1"; `+then, os.Args[0], dir)
	release, err := WrapOwned(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { release(); _ = cmd.Wait() })
	tool := readRole(t, dir, "orphan")
	wantRunning(t, tool)
	return cmd, tool
}

func TestSupervisorStopsToolThatLostItsParents(t *testing.T) {
	t.Parallel()
	cmd, tool := startOrphaningWorker(t, "sleep 60")
	parent := func() string {
		out, _ := exec.Command("/bin/ps", "-o", "ppid=", "-p", strconv.Itoa(tool.PID)).Output()
		return strings.TrimSpace(string(out))
	}
	for deadline := time.Now().Add(10 * time.Second); parent() != "1"; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the tool never lost its parent")
		}
	}
	if err := Stop(cmd); err != nil {
		t.Fatal(err)
	}
	waitGoneRefs(t, tool)
}

// A worker that finishes by itself may leave a tool in another session.
func TestSupervisorLeavesToolsOfFinishedWorker(t *testing.T) {
	t.Parallel()
	cmd, tool := startOrphaningWorker(t, "exit 0")
	supervisor := cmd.Process.Pid
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, alive, err := ReferenceOf(supervisor); err != nil {
			t.Fatal(err)
		} else if !alive {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the supervisor did not finish")
		}
	}
	wantRunning(t, tool)
}
