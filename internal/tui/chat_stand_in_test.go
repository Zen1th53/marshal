package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
)

// standInProvider speaks for the provider of every conversation that a host
// opens from now on, so that no real one starts.
func standInProvider(t *testing.T, open func(provider string) (chattransport.Transport, error)) {
	t.Helper()
	t.Cleanup(app.SetHostDriverForTest(func(provider string) chattransport.DriverFactory {
		return sessiontest.TransportDriver(provider, open)
	}))
}

// marshalChatArgs are the launch options that hold the Marshal back now.
func marshalChatArgs(t *testing.T, w *Workspace, provider string) []string {
	t.Helper()
	args, err := confineMarshalChatFor(provider, w.providerRoot(), nil, w.marshalChatPolicy(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	return args
}
