//go:build !unix

package processgroup

import "os/exec"

func WrapParent(*exec.Cmd, bool) (func(), error) {
	return func() {}, nil
}
