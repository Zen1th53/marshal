package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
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

// webReconnectBinding names the failure that a new connection can end now, ""
// when there is none or the Marshal is in a step.
func (w *Workspace) webReconnectBinding() string {
	if w.attachedWindow() {
		return ""
	}
	fault := w.mcpFault.Load()
	if fault == nil || w.marshalEngineHeld() != "" {
		return ""
	}
	m := w.marshalSession()
	m.mu.Lock()
	busy := m.marshalStepLocked()
	m.mu.Unlock()
	if busy {
		return ""
	}
	return teamDigest("tools", fmt.Sprint(fault.launch), fault.text)
}

// webReconnectTools starts the Marshal's chat with a new connection to Marshal's
// own tools. The conversation goes on. The failure stays until that worked.
func (w *Workspace) webReconnectTools(ctx context.Context, binding string) (string, error) {
	fault := w.mcpFault.Load()
	if fault == nil || w.webReconnectBinding() != binding {
		return "", errors.New("the connection changed meanwhile, or the Marshal is working. Look again")
	}
	if !fault.launch {
		// This chat is open, but its connection is lost.
		if err := w.closeChatForRestart(ctx); err != nil {
			return "", err
		}
	}
	if err := webStartChat(w, byOwner(ctx)); err != nil {
		return "", fmt.Errorf("Marshal's tools could not be connected again: %w", err)
	}
	w.mcpFault.CompareAndSwap(fault, nil)
	return "Marshal's tools are connected again, and the conversation goes on.", nil
}

// webToolsWords says a failure of Marshal's own tools without a command to type:
// the page has buttons for what the terminal's text names.
func webToolsWords(why string) string {
	return strings.NewReplacer(
		" "+chatMCPRepairInstructions, " The conversation is kept.",
		"run `marshal report` and update Marshal", "report it, and update Marshal",
	).Replace(why)
}
