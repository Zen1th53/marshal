package tui

import (
	"context"
	"errors"
	"fmt"
)

// MCP is machinery: while it works the owner never sees it. mcpFault is the
// one place a failure of it is kept. A launch failure also gives the
// operator a way to retry the chat.
type mcpFault struct {
	text   string
	launch bool
}

// noteMCPFailure records why MCP failed, replacing an older reason.
func (w *Workspace) noteMCPFailure(why string) {
	if why == "" {
		return
	}
	w.mcpFault.Store(&mcpFault{text: why})
}

var errProposalWorkspaceClosed = errors.New("workspace closed")

func (w *Workspace) marshalMCPLaunchFailed(ctx context.Context, provider string, cause error) error {
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(cause, errProposalWorkspaceClosed) {
		return context.Canceled
	}
	err := marshalNotStarted(provider, fmt.Errorf("MCP delivery failed: %w", redactedCause{cause}))
	w.mcpFault.Store(&mcpFault{text: err.Error(), launch: true})
	return err
}

// mcpFaultNow is the last failure, of the host in a window that is attached.
func (w *Workspace) mcpFaultNow() *mcpFault {
	if w.followsHost() {
		if fault := w.attached.now().Faults.mcpFault(); fault != nil {
			return fault
		}
	}
	return w.mcpFault.Load()
}

func (w *Workspace) marshalMCPLaunchFailure() string {
	if fault := w.mcpFaultNow(); fault != nil && fault.launch {
		return fault.text
	}
	return ""
}

// mcpFailure is the last MCP failure, or "" while MCP works.
func (w *Workspace) mcpFailure() string {
	if p := w.mcpFaultNow(); p != nil {
		return p.text
	}
	return ""
}

// mcpFailed reports whether MCP has failed in this session.
func (w *Workspace) mcpFailed() bool { return w.mcpFaultNow() != nil }

// mcpNoFailure is what F6 and its palette row say while MCP works.
const mcpNoFailure = "MCP is working; there is no failure to show."

// showMCPFailure is F6: the MCP failure's detail, or that there is none.
func (w *Workspace) showMCPFailure(context.Context) {
	if why := w.mcpFailure(); why != "" {
		w.setOutput("MCP failure\n"+why, true)
		return
	}
	w.setOutput(mcpNoFailure, false)
}
