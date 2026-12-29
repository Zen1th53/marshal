package terminal

import (
	"testing"
	"time"
)

const tooSoon = "The page had just moved, so your click did nothing. Click again."

// A click right after the page moved by itself does nothing, because it can have been meant for
// what stood there before. That is said, and the next click counts.
func TestAClickThatIsTooSoonIsSaid(t *testing.T) {
	needs, listed, given := builds(t)
	close(listed)
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Build")
	s.press("a pond")
	s.pass(time.Second)
	s.within(func(w *window) bool { w.moved = w.now(); return true })
	s.looked = false
	s.click("[ Give it to a worker ]")
	s.sees(tooSoon)
	if len(given) > 0 {
		t.Fatal("it began")
	}
	s.tap("[ Give it to a worker ]")
	<-given
	s.loses(tooSoon)
}

// The second half of a double click is not talked about: its first half has done what was meant.
func TestADoubleClickIsNotTalkedAbout(t *testing.T) {
	needs, listed, _ := builds(t)
	close(listed)
	s := sit(t, needs)
	s.menu("Functions")
	s.tap("  Build")
	s.click("[ Close ]")
	s.taken()
	s.loses(tooSoon)
}
