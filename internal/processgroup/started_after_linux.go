//go:build linux

package processgroup

import (
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// startTicks is USER_HZ, the unit of start values in /proc.
const startTicks = 100

func startTime(ref Reference) (time.Time, error) {
	ticks, err := strconv.ParseInt(ref.Start, 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	var up unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &up); err != nil {
		return time.Time{}, err
	}
	return time.Now().Add(time.Duration(ticks)*(time.Second/startTicks) - time.Duration(up.Nano())), nil
}
