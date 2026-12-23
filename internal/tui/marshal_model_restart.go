package tui

import (
	"context"
	"strconv"
)

const hostRestartModel = "restart chat for model"

type modelRestartRequest struct {
	Provider, Target string
}

// The journal and its host name the same provider process, even when a
// conversation has been opened several times in one window.
func restartProcess(id string, generation uint64) string {
	if id == "" || generation == 0 {
		return ""
	}
	return webBindingHash("restart", id, strconv.FormatUint(generation, 10))
}

func (w *Workspace) modelRestartTarget(provider string) string {
	if w.chatBinding.modeChanging() || provider == "" {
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
	if pending || len(w.pendingInboxRequests()) != 0 {
		return ""
	}
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	if w.chat.launch == "" || !w.nativeChatLiveLocked() || w.chat.provider != provider || w.chat.turnRunning || w.chat.view.Thinking() || w.chat.view.Text() != "" || len(w.chat.asks) > 0 {
		return ""
	}
	if busy, ok := w.chat.tr.(interface{ InFlight() bool }); ok && busy.InFlight() {
		return ""
	}
	switch view := w.chat.tr.(type) {
	case *clientChat:
		return restartProcess(view.conversation, view.generation.Load())
	case *hostChatView:
		c := view.Conversation().State().Conversation
		return restartProcess(c.ID, c.Generation)
	}
	return webBindingHash("restart", w.chat.launch)
}

func (w *Workspace) restartForModel(ctx context.Context, provider, target string) string {
	const changed = "Choice saved for the next start. The chat changed or has unfinished work. Try again when it is idle."
	if target == "" || w.modelRestartTarget(provider) != target {
		return changed
	}
	if w.attachedWindow() {
		text, err := w.askHost(ctx, hostRestartModel, hostCommand{Restart: &modelRestartRequest{Provider: provider, Target: target}})
		if err != nil {
			return "Choice saved. Could not confirm the restart. Check the chat before trying again."
		}
		return text
	}
	// A provider can offer a model that has not passed its planner check.
	// Check the saved choice before giving up the working conversation.
	model, _, err := w.marshalOwnChoice(ctx, provider)
	if err != nil || w.runtime == nil {
		return "Could not read the saved choice. The chat is still open."
	}
	if w.runtime.RoleModelCheck(ctx, "planner", provider, model) != "" {
		return "Choice saved. The chat is still open. Check the new model or choose a checked model before restarting."
	}
	if _, err := w.marshalChatEffortArgs(ctx, provider, w.providerRoot(), nil); err != nil {
		return "Choice saved. The chat is still open. Check the engine and model before restarting."
	}
	w.chatBinding.launchMu.Lock()
	if view := w.hostedView(); view != nil {
		session := view.Conversation()
		queued, err := session.Queue().Open(ctx)
		if err != nil || len(queued) != 0 || len(session.Asks()) != 0 {
			w.chatBinding.launchMu.Unlock()
			return "Choice saved for the next start. The chat must be idle to restart."
		}
	}
	if ctx.Err() != nil || w.modelRestartTarget(provider) != target {
		w.chatBinding.launchMu.Unlock()
		return changed
	}
	stopped := w.stopChatForRestart("")
	w.chatBinding.launchMu.Unlock()
	if stopped(ctx) != nil || w.ensureMarshalChat(ctx) != nil {
		return "Choice saved. The chat could not restart. Press Enter on the Board to try again."
	}
	return "Choice saved. The Marshal chat restarted."
}
