//go:build !governed && unix

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/Zen1th53/marshal/internal/proposalmcp"
)

// Listen preserves the broker protocol and spool options supplied by launch
// composition. Shutdown revokes canonical authority before removing endpoints.
func (b *HostBrokers) Listen(handler proposalmcp.Handler, options proposalmcp.Options, revoke func()) (proposalmcp.Config, func(), error) {
	if handler == nil || revoke == nil {
		return proposalmcp.Config{}, nil, errors.New("broker handler and revocation are required")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return proposalmcp.Config{}, nil, os.ErrClosed
	}
	cfg, closeServer, err := proposalmcp.ListenWith(func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		b.mu.Lock()
		closed := b.closed
		b.mu.Unlock()
		if closed {
			return nil, os.ErrClosed
		}
		return handler(ctx, method, raw)
	}, options)
	if err != nil {
		return cfg, nil, err
	}
	lease := &hostBrokerLease{close: closeServer, revoke: revoke}
	if b.leases == nil {
		b.leases = make(map[*hostBrokerLease]struct{})
	}
	b.leases[lease] = struct{}{}
	return cfg, func() {
		lease.once.Do(closeServer)
		b.mu.Lock()
		delete(b.leases, lease)
		b.mu.Unlock()
	}, nil
}
