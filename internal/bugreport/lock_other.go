//go:build !unix

package bugreport

import "os"

// lockFile is a no-op where advisory locks are unavailable; the ring still
// replaces its file atomically, so a race loses at most one record.
func lockFile(path string) (func(), error) { return func() {}, nil }

func tryLockCrashFile(*os.File) error { return nil }
