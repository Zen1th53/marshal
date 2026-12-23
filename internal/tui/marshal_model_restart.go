package tui

import "context"

// Bind the explicit restart choice to the idle chat the owner saw. A window
// attached to another process cannot restart that process's chat here.
func (w *Workspace) modelRestartTarget(provider string) string {
	if w.attachedWindow() || provider == "" {
		return ""
	}
	if m := w.marshalLive.Load(); m != nil {
		m.mu.Lock()
		busy := m.marshalStepLocked()
		m.mu.Unlock()
		if busy {
			return ""
		}
	}
	w.say.mu.Lock()
	pending := len(w.say.pending)+len(w.say.opening) > 0
	w.say.mu.Unlock()
	if pending {
		return ""
	}
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	if !w.nativeChatLiveLocked() || w.chat.provider != provider || w.chat.turnRunning || w.chat.view.Thinking() || w.chat.view.Text() != "" || len(w.chat.asks) > 0 {
		return ""
	}
	if busy, ok := w.chat.tr.(interface{ InFlight() bool }); ok && busy.InFlight() {
		return ""
	}
	return webBindingHash("restart", w.chat.launch)
}

func (w *Workspace) restartForModel(ctx context.Context, provider, target string) string {
	w.chatBinding.launchMu.Lock()
	if target == "" || w.modelRestartTarget(provider) != target || len(w.pendingInboxRequests()) != 0 {
		w.chatBinding.launchMu.Unlock()
		return "Choice saved for the next start. The chat changed or has unfinished work. Try again when it is idle."
	}
	stopped := w.stopChatForRestart("")
	w.chatBinding.launchMu.Unlock()
	if stopped(ctx) != nil || w.ensureMarshalChat(ctx) != nil {
		return "Choice saved. The chat could not restart. Press Enter on the Board to try again."
	}
	return "Choice saved. The Marshal chat restarted."
}
