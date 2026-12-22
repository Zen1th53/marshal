//go:build !linux && !darwin

package processgroup

import (
	"errors"
	"io"
	"os/exec"
	"time"
)

var errOwnedUnsupported = errors.New("owned worker processes require Linux or macOS")

type StopOptions struct {
	Stdin io.Closer
	Known []Reference
	Grace time.Duration
}

func WrapOwned(*exec.Cmd) (func(), error) { return nil, errOwnedUnsupported }

func Descendants(Reference) ([]Reference, error) { return nil, errOwnedUnsupported }

func StopOwned(Reference, StopOptions) ([]Reference, error) { return nil, errOwnedUnsupported }
