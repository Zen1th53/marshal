package computer

import (
	"context"
	"testing"
)

func TestSummary(t *testing.T) {
	busy := 25.0
	p := New(Needs{Read: func(context.Context) (Reading, error) {
		return Reading{Threads: 8, Processor: &busy, Disk: &Space{Total: 2e12}}, nil
	}})
	ctx, stop := context.WithCancel(t.Context())
	defer p.Wait()
	defer stop()
	first := make(chan struct{}, 1)
	p.Begin(ctx, func() { first <- struct{}{} })
	<-first
	if got := p.Summary(1); got != "1 worker · Processor 25% busy on 8 logical cores · 2000 GB free on the project drive" {
		t.Error(got)
	}
	if got := New(Needs{}).Summary(9); got != "9 workers" {
		t.Error(got)
	}
}
