package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

// Marshal 1.0.x kept no journal of its conversations. Its binding names only the
// provider's session. That session is continued where the provider can do it; in
// any case its name stays in the binding, and the owner is told what became of it.

// earlierChat is the conversation that was open when this version took over.
type earlierChat struct {
	Provider string `json:"provider"`
	Session  string `json:"session"`
	// Pane is the old window it may still be open in.
	Pane string `json:"pane,omitempty"`
	// Conversation is the first one opened here since. What the owner is told
	// about the earlier one belongs to it.
	Conversation string `json:"conversation,omitempty"`
}

// withoutJournal reports a conversation that only the provider has: one of an
// earlier version, or one the owner chose from the provider's own.
func (b chatBinding) withoutJournal() bool { return b.Conversation == "" && b.SessionID != "" }

// earlierAfter is the earlier conversation to keep when next replaces b.
func (b chatBinding) earlierAfter(next chatBinding) *earlierChat {
	kept := next.Earlier
	if kept == nil {
		kept = b.Earlier
	}
	// A choice that did not open is undone and leaves nothing.
	if b.withoutJournal() && !next.withoutJournal() && (b.Chosen == "" || b.Chosen == next.SessionID) {
		kept = &earlierChat{Provider: canonicalNeutralProvider(b.Provider), Session: b.SessionID, Pane: b.PaneID}
	}
	if kept == nil {
		return nil
	}
	e := *kept
	if e.Conversation == "" {
		e.Conversation = next.Conversation
	}
	return &e
}

// continuesEarlier reports that the open conversation is the earlier one.
func (b chatBinding) continuesEarlier() bool {
	return b.Earlier != nil && b.Conversation != "" && b.Earlier.Conversation == b.Conversation && b.Earlier.Session == b.SessionID
}

// earlierChatNote tells what became of the earlier conversation, or is empty when
// conversation is not the first one since.
func (w *Workspace) earlierChatNote(conversation string) string {
	root := w.providerRoot()
	b := loadChatBinding(root)
	if conversation == "" || b.Conversation != conversation || b.Earlier == nil || b.Earlier.Conversation != conversation {
		return ""
	}
	name := providerDisplayName(b.Earlier.Provider)
	switch {
	case b.continuesEarlier():
		return fmt.Sprintf("Your earlier conversation with %s goes on here. %s still has it; its older text is not shown.", name, name)
	case b.Earlier.Provider == "claude" && claudeDeleted(root, b.Earlier.Session):
		return "This is a new conversation. Claude no longer has your earlier one."
	}
	return fmt.Sprintf("This is a new conversation. Your earlier one is still with %s: type /sessions earlier to go on with it.", name)
}

// keptConversation finds the kept conversation by its ID in the list. It needs
// no permission to read the provider's history: Marshal opened it itself.
func (w *Workspace) keptConversation(root, id string) (app.HostConversation, bool) {
	e := loadChatBinding(root).Earlier
	if e == nil || w.earlierChatID(root, *e) != id {
		return app.HostConversation{}, false
	}
	return app.HostConversation{Provider: e.Provider, ProviderSession: e.Session}, true
}

func (w *Workspace) earlierChatID(root string, e earlierChat) string {
	return app.EarlierConversationID(app.NativeConversation{ID: app.NativeConversationID(e.Provider, root, e.Session), Provider: e.Provider})
}

// openKeptChat is /sessions earlier.
func (w *Workspace) openKeptChat(ctx context.Context) (string, error) {
	root := w.providerRoot()
	b := loadChatBinding(root)
	switch {
	case b.Earlier == nil:
		return "", errors.New("no conversation of an earlier version is kept in this project; /sessions lists the others")
	case b.continuesEarlier():
		return "The earlier conversation is open already.", nil
	}
	out, err := w.changeConversation(ctx, w.earlierChatID(root, *b.Earlier), control.ResumeSession{}, "The earlier conversation is open.")
	return out, keptChatRefused(err)
}

// keptChatRefused shows the owner the reason of openEarlierChatLocked. It comes
// back from the background Marshal as text, behind the word for its kind.
func keptChatRefused(err error) error {
	if err == nil {
		return nil
	}
	for _, kind := range []error{model.ErrUnavailable, model.ErrConflict, model.ErrNotFound} {
		reason, ok := strings.CutPrefix(err.Error(), kind.Error()+": ")
		if ok && reason != "" && !strings.ContainsAny(reason, "\r\n") && !strings.Contains(reason, ": ") {
			return plainSentence(strings.ToUpper(reason[:1])+reason[1:], err)
		}
	}
	return err
}
