package engines

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type slowAdapter struct {
	*fake
	once  sync.Once
	ended *atomic.Int32
}

func (a *slowAdapter) Stop() error {
	time.Sleep(time.Second) // waits for a graceful exit
	return a.StopNow()
}

func (a *slowAdapter) StopNow() error {
	a.once.Do(func() {
		time.Sleep(250 * time.Millisecond)
		_ = a.fake.Stop()
		a.ended.Add(1)
	})
	return nil
}

func TestStopFiveSlowSessions(t *testing.T) {
	h, _ := headWith(t, "codex", nil)
	var ended atomic.Int32
	h.StartWith(func(string, []string, string, []string) (Process, error) {
		f := newFake("codex", nil)
		f.silent, f.reached = "session/close", make(chan struct{})
		go f.serve()
		return &slowAdapter{fake: f, ended: &ended}, nil
	})
	for range 5 {
		start(t, h, "codex")
	}
	begin := time.Now()
	h.Stop()
	elapsed := time.Since(begin)
	t.Logf("five sessions ended in %v", elapsed)
	if ended.Load() != 5 || elapsed >= time.Second {
		t.Fatalf("ended %d of five sessions in %v", ended.Load(), elapsed)
	}
}

func TestStopWaitsForClosingSession(t *testing.T) {
	h, f := headWith(t, "codex", nil)
	f.silent, f.reached = "session/close", make(chan struct{})
	s := start(t, h, "codex")
	done := make(chan *Failure, 1)
	go func() { done <- h.Close(s) }()
	<-f.reached
	h.Stop()
	if f.stops.Load() == 0 {
		t.Error("shutdown returned before the closing adapter stopped")
	}
	if failed := <-done; failed != nil {
		t.Fatal(failed.Text)
	}
}
