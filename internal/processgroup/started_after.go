//go:build linux || darwin

package processgroup

import "time"

// startSlack covers the coarse file times of some file systems.
const startSlack = 5 * time.Second

// StartedAfter reports that pid runs and began after at. A program that a record
// written at that time names is then gone, and pid is another one that got its
// number. What cannot be read is no proof, and the answer is false.
func StartedAfter(pid int, at time.Time) bool {
	ref, alive, err := ReferenceOf(pid)
	if err != nil || !alive {
		return false
	}
	began, err := startTime(ref)
	return err == nil && began.After(at.Add(startSlack))
}
