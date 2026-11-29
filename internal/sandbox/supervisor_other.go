//go:build !linux || !(amd64 || arm64)

package sandbox

import (
	"context"
	"fmt"
	"os/exec"

	"github.com/Zen1th53/marshal/internal/model"
)

const supervisorPath = "/run/marshal-supervisor"

type Refusal struct {
	Host      string
	Port      int
	Operation string
	// LocalKernelDiscovery is never set off supported Linux; it keeps callers portable.
	LocalKernelDiscovery bool
}

func SupervisedArgv([]string) ([]string, string, error) {
	return nil, "", fmt.Errorf("%w: required isolation cannot be enforced: socket confinement requires Linux amd64 or arm64", model.ErrUnavailable)
}
func AttachSupervisor(context.Context, *exec.Cmd, string, func(context.Context, Refusal) error) (func() error, error) {
	return nil, fmt.Errorf("%w: required isolation cannot be enforced: socket confinement requires Linux amd64 or arm64", model.ErrUnavailable)
}
