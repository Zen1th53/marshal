package crash

import (
	"os"

	"golang.org/x/sys/windows"
)

// lock takes the file for this program, or fails when another one that is still
// running has it. It ends with the program.
func lock(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{OffsetHigh: 1})
}
