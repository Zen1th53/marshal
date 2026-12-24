//go:build governed

package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/codexrpc"
)

// The governed edition still reaches Claude Code and Codex over Marshal's own
// connection where the ACP adapter cannot be used. The default edition has no
// such connection, see host_direct_extreme.go.
const directConnections = true

const unlessOff = ", unless you turn the adapter off"

// open chooses the connection of the next process and starts it. session is the
// provider's own session to go on with, or empty.
func (d *bridgedDriver) open(ctx context.Context, session string) error {
	before, afresh := d.record()
	var lines []string
	switch {
	case (session != "" || afresh) && !overACP(before):
		// It lives on Marshal's own connection and stays there.
	case d.adapters.Wanted(d.launch.Provider):
		line, err := d.openAdapter(ctx, session, false)
		if err == nil || line == "" {
			return err
		}
		lines = append(lines, line)
	}
	afresh = session != "" && overACP(before) && !d.bridge.sharesSessions
	s := d.session
	if s.SessionID = session; afresh {
		s.SessionID = ""
	}
	why := lines
	s, lines = d.keeping(s, lines)
	inner, err := d.direct(d.driverOptions())
	if err != nil {
		return err
	}
	return d.notKept(d.start(ctx, &bridgeRun{SessionDriver: inner}, s, afresh, lines), why)
}

// keeping adds the owner's mode to a launch over Marshal's own connection, and
// says so in the line that tells why this connection is used.
func (d *bridgedDriver) keeping(s chattransport.Session, lines []string) (chattransport.Session, []string) {
	d.mu.Lock()
	mode, args := d.mode, d.modeArgs
	d.mu.Unlock()
	if len(args) == 0 {
		return s, lines
	}
	s.Args = append(slices.Clone(s.Args), args...)
	if n := len(lines); n > 0 {
		lines = slices.Clone(lines)
		lines[n-1] += fmt.Sprintf(" It stays %s, as you chose.", mode)
	}
	return s, lines
}

// notKept names the owner's mode in the error of a start that did not confirm
// it, and why the adapter was not used.
func (d *bridgedDriver) notKept(err error, lines []string) error {
	d.mu.Lock()
	mode := d.mode
	d.mu.Unlock()
	if mode == "" || !errors.Is(err, chattransport.ErrUnqualified) {
		return err
	}
	return fmt.Errorf("%s%s was not started, because the mode you chose, %s, has to stay in force: %w", strings.Join(append(lines, ""), " "), d.name(), mode, err)
}

func openCodex(_ HostLaunch, o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	return codexrpc.NewSession(codexrpc.Options{Version: buildversion.Version}, o), nil
}

func openOwnCodex(l HostLaunch, o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	o.Runner = heldRunner{Runner: hostRunner(o.Runner), hold: func(context.Context) (func(), []string, error) {
		if CodexRootRule == nil {
			return func() {}, nil, nil
		}
		remove, note := CodexRootRule(l.dir, l.Args, HostTrustsCodexProject())
		if note != "" && l.note != nil {
			l.note(note)
		}
		return remove, nil, nil
	}}
	return openCodex(l, o)
}

// claudeOnPipe lets Claude Code ask for permission on the pipes that Marshal
// already holds; the driver answers there. Without it Claude would ask through a
// tool of Marshal's server, which has no way to the host's conversations.
type claudeOnPipe struct{ chattransport.Runner }

func openClaude(_ HostLaunch, o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	o.Runner = claudeOnPipe{hostRunner(o.Runner)}
	return chattransport.NewClaudeSession(o), nil
}

func (r claudeOnPipe) Start(ctx context.Context, binary, dir string, args, env []string) (chattransport.Process, error) {
	args = slices.Clone(args)
	at := slices.Index(args, "--permission-prompt-tool")
	if at < 0 || at+1 == len(args) || args[at+1] != chattransport.ClaudePermissionTool {
		return nil, errors.New("the Claude Code launch names no way to ask for permission")
	}
	args[at+1] = "stdio"
	return r.Runner.Start(ctx, binary, dir, args, env)
}
