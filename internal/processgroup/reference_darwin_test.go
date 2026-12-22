//go:build darwin

package processgroup

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/unix"
)

// Setting the clock moves the kernel's boot time, not the recorded start of a
// process. The identity must be the recorded value, untouched.
func TestIdentityIgnoresClockChange(t *testing.T) {
	var synthetic unix.KinfoProc
	synthetic.Proc.P_pid = 4242
	synthetic.Proc.P_starttime = unix.Timeval{Sec: 1700000000, Usec: 123456}
	entry, ok := kinfoEntry(&synthetic)
	if want := (Reference{4242, "1700000000:123456"}); !ok || entry.ref != want {
		t.Fatalf("identity %+v, want %+v", entry.ref, want)
	}
	synthetic.Proc.P_stat = processZombie
	if _, ok := kinfoEntry(&synthetic); ok {
		t.Error("an exited process counts as running")
	}
}

func TestIdentifyPinsStartedCommand(t *testing.T) {
	cmd := exec.Command("/bin/sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	ref, err := Identify(cmd)
	if err != nil || ref.PID != cmd.Process.Pid || ref.Start == "" {
		t.Fatalf("identity %+v, %v", ref, err)
	}
	for _, err := range []error{StopReference(Reference{}), func() error { _, err := RunningReference(Reference{}); return err }()} {
		if err == nil {
			t.Error("an empty identity was accepted")
		}
	}
	if err := StopReference(Reference{ref.PID, ref.Start + "1"}); err == nil {
		t.Error("a reused PID was accepted")
	}
	if alive, err := RunningReference(ref); err != nil || !alive {
		t.Fatalf("the process was signalled: %v", err)
	}
	if err := StopReference(ref); err != nil {
		t.Fatal(err)
	}
	// It has exited and is not collected yet: no identity and no error.
	if ref, err := Identify(cmd); err != nil || ref != (Reference{}) {
		t.Fatalf("exited command has identity %+v, %v", ref, err)
	}
}
