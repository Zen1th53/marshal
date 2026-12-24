package refused

import "testing"

func TestOnlyRefusedStepsAreDeclined(t *testing.T) {
	var s Steps
	begins := func(step string) { s.Told(step, false, false) }
	ends := func(step string, failed, want bool) {
		t.Helper()
		if got := s.Told(step, true, failed); got != want {
			t.Errorf("%s: declined is %v", step, got)
		}
	}
	begins("read")
	begins("write")
	s.No()
	ends("read", true, false) // it failed by itself
	ends("write", true, true)

	s.No() // before its step is told
	ends("run", true, true)
	ends("again", true, false)

	begins("two")
	s.No()
	ends("two", false, false) // it was done all the same

	s.No()
	s.Said()
	ends("later", true, false)
}
