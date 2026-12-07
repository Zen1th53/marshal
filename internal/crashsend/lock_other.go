//go:build !unix

package crashsend

// lockFile is a no-op where advisory locks are unavailable; the queue is
// still replaced atomically, and the Cloud ignores a report id it has.
func lockFile(string, bool) (func(), error) { return func() {}, nil }
