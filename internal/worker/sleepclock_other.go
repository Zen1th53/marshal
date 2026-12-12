//go:build !linux && !darwin

package worker

import "time"

// HostSleepTime is unavailable on this host.
func HostSleepTime() time.Duration { return -1 }
