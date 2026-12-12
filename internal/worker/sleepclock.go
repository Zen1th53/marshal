//go:build linux || darwin

package worker

import (
	"time"

	"golang.org/x/sys/unix"
)

// HostSleepTime samples the difference between a clock that includes suspend
// and a clock that excludes it. A negative result means no reliable sample.
func HostSleepTime() time.Duration {
	var before, elapsed, after unix.Timespec
	if unix.ClockGettime(awakeClock, &before) != nil || unix.ClockGettime(elapsedClock, &elapsed) != nil ||
		unix.ClockGettime(awakeClock, &after) != nil || after.Nano()-before.Nano() > int64(10*time.Millisecond) {
		return -1
	}
	// Clock reads can differ by a few nanoseconds when the host never slept.
	return max(0, time.Duration(elapsed.Nano()-before.Nano()))
}
