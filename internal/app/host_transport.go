package app

import (
	"errors"
	"io"
	"os"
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
	return nil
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
