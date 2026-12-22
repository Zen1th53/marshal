package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/usage"
)

// chatAsks is a provider whose permission tool Marshal answers.
type chatAsks interface {
	Ask(context.Context, chattransport.PermissionAsk) (chattransport.Decision, error)
}

// TransportDriver makes a driver of a chat transport, for a provider whose
// session driver is not in use yet. It can do what the transport can: messages,
// permission requests and continuing a session.
func TransportDriver(provider string, open func(string) (chattransport.Transport, error)) chattransport.DriverFactory {
	return func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
		tr, err := open(provider)
		if err != nil {
			return nil, err
		}
		return &transportDriver{provider: provider, tr: tr, generation: max(o.Generation, 1),
			out: make(chan chattransport.Observation), done: make(chan struct{})}, nil
	}
}

type transportDriver struct {
	provider string
	tr       chattransport.Transport
	out      chan chattransport.Observation
	done     chan struct{}

	mu         sync.Mutex
	generation uint64
	turn       string
	started    bool
	closed     bool
}

func (d *transportDriver) Capabilities() chattransport.Capabilities {
	return chattransport.Capabilities{Permissions: true, Resume: true, Limits: d.provider == "claude"}
}

func (d *transportDriver) Events() <-chan chattransport.Observation { return d.out }

func (d *transportDriver) Start(ctx context.Context, s chattransport.Session) error {
	d.mu.Lock()
	started, closed := d.started, d.closed
	d.mu.Unlock()
	switch {
	case closed:
		return chattransport.Refuse(chattransport.ErrDriverClosed)
	case started:
		return chattransport.Refuse(chattransport.ErrAlreadyStarted)
	}
	if err := d.tr.Start(ctx, s); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return chattransport.Refuse(chattransport.ErrDriverClosed)
	}
	d.started = true
	go d.pump()
	return nil
}

func (d *transportDriver) pump() {
	defer close(d.out)
	events, asks := d.tr.Events(), d.tr.Permissions()
	for {
		var seen chattransport.Observation
		select {
		case <-d.done:
			return
		case e, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			seen = d.observe(e)
		case ask, ok := <-asks:
			if !ok {
				asks = nil
				continue
			}
			seen = chattransport.Observation{Call: ask.ID, Ask: &ask}
			d.mu.Lock()
			seen.Generation, seen.Turn = d.generation, chattransport.TurnID(d.turn)
			d.mu.Unlock()
		}
		seen.At = time.Now()
		select {
		case d.out <- seen:
		case <-d.done:
			return
		}
	}
}

func (d *transportDriver) observe(e chattransport.Event) chattransport.Observation {
	d.mu.Lock()
	defer d.mu.Unlock()
	if e.TurnID == "" {
		e.TurnID = d.turn
	}
	if (e.Kind == chattransport.EventResult || e.Kind == chattransport.EventExit) && e.TurnID == d.turn {
		d.turn = ""
	}
	return chattransport.Observation{Generation: d.generation, Turn: chattransport.TurnID(e.TurnID), Call: e.ToolID, Event: &e, Usage: e.Usage}
}

func (d *transportDriver) Send(ctx context.Context, turn chattransport.Turn, how chattransport.Delivery) error {
	if how.Steer != "" {
		return chattransport.Unsupported(d.provider, "adding to a running turn")
	}
	d.mu.Lock()
	switch {
	case d.closed:
		d.mu.Unlock()
		return chattransport.Refuse(chattransport.ErrDriverClosed)
	case !d.started:
		d.mu.Unlock()
		return chattransport.Refuse(chattransport.ErrNotRunning)
	case d.turn != "":
		d.mu.Unlock()
		return chattransport.Refuse(chattransport.ErrTurnBusy)
	}
	d.turn = turn.ID
	d.mu.Unlock()
	err := d.tr.Send(ctx, turn)
	if err != nil {
		d.mu.Lock()
		if d.turn == turn.ID {
			d.turn = ""
		}
		d.mu.Unlock()
	}
	return err
}

func (d *transportDriver) Interrupt(context.Context, chattransport.TurnID) error {
	return chattransport.Unsupported(d.provider, "stopping a turn")
}

func (d *transportDriver) Decide(ctx context.Context, ask chattransport.PermissionAsk, decision chattransport.Decision) error {
	return d.tr.Decide(ctx, ask, decision)
}

func (d *transportDriver) Ask(ctx context.Context, ask chattransport.PermissionAsk) (chattransport.Decision, error) {
	if broker, ok := d.tr.(chatAsks); ok {
		return broker.Ask(ctx, ask)
	}
	return chattransport.Decision{}, errors.New("provider has no structured permission broker")
}

func (d *transportDriver) Resume(ctx context.Context, ref chattransport.SessionRef) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case d.closed:
		return chattransport.Refuse(chattransport.ErrDriverClosed)
	case !d.started:
		return chattransport.Refuse(chattransport.ErrNotRunning)
	}
	// The number goes up first: the new process can speak before Resume returns.
	d.generation++
	d.turn = ""
	return d.tr.Resume(ctx, ref.ID)
}

func (d *transportDriver) Fork(context.Context, chattransport.SessionRef) (chattransport.SessionRef, error) {
	return chattransport.SessionRef{}, chattransport.Unsupported(d.provider, "copying a session")
}

func (d *transportDriver) Limits(context.Context) (usage.Quota, error) {
	if d.provider == "claude" {
		// The transport saves what Claude says about its limits before it passes
		// on the end of the turn. This reads that file and asks nobody.
		return usage.ReadClaude(time.Now(), "", usage.ClaudeRateLimitCache()), nil
	}
	return usage.Quota{}, chattransport.Unsupported(d.provider, "reading limits")
}

func (d *transportDriver) Close() error {
	d.mu.Lock()
	closed, started := d.closed, d.started
	d.closed = true
	d.mu.Unlock()
	if closed {
		return nil
	}
	err := d.tr.Close()
	close(d.done)
	if !started {
		close(d.out)
	}
	return err
}
