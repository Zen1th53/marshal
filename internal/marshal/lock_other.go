//go:build !unix && !windows

package marshal

// lockFile locks nothing where the system has no such locks.
func lockFile(string) (unlock func(), err error) { return func() {}, nil }
