//go:build !unix

package workerlaunch

import "os/exec"

func configureProviderGroup(*exec.Cmd) {}
