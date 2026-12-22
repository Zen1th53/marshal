//go:build unix

package browser

import (
	"os/exec"
	"testing"
)

// Ctrl-C in the terminal must not reach a browser Marshal started directly.
func TestDetachStartsAnOwnSession(t *testing.T) {
	process := exec.Command("true")
	detach(process)
	if process.SysProcAttr == nil || !process.SysProcAttr.Setsid {
		t.Fatal("the browser stays in the terminal's session")
	}
}
