package driver

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// A worker that prints faster than its output can be masked waits at the bound
// of the queue. Nothing is lost.
func TestSavedTextWaitsWhenTheQueueIsFull(t *testing.T) {
	const room = 1 << 20
	var to, want bytes.Buffer
	for i := 0; want.Len() < 2*room; i++ {
		fmt.Fprintf(&want, "{\"line\":%d,\"text\":%q}\n", i, strings.Repeat(". ", 16<<10))
	}
	// The masking is busy with nearly all that may wait.
	s := &savedText{to: &to, done: make(chan struct{}), busy: savedTextQueue - room}
	s.change = sync.NewCond(&s.mu)
	written := make(chan error, 1)
	go func() {
		n, err := s.Write(want.Bytes())
		if err == nil && n != want.Len() {
			err = errors.New("not all of it was taken")
		}
		written <- err
	}()
	waiting := func() int {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.text) + s.busy
	}
	waitAttempt(t, "a full queue", func() bool { return waiting() >= savedTextQueue })
	select {
	case <-written:
		t.Fatal("the worker did not wait")
	case <-time.After(50 * time.Millisecond):
	}
	// One piece of a write may go past the bound, and no more.
	if n := waiting(); n > savedTextQueue+64<<10 {
		t.Fatalf("%d bytes wait, the bound is %d", n, savedTextQueue)
	}

	s.mu.Lock()
	s.busy = 0
	s.change.Broadcast()
	s.mu.Unlock()
	go s.run()
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	s.end()
	if !bytes.Equal(to.Bytes(), want.Bytes()) {
		t.Fatalf("%d bytes saved, %d printed", to.Len(), want.Len())
	}
}
