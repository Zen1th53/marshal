//go:build !linux && !darwin

package processgroup

import "time"

// StartedAfter needs the start time of a process, which is not read here.
func StartedAfter(int, time.Time) bool { return false }
