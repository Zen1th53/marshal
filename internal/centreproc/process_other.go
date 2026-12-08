//go:build !linux && !darwin

package centreproc

import (
	"context"
	"errors"
)

var errUnsupported = errors.New("process identity checks unavailable")

func startTime(int) (string, error) { return "", errUnsupported }

func workingDir(context.Context, int) (string, error) { return "", errUnsupported }

func signalLaunch(context.Context, launch, func(string) bool) error { return errUnsupported }
