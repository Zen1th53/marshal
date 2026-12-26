package attention

import (
	"testing"
	"time"
)

func TestTell(t *testing.T) {
	at := time.Date(2026, 1, 5, 14, 0, 0, 0, time.UTC)
	var w Watch
	tell := func(now Now, title, notice string) {
		t.Helper()
		if a, b := w.Tell(now, at); a != title || b != notice {
			t.Fatalf("%+v told %q and %q, not %q and %q", now, a, b, title, notice)
		}
	}
	w.Pressed(at)
	tell(Now{Working: 1}, "Working · Marshal", "")
	tell(Now{Asks: 1, Working: 1}, "● 1 question for you · Marshal", "") // the user is here
	tell(Now{Working: 1}, "Working · Marshal", "")
	at = at.Add(time.Minute) // nothing pressed, and the terminal tells nothing
	tell(Now{Asks: 1, Working: 1}, "● 1 question for you · Marshal", "Marshal has a question for you.")
	tell(Now{Asks: 1, Working: 1}, "● 1 question for you · Marshal", "") // once
	w.Looks(true)
	tell(Now{Ended: 1}, "Marshal", "")
	w.Looks(false)
	tell(Now{Ended: 1, Working: 2}, "Working · Marshal", "")
	tell(Now{Ended: 2, Working: 1}, "Working · Marshal", "One piece of work is done, Marshal goes on with the rest.")
	tell(Now{Ended: 3, Failed: 1}, "● Failed · Marshal", "Something has failed in Marshal.")
	tell(Now{Ended: 4, Failed: 1, Resting: 1}, "● Failed · Marshal", "One piece of work is done, the rest waits.")
	tell(Now{Ended: 5, Failed: 1}, "● Failed · Marshal", "Marshal is done.")
	w.Looks(true)
	tell(Now{Ended: 5, Failed: 1}, "Marshal", "") // the user has come back
}
