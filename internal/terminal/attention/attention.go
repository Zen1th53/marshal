package attention

import (
	"strconv"
	"time"
)

// Now is what goes on in the window. No text of the user or of an engine is in
// it, so none can get into a title or a notice.
type Now struct {
	Asks    int // questions that wait for the user
	Working int // replies and workers that are at work
	Resting int // workers that stand still: they wait, or are paused
	Ended   int // how many have ended since the window was opened, without a click of the user
	Failed  int // how many of those have failed
}

// idle is how long nothing is pressed before a user counts as away, in a
// terminal that does not tell whether it is looked at.
const idle = 30 * time.Second

// Watch remembers what the user has been told. The zero value is ready.
type Watch struct {
	before Now
	seen   Now // when the user was here last
	tells  bool
	away   bool
	last   time.Time // something was pressed
}

// Looks takes what the terminal says about being looked at.
func (w *Watch) Looks(here bool) { w.tells, w.away = true, !here }

// Pressed says that the user is here.
func (w *Watch) Pressed(at time.Time) { w.last, w.away = at, false }

// Away reports whether the user looks elsewhere.
func (w *Watch) Away(at time.Time) bool {
	if w.tells {
		return w.away
	}
	return !w.last.IsZero() && at.Sub(w.last) >= idle
}

// Tell returns the title of the tab, and a notice when something has happened
// that a user who looks elsewhere wants to know, else "".
func (w *Watch) Tell(now Now, at time.Time) (title, notice string) {
	away := w.Away(at)
	if !away {
		w.seen = now
	}
	switch {
	case now.Asks == 1:
		title = "● 1 question for you · Marshal"
	case now.Asks > 1:
		title = "● " + strconv.Itoa(now.Asks) + " questions for you · Marshal"
	case now.Working > 0:
		title = "Working · Marshal"
	case now.Failed > w.seen.Failed:
		title = "● Failed · Marshal"
	case now.Ended > w.seen.Ended:
		title = "● Done · Marshal"
	default:
		title = "Marshal"
	}
	if away {
		switch {
		case now.Asks > w.before.Asks:
			notice = "Marshal has a question for you."
		case now.Failed > w.before.Failed:
			notice = "Something has failed in Marshal."
		case now.Ended > w.before.Ended && now.Working == 0 && now.Resting > 0:
			notice = "One piece of work is done, the rest waits."
		case now.Ended > w.before.Ended && now.Working == 0:
			notice = "Marshal is done."
		case now.Ended > w.before.Ended:
			notice = "One piece of work is done, Marshal goes on with the rest."
		}
	}
	w.before = now
	return title, notice
}
