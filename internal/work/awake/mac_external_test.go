//go:build external && darwin

package awake

import "testing"

// It starts the system's caffeinate for a moment.
func TestMac(t *testing.T) {
	stop := Mac()
	if stop == nil {
		t.Fatal("it did not start")
	}
	stop()
}
