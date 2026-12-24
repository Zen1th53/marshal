//go:build !unix

package held

// By cannot tell on this system; an earlier Marshal did not run on it.
func By(string) bool { return false }
