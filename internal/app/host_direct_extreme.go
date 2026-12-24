//go:build !governed

package app

import (
	"context"
	"errors"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
)

// The default edition reaches Claude Code and Codex over their ACP adapters
// only. When an adapter cannot start, nothing takes its place: the owner is told
// what is missing.
const directConnections = false

const unlessOff = ""

// errOnlyOverACP: nothing here starts the provider's own program for a
// conversation.
var errOnlyOverACP = errors.New("a conversation with this provider runs over its ACP adapter only")

func openClaude(HostLaunch, chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	return nil, errOnlyOverACP
}

func openCodex(HostLaunch, chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	return nil, errOnlyOverACP
}

func openOwnCodex(HostLaunch, chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	return nil, errOnlyOverACP
}

func (m *MarshalCLI) directRoleArgs(string, string, string, string, []string) ([]string, func(), error) {
	return nil, nil, errOnlyOverACP
}

// chosenAdapters: there is no choice, every conversation uses the adapter.
func chosenAdapters(a ACPAdapters) ACPAdapters { return a }

// open starts the next process. session is the provider's own session to go on
// with, or empty. A session of the connection that earlier versions had is not
// opened over the adapter: the conversation begins a new one, which is told
// everything from Marshal's own record. So does one whose session is gone.
func (d *bridgedDriver) open(ctx context.Context, session string) error {
	before, _ := d.record()
	afresh := session != "" && !overACP(before) && d.told()
	line, err := d.openAdapter(ctx, session, afresh)
	if session != "" && !afresh && errors.Is(err, acp.ErrSessionGone) && d.told() {
		line, err = d.openAdapter(ctx, session, true)
	}
	if err == nil || line == "" {
		return err
	}
	refusal := &HostRefusal{Reason: line, cause: err}
	var problem *ACPAdapterProblem
	if !errors.As(err, &problem) && errors.Is(err, errNotCarried) {
		// Trying again would end the same way.
		refusal.SwitchTo = otherMarshals(d.launch.Provider)
	}
	return refusal
}

// told reports whether Marshal's own record can tell a new session what was said.
func (d *bridgedDriver) told() bool {
	return d.host != nil && d.host.transcript != nil && d.host.transcript.said()
}
