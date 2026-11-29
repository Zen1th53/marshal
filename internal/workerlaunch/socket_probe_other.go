//go:build !linux

package workerlaunch

import "context"

// macOS proves its Unix socket policy through the sandbox profile probes.
func probeAbstractSocketExclusion(context.Context) error { return nil }
