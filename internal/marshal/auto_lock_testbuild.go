//go:build marshal_pty_test

package marshal

// The terminal tests drive a separately built program, which the switch of
// their own process does not reach. Only that explicitly tagged program starts
// with Auto open; release builds never carry the tag.
func init() { autoOpen.Store(true) }
