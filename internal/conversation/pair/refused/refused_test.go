package refused

import "testing"

func TestOnlyRefusedStepsAreDeclined(t *testing.T) {
	var s Steps
	begins := func(step string) { s.Told(step, "", "", false, false) }
	ends := func(step string, failed, want bool) {
		t.Helper()
		if got := s.Told(step, "", "", true, failed); got != want {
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

func TestAChangeThatFailedWasRefused(t *testing.T) {
	for title, want := range map[string]bool{
		"Change a.md": true, "Delete a.md": true, "Move a.md, b.md": true, "Write": true, "Edit": true,
		"Read a.md": false, "Run make check": false, "Write to a helper": false, "Changelog": false,
	} {
		var s Steps
		s.Told("1", title, "", false, false)
		if got := s.Told("1", "", "It only reads.", true, true); got != want {
			t.Errorf("%s: declined is %v", title, got)
		}
		s.Told("1", title, "", false, false)
		if s.Told("1", "", "", true, true) {
			t.Errorf("%s: declined although it was only cut off", title)
		}
		s.Told("1", title, "", false, false)
		if s.Told("1", "", "ok", true, false) {
			t.Errorf("%s: declined although it was done", title)
		}
	}
}
