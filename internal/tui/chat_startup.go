package tui

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/tmux"
)

const chatStartupNotice = "Chat is starting. Keys typed in the chat pane now are discarded."
const chatStartupDropped = "Any keys typed in the chat pane during startup were discarded."

func chatTrustWords(name string) string {
	return name + " asks whether you trust this folder. In terminal chat (F11 from the Board), choose with the keys shown. " + chatStartupDropped
}

type chatStartupPhase uint8

const (
	chatStartupDone chatStartupPhase = iota
	chatStartupHolding
	chatStartupDialog
)

func (w *Workspace) chatStartupStatus() string {
	w.tmuxMu.Lock()
	defer w.tmuxMu.Unlock()
	if a := w.tmuxActiveWins["marshal-chat"]; a != nil && a.chatStartup == chatStartupHolding && a.state != "failed" {
		return chatStartupNotice
	}
	return ""
}

// Board and Web messages stay queued while raw pane input is held and while
// the owner is answering a provider's startup dialog.
func (w *Workspace) chatStartupBlocksDelivery(pane string) bool {
	w.tmuxMu.Lock()
	defer w.tmuxMu.Unlock()
	a := w.tmuxActiveWins["marshal-chat"]
	return a != nil && a.paneID == pane && (a.chatStartup != chatStartupDone || a.chatPrompt == chatWaitTrust)
}

// Capture and release are serialized with respawn so an observation from the
// previous process cannot enable input on its replacement.
func (w *Workspace) captureChatStartup(ctx context.Context, agent *activeTmuxAgent, last *string) (string, error) {
	w.chatStartupMu.Lock()
	defer w.chatStartupMu.Unlock()
	w.tmuxMu.Lock()
	pane, provider, phase := agent.paneID, agent.provider, agent.chatStartup
	w.tmuxMu.Unlock()
	frame, err := tmux.CaptureVisiblePaneStyled(ctx, pane)
	if err != nil {
		*last = ""
		if phase == chatStartupDone {
			w.observeChatInput(pane, provider, "")
		}
		return "", err
	}
	if phase == chatStartupDone {
		if frame == *last && frame != "" {
			return frame, nil
		}
		*last = frame
		w.observeChatInput(pane, provider, frame)
		w.requestRepaint()
		return frame, nil
	}

	// Both Boards can show the current dialog while pane input settles.
	w.observeChatInput(pane, provider, frame)
	next := nextChatStartupPhase(phase, provider, frame)
	if next == phase {
		return frame, nil
	}
	// A partial draw cannot open input or release queued messages.
	select {
	case <-ctx.Done():
		return frame, ctx.Err()
	case <-time.After(saySettle):
	}
	second, err := tmux.CaptureVisiblePaneStyled(ctx, pane)
	if err != nil || second != frame {
		return frame, err
	}
	if phase == chatStartupHolding {
		if err := tmux.SetPaneReadOnly(ctx, pane, false); err != nil {
			return frame, err
		}
	}
	w.tmuxMu.Lock()
	agent.chatStartup = next
	w.tmuxMu.Unlock()
	if next == chatStartupDone {
		w.RecordActivity(chatStartupDropped)
	} else {
		w.requestRepaint()
	}
	return frame, nil
}

func nextChatStartupPhase(phase chatStartupPhase, provider, frame string) chatStartupPhase {
	dialect := composerDialectFor(provider)
	surface, composer := chatComposerSurface(dialect, frame)
	wait := chatWaitingFor(surface)
	switch {
	case providerDialogOpen(surface), wait != chatWaitNone && wait != chatWaitTrust:
		return chatStartupDialog
	case wait == chatWaitNone && (composerClear(dialect, frame) ||
		composer && !chatActiveWork(plainPaneLines(frame))):
		return chatStartupDone
	default:
		return phase
	}
}
