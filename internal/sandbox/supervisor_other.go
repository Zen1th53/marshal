//go:build !linux

package sandbox

import (
	"context"
	"fmt"
	"os/exec"
)

const supervisorPath = "/run/marshal-supervisor"

type Refusal struct {
	Host      string
	Port      int
	Operation string
	// LocalKernelDiscovery is never set off Linux; it keeps callers portable.
	LocalKernelDiscovery bool
}

func SupervisedArgv([]string) ([]string, string, error) {
	return nil, "", fmt.Errorf("socket confinement requires Linux")
}
func AttachSupervisor(context.Context, *exec.Cmd, string, func(context.Context, Refusal) error) (func() error, error) {
	return nil, fmt.Errorf("socket confinement unavailable")
}
