package memory

import (
	"context"
	"sync/atomic"
	"testing"
)

// The memory is read when it says that it has changed, and not in between.
func TestTheMemorySaysWhenItHasChanged(t *testing.T) {
	var asked atomic.Int32
	signs, drawn := make(chan struct{}), make(chan struct{}, 9)
	p := New(Needs{
		Waiting: func() ([]Candidate, error) {
			return make([]Candidate, asked.Add(1)), nil
		},
		Changed: func(ctx context.Context) <-chan struct{} { return signs },
	})
	p.Begin(context.Background(), func() { drawn <- struct{}{} })
	<-drawn
	signs <- struct{}{}
	<-drawn
	close(signs)
	p.Wait()
	if n := asked.Load(); n != 2 {
		t.Errorf("it was read %d times", n)
	}
}
