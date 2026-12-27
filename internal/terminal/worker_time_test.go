package terminal

import (
	"testing"
	"time"
)

func TestWaitingWorkerInAllWorkers(t *testing.T) {
	c := newCrew()
	c.jobs[0].Title = "Build the shop root"
	c.jobs[0].Waits = "Waits until the work on this branch is merged or put aside."
	c.jobs[0].Started = time.Date(2026, 1, 5, 13, 45, 0, 0, time.Local)
	c.runs[0].Task.Title = c.jobs[0].Title
	c.runs[0].Started = c.jobs[0].Started
	_, needs := c.needs()
	s := c.sit(t, needs)
	s.sees("[ A worker waits ]")
	s.menu("Functions")
	s.tap("  All workers")
	s.sees("Build the shop root")
	s.sees("waiting")
	s.gone("13:45")
	s.tap("Build the shop root")
	s.sees(c.jobs[0].Waits)
}
