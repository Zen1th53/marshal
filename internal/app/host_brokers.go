package app

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Zen1th53/marshal/internal/permission"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
)

// HostBrokers owns launch-bound listeners until launch revocation or shutdown.
// Transport binding remains checked by the launch adapter on every request.
type HostBrokers struct {
	mu         sync.Mutex
	closed     bool
	leases     map[*hostBrokerLease]struct{}
	transports map[string]brokerTransport
	// hostedLaunches also retains revoked receivers so clients cannot route a
	// stale host decision into their local application path.
	hostedLaunches map[string]struct{}
}
type hostBrokerLease struct {
	once   sync.Once
	close  func()
	revoke func()
}

func (b *HostBrokers) shutdown() {
	b.mu.Lock()
	b.closed = true
	leases := make([]*hostBrokerLease, 0, len(b.leases))
	for lease := range b.leases {
		leases = append(leases, lease)
	}
	transports := b.transports
	b.transports = nil
	b.mu.Unlock()
	for _, lease := range leases {
		lease.revoke()
	}
	for _, t := range transports {
		_ = t.transport.Close()
	}
	for _, lease := range leases {
		lease.once.Do(lease.close)
	}
}

// Brokers returns the host-owned broker lifecycle, independent of subscriptions.
func (h *ExecutionHost) Brokers() *HostBrokers { return &h.brokers }

// RecordPermissionRequest writes the existing authority audit without changing
// the decision's launch, approval binding, actor or deadline.
func (r *Runtime) RecordPermissionRequest(ctx context.Context, event model.Event) error {
	return r.store.AppendEvent(ctx, nil, event)
}

// PermissionDecisionEvents reads the canonical decision audit for clients that
// reconnect after a permission was settled without an attached terminal.
func (r *Runtime) PermissionDecisionEvents(ctx context.Context) ([]model.Event, error) {
	events, err := r.store.ListEvents(ctx)
	if err != nil {
		return nil, err
	}
	var decisions []model.Event
	for _, event := range events {
		if event.Type == "PERMISSION_DECIDED" && event.Data["source"] == "marshal" {
			decisions = append(decisions, event)
		}
	}
	return decisions, nil
}

// RecordProposalRefusal retains the durable refusal journal and audit together.
func (r *Runtime) RecordProposalRefusal(ctx context.Context, markerID string, receipt json.RawMessage, outcome string, audit map[string]any) error {
	return r.store.RecordMarshalRefusalJournal(ctx, r.ProjectID(), markerID, string(receipt), outcome, audit)
}

// AdmitPermissionRequest preserves the exact source and permission key before
// a decision is queued. A completed occurrence cannot regain application authority.
func (r *Runtime) AdmitPermissionRequest(ctx context.Context, req permission.Request) (permission.Request, bool, error) {
	req = PrepareReadPermission(req)
	var settled bool
	var err error
	req, settled, err = r.bindPermissionProposalSource(ctx, req)
	if err != nil || settled {
		return req, settled, err
	}
	if req.ProposalID != "" {
		raw, err := json.Marshal(req)
		if err != nil {
			return req, false, err
		}
		if err = r.store.BindMarshalProposal(ctx, r.ProjectID(), req.ProposalID, string(raw), req.Key()); err != nil {
			return req, false, err
		}
	}
	return req, false, nil
}

// MemoryPermissionRequest keeps the reviewed candidate text and source in the
// existing permission binding, with protocol excerpts withheld.
func MemoryPermissionRequest(rec model.MemoryRecordV2) permission.Request {
	return permission.Request{Kind: "memory", Object: rec.ID, Scope: "project memory, persistent", Who: "Local request (unverified)", Reason: fmt.Sprintf("Retain candidate from %v, session %s, date %s: %s", rec.ExtMeta["provider"], rec.SessionID, rec.ObservedAt.Format(time.RFC3339), hideBriefProtocol(rec.Body))}
}
