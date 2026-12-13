package app

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// BrokerTransport is a launch transport retained independently of terminal clients.
// Closing the transport ends the launch; dropping terminal observers does not.
type BrokerTransport interface {
	io.Closer
	SessionID() string
}

type brokerTransport struct {
	transport       BrokerTransport
	owner, provider string
}

// HasProposalReceiver selects host delivery for a retained launch even when
// the deciding client did not create it. This is a routing hint; decision
// admission still validates the complete canonical request and local authority.
func (h *ExecutionHost) HasProposalReceiver(launch string) bool {
	b := h.Brokers()
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.transports[launch]
	return !b.closed && ok
}

// BindBrokerTransport installs the authenticated launch transport. Composition
// must revoke the previous lease before binding a replacement launch.
func (b *HostBrokers) BindBrokerTransport(launch, owner, provider string, transport BrokerTransport) error {
	if launch == "" || owner == "" || provider == "" || transport == nil {
		return errors.New("incomplete broker transport binding")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return os.ErrClosed
	}
	if b.transports == nil {
		b.transports = make(map[string]brokerTransport)
	}
	if _, exists := b.transports[launch]; exists {
		return errors.New("broker transport already bound")
	}
	b.transports[launch] = brokerTransport{transport, owner, provider}
	if b.hostedLaunches == nil {
		b.hostedLaunches = make(map[string]struct{})
	}
	b.hostedLaunches[launch] = struct{}{}
	return nil
}

// OwnsBrokerLaunch reports whether this host bound the launch receiver, even
// after revocation. It selects the decision service; that service still checks
// the exact request, local authority and live receiver before applying effects.
func (b *HostBrokers) OwnsBrokerLaunch(launch string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.hostedLaunches[launch]
	return ok
}

// BrokerTransportSession checks the retained transport identity after a client detaches.
func (b *HostBrokers) BrokerTransportSession(launch, owner, provider string) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t, ok := b.transports[launch]
	if b.closed || !ok || t.owner != owner || t.provider != provider {
		return "", false
	}
	return t.transport.SessionID(), true
}

// ReleaseBrokerTransport removes a revoked launch from the host. The transport
// owner closes it as part of explicit stop or replacement.
func (b *HostBrokers) ReleaseBrokerTransport(launch string) {
	b.mu.Lock()
	delete(b.transports, launch)
	b.mu.Unlock()
}

// brokerTurnInFlight is a readiness hint. DeliverBrokerTurn still checks
// the binding and the transport arbitrates any concurrent sends.
func (b *HostBrokers) brokerTurnInFlight(launch string) bool {
	b.mu.Lock()
	t := b.transports[launch]
	b.mu.Unlock()
	inFlight, ok := t.transport.(interface{ InFlight() bool })
	return ok && inFlight.InFlight()
}

// DeliverBrokerTurn sends to the retained launch, including when no terminal
// observes it. Admission is serialized with revocation. Transport I/O runs
// outside the lifecycle lock so shutdown can close a backpressured receiver.
func (b *HostBrokers) DeliverBrokerTurn(ctx context.Context, launch, owner, provider, session string, turn chattransport.Turn) error {
	b.mu.Lock()
	if err := ctx.Err(); err != nil {
		b.mu.Unlock()
		return err
	}
	t, ok := b.transports[launch]
	if b.closed || !ok || t.owner != owner || t.provider != provider || (session != "" && t.transport.SessionID() != session) {
		b.mu.Unlock()
		return errors.New("broker delivery belongs to an inactive launch")
	}
	sender, ok := t.transport.(interface {
		Send(context.Context, chattransport.Turn) error
	})
	b.mu.Unlock()
	if !ok {
		return errors.New("broker transport cannot receive turns")
	}
	return sender.Send(ctx, turn)
}

// DeliverBrokerDecision returns an audited owner decision to the retained
// provider receiver. Revocation and shutdown use the same admission boundary
// as text delivery; transport I/O cannot hold up lifecycle shutdown.
func (b *HostBrokers) DeliverBrokerDecision(ctx context.Context, launch, owner, provider, session string, ask chattransport.PermissionAsk, decision chattransport.Decision) error {
	b.mu.Lock()
	if err := ctx.Err(); err != nil {
		b.mu.Unlock()
		return err
	}
	t, ok := b.transports[launch]
	if b.closed || !ok || t.owner != owner || t.provider != provider || (session != "" && t.transport.SessionID() != session) {
		b.mu.Unlock()
		return errors.New("broker decision belongs to an inactive launch")
	}
	receiver, ok := t.transport.(interface {
		Decide(context.Context, chattransport.PermissionAsk, chattransport.Decision) error
	})
	b.mu.Unlock()
	if !ok {
		return errors.New("broker transport cannot receive decisions")
	}
	return receiver.Decide(ctx, ask, decision)
}
