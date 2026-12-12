package worker

import "golang.org/x/sys/unix"

const awakeClock, elapsedClock = unix.CLOCK_MONOTONIC, unix.CLOCK_BOOTTIME
