//go:build !governed && linux

package processgroup

import "testing"

// A held worker also finds its files under the numbers it was given; the
// release pipe is not passed on.
func TestWrapHeldKeepsDescriptorNumbers(t *testing.T) {
	cmd, out := descriptorCommand(t)
	release, cleanup, err := WrapHeld(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if out.String() != wantDescriptors {
		t.Errorf("worker saw:\n%s", out)
	}
}
