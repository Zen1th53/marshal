package control

import (
	"context"
	"os"
	"sync"
)

// Hub distributes transient invalidations, never durable replay. A cursor from
// another epoch or an older sequence requires a fresh snapshot.
type Hub struct {
	closed   bool
	mu       sync.Mutex
	cursor   Cursor
	capacity int
	subs     map[*subscription]struct{}
	latest   Observation
}

func NewHub(epoch string, capacity int) *Hub {
	if epoch == "" {
		panic("empty host epoch")
	}
	if capacity < 1 {
		capacity = 1
	}
	return &Hub{cursor: Cursor{HostEpoch: epoch}, capacity: capacity, subs: make(map[*subscription]struct{})}
}
func (h *Hub) Cursor() Cursor { h.mu.Lock(); defer h.mu.Unlock(); return h.cursor }
func (h *Hub) Subscribe(ctx context.Context, cursor Cursor) (Subscription, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, os.ErrClosed
	}
	s := &subscription{hub: h, events: make(chan Event, h.capacity), done: make(chan struct{})}
	h.subs[s] = struct{}{}
	if cursor != h.cursor {
		s.events <- Event{Cursor: h.cursor, Kind: ResyncRequired}
	}
	h.mu.Unlock()
	go func() {
		select {
		case <-ctx.Done():
			s.Close()
		case <-s.done:
		}
	}()
	return s, nil
}
func (h *Hub) Publish(target string, revision int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.cursor.Sequence++
	e := Event{Cursor: h.cursor, Kind: Invalidated, TargetID: target, Revision: revision}
	for s := range h.subs {
		select {
		case s.events <- e:
		default:
			// Disconnect after a terminal resync marker. Later invalidations must not
			// conceal the fact that this subscriber missed committed changes.
		drain:
			for {
				select {
				case <-s.events:
				default:
					break drain
				}
			}
			s.events <- Event{Cursor: h.cursor, Kind: ResyncRequired}
			h.closeLocked(s)
		}
	}
}

// PublishObservation advances the cursor and sends each subscriber an
// independent copy. The latest value is retained for clients attaching after
// a poll, including clients that were absent while it ran.
func (h *Hub) PublishObservation(observation Observation) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cursor.Sequence++
	if observation.Quotas != nil {
		h.latest.Quotas = cloneQuotas(observation.Quotas)
	}
	if observation.Host != nil {
		next := observation.Clone()
		host := HostObservation{}
		if h.latest.Host != nil {
			host = *h.latest.Host
		}
		if !next.Host.Sample.At.IsZero() {
			host.Sample = next.Host.Sample
			host.State = next.Host.State
			host.Actions = next.Host.Actions
		}
		if next.Host.ThermalNotice != "" {
			host.ThermalNotice = next.Host.ThermalNotice
		}
		h.latest.Host = &host
	}
	for s := range h.subs {
		o := observation.Clone()
		e := Event{Cursor: h.cursor, Kind: ObservationPublished, Observation: &o}
		select {
		case s.events <- e:
		default:
			for {
				select {
				case <-s.events:
				default:
					s.events <- Event{Cursor: h.cursor, Kind: ResyncRequired}
					h.closeLocked(s)
					goto next
				}
			}
		}
	next:
	}
}

func (h *Hub) LatestObservation() (Observation, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.latest.Quotas == nil && h.latest.Host == nil {
		return Observation{}, false
	}
	return h.latest.Clone(), true
}

type subscription struct {
	hub    *Hub
	events chan Event
	done   chan struct{}
}

func (s *subscription) Events() <-chan Event { return s.events }
func (h *Hub) closeLocked(s *subscription) {
	if _, ok := h.subs[s]; ok {
		delete(h.subs, s)
		close(s.events)
		close(s.done)
	}
}
func (s *subscription) Close() { s.hub.mu.Lock(); defer s.hub.mu.Unlock(); s.hub.closeLocked(s) }

// Close disconnects subscribers when the host has joined its operations.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for s := range h.subs {
		h.closeLocked(s)
	}
}
