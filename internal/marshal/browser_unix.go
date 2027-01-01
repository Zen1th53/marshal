//go:build !windows

package marshal

import (
	"os/exec"
	"runtime"
	"syscall"
)

// openBrowser passes an address to the system's own opener. The opener gets no
// terminal, and stopping Marshal does not stop the browser.
func openBrowser(address string) error {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	cmd := exec.Command(opener, address)
	cmd.Dir = "/" // A folder waiting for trust must not be the opener's working folder.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
