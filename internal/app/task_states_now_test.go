package app

import (
	"testing"
	"time"
)

// A save asks for the task-states file and goes on: it never waits for the
// disk. What was asked while a write ran is written after it, before stop ends.
func TestTaskStatesFileIsWrittenApartFromTheSave(t *testing.T) {
	var q taskStatesRefresh
	state, written := 1, 0
	started, release := make(chan struct{}), make(chan struct{})
	first := true
	write := func() {
		if first {
			first = false
			written = 1
			close(started)
			<-release
			return
		}
		written = state
	}
	q.ask(write)
	<-started

	asked := make(chan struct{})
	go func() {
		defer close(asked)
		state = 2
		q.ask(write)
		state = 3
		q.ask(write)
	}()
	select {
	case <-asked:
	case <-time.After(10 * time.Second):
		t.Fatal("a save waited for the file of the save before it")
	}

	close(release)
	q.stop()
	if written != 3 {
		t.Fatalf("the file ended at state %d, want the last one, 3", written)
	}
	q.ask(func() { t.Error("written after stop") })
	q.stop()
}
