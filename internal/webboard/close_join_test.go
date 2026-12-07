package webboard

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// Close waits for a frame build still running, so no Source call outlives
// it, but never longer than closeJoinWait.
func TestCloseJoinsARunningFrameBuild(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var finished atomic.Bool
	var calls atomic.Int64
	s, err := Start(func() vm.Board {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
			time.Sleep(50 * time.Millisecond)
			finished.Store(true)
		}
		return fixtureRunning()
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _, _ = s.frame(t.Context()) }()
	<-entered
	closed := make(chan struct{})
	go func() {
		s.Close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("Close returned while a frame build was still calling the source")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return after the build ended")
	}
	if !finished.Load() {
		t.Fatal("Close returned before the source call ended")
	}
}

func TestCloseDoesNotWaitForeverOnAStuckSource(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	var calls atomic.Int64
	s, err := Start(func() vm.Board {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return fixtureRunning()
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _, _ = s.frame(t.Context()) }()
	<-entered
	start := time.Now()
	s.Close()
	if elapsed := time.Since(start); elapsed > closeJoinWait+2*time.Second {
		t.Fatalf("Close waited %s on a stuck source", elapsed)
	}
}
