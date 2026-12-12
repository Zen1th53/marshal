package worker

import "golang.org/x/sys/unix"

// CLOCK_UPTIME_RAW excludes suspend on Darwin.
const awakeClock, elapsedClock = unix.CLOCK_UPTIME_RAW, unix.CLOCK_MONOTONIC
