package terminal

import "testing"

// A worker from which nothing comes any more is let go on by one click.
func TestAWorkerThatStandsStillIsSentAgain(t *testing.T) {
	c := newCrew()
	c.runs[0].Still, c.runs[0].Warning = true, "Nothing has come from it since 14:02:07. The engine or the network may be slow."
	_, needs := c.needs()
	needs.Work.SendAgain = func(run string) error {
		c.change(func() { c.runs[0].Still, c.runs[0].Warning = false, "" })
		c.did <- "again " + run
		return nil
	}
	s := c.sit(t, needs)
	s.post(func(w *window) { w.openRun("r7", w.closePage) })
	s.sees("Nothing has come from it since")
	s.tap("[ Stop and send again ]")
	s.did(c.did, "again r7")
	s.gone("[ Stop and send again ]")
}
