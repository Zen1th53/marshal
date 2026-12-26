package report

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// What another window has settled goes: the question about a crash, and the offer of a
// newer Marshal. What a press here has found stays.
func TestWhatAnotherWindowHasSettledGoes(t *testing.T) {
	var settled atomic.Bool
	var asked atomic.Int32
	p := New(Needs{
		NewVersion: func(context.Context) Update {
			if settled.Load() {
				return Update{}
			}
			return Update{Newer: true, Version: "9.9.9"}
		},
		Crashed: func(context.Context) (*CrashQuestion, *Outcome) {
			asked.Add(1)
			if settled.Load() {
				return nil, nil
			}
			return &CrashQuestion{ID: "c", Sentence: "Send it?"}, nil
		},
		LookForUpdate: func(context.Context) Update { return Update{Newer: true, Version: "9.9.9"} },
	})
	ctx, end := context.WithCancel(context.Background())
	p.ctx = ctx
	drawn := make(chan struct{}, 100)
	p.changed = func() { drawn <- struct{}{} }
	p.crashed()
	p.running.Add(1)
	go p.watch(time.Millisecond)
	defer p.Wait()
	defer end()
	until := func(what string, is func() bool) {
		t.Helper()
		for wait := time.After(5 * time.Second); ; {
			p.mu.Lock()
			ok := is()
			p.mu.Unlock()
			if ok {
				return
			}
			select {
			case <-drawn:
			case <-wait:
				t.Fatal(what)
			}
		}
	}
	until("it is not asked", func() bool { return p.question != nil && p.update != nil })
	settled.Store(true)
	until("it is still asked", func() bool { return p.question == nil && p.update == nil })
	// With no question open nobody asks: that can send a report.
	was := asked.Load()
	time.Sleep(20 * time.Millisecond)
	if n := asked.Load(); n > was+1 {
		t.Errorf("it was asked %d times more", n-was)
	}
	if len(drawn) > 5 {
		t.Errorf("the page is drawn %d times for nothing new", len(drawn))
	}
	p.lookForUpdate()
	until("a press finds nothing", func() bool { return p.update != nil && !p.looking })
	if p.newer(Update{}) {
		t.Error("what a press has found was taken back")
	}
}

// A question that is settled in another window goes with the sign of it, long before the
// next look. Without an open question the sign asks nothing: that can send a report.
func TestASettledQuestionGoesAtOnce(t *testing.T) {
	var settled atomic.Bool
	var asked, looked atomic.Int32
	told := make(chan struct{})
	p := New(Needs{
		NewVersion: func(context.Context) Update { looked.Add(1); return Update{} },
		Changed:    func(context.Context) <-chan struct{} { return told },
		Crashed: func(context.Context) (*CrashQuestion, *Outcome) {
			asked.Add(1)
			if settled.Load() {
				return nil, nil
			}
			return &CrashQuestion{ID: "c"}, nil
		},
	})
	ctx, end := context.WithCancel(context.Background())
	p.ctx = ctx
	drawn := make(chan struct{}, 10)
	p.changed = func() { drawn <- struct{}{} }
	p.askCrashed()
	p.running.Add(1)
	go p.watch(time.Hour)
	defer p.Wait()
	defer end()
	settled.Store(true)
	told <- struct{}{}
	select {
	case <-drawn:
	case <-time.After(5 * time.Second):
		t.Fatal("it is still asked")
	}
	was := asked.Load()
	told <- struct{}{}
	told <- struct{}{}
	close(told)
	p.mu.Lock()
	open := p.question != nil
	p.mu.Unlock()
	if open || asked.Load() != was || looked.Load() != 1 {
		t.Errorf("open %v, asked %d times more, looked for a version %d times", open, asked.Load()-was, looked.Load())
	}
}

func TestLookDuringLook(t *testing.T) {
	started, finish := make(chan struct{}), make(chan struct{})
	calls := 0
	p := New(Needs{LookForUpdate: func(context.Context) Update {
		calls++
		if calls == 1 {
			close(started)
			<-finish
		}
		return Update{}
	}})
	p.Begin(context.Background(), func() {})
	p.lookForUpdate()
	<-started
	p.lookForUpdate()
	p.lookForUpdate()
	close(finish)
	p.Wait()
	if calls != 2 {
		t.Errorf("got %d looks", calls)
	}
}
