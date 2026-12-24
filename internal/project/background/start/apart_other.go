//go:build !unix

package start

import (
	"errors"
	"os/exec"
)

func apart(*exec.Cmd) error { return errors.New("this is not written for this system yet") }
