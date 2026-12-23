package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func startOwnGroup(t *testing.T, script string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	})
	return cmd
}

// A program that stops itself is brought back each time, not only once.
func TestStoppedProgramIsBroughtBackEachTime(t *testing.T) {
	said := filepath.Join(t.TempDir(), "said")
	cmd := startOwnGroup(t, `kill -STOP $$; echo one >> "`+said+`"; kill -STOP $$; echo two >> "`+said+`"; sleep 60`)
	chatWaitFor(t, "the first stop", func() bool { return groupStopped(cmd.Process.Pid) })
	end := resumeStopped(-1, cmd.Process.Pid)
	defer end()
	chatWaitFor(t, "both ends of a stop", func() bool {
		data, _ := os.ReadFile(said)
		return strings.Fields(string(data)) != nil && strings.Join(strings.Fields(string(data)), " ") == "one two"
	})
}

// A program that left the group is not Marshal's to bring back.
func TestProgramOutsideTheGroupStaysStopped(t *testing.T) {
	ours := startOwnGroup(t, "sleep 60")
	said := filepath.Join(t.TempDir(), "said")
	other := startOwnGroup(t, `kill -STOP $$; echo on >> "`+said+`"; sleep 60`)
	chatWaitFor(t, "the stop of the other program", func() bool { return groupStopped(other.Process.Pid) })
	if groupStopped(ours.Process.Pid) {
		t.Fatal("the other program counts as one of the group")
	}
	first := startOwnGroup(t, "kill -STOP $$; sleep 60")
	chatWaitFor(t, "a stop to bring back", func() bool { return groupStopped(first.Process.Pid) })
	end := resumeStopped(-1, first.Process.Pid)
	chatWaitFor(t, "the looks at the group", func() bool { return !groupStopped(first.Process.Pid) })
	end()
	if _, err := os.Stat(said); err == nil || !groupStopped(other.Process.Pid) {
		t.Fatal("the program outside the group went on")
	}
}
