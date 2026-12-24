package awake

import (
	"os"
	"os/exec"
	"strconv"
)

// Mac keeps macOS from falling asleep by itself, with the system's own program for it,
// which also ends when Marshal is killed. The screen may go dark, and closing the lid
// still puts the computer to sleep. On another system there is no such program.
func Mac() (stop func()) {
	c := exec.Command("/usr/bin/caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	if c.Start() != nil {
		return nil
	}
	return func() {
		_ = c.Process.Kill()
		_ = c.Wait()
	}
}
