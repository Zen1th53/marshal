package app

import (
	"context"
	"sync"
)

// hostManualRequests holds the Manual steps that a client asked for and that
// run now. A step belongs to the host: it goes on when the terminal that asked
// for it is closed, and ends early only when the owner stops it by its request
// ID or when the host ends.
type hostManualRequests struct {
	mu   sync.Mutex
	stop map[string]context.CancelFunc
}

// begin returns the context of the step and the call that ends its entry.
func (r *hostManualRequests) begin(ctx context.Context, request string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	r.mu.Lock()
	if r.stop == nil {
		r.stop = map[string]context.CancelFunc{}
	}
	_, taken := r.stop[request]
	if !taken {
		r.stop[request] = cancel
	}
	r.mu.Unlock()
	return ctx, func() {
		if !taken {
			r.mu.Lock()
			delete(r.stop, request)
			r.mu.Unlock()
		}
		cancel()
	}
}

// end stops the step of a request and reports whether one ran.
func (r *hostManualRequests) end(request string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	cancel, ok := r.stop[request]
	if ok {
		cancel()
	}
	return ok
}
