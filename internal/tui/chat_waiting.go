package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
)

// A message that the owner writes while the Marshal answers waits in the host,
// which saves it. It goes out when its turn comes, also after this window has
// closed, and every window and the Web Board list it. This window keeps only
// what the host cannot have yet: a message for a chat that is changing.

// readyLocked is the first message that can be handed over now. In a chat of the
// host an owner's message is never held up here: whatever waits before it does
// not keep it in this window, where it would be lost with the window. A notice
// still waits for the end of the turn. The caller holds say.mu.
func (s *sayState) readyLocked(hosted, busy bool) sayItem {
	if hosted && busy {
		for _, item := range s.pending {
			if item.turn.Owner {
				return item
			}
		}
	}
	return s.pending[0]
}

// handedSaid lists the messages that the host has and that were still waiting
// when this window looked last.
func (w *Workspace) handedSaid() []sayEcho {
	w.say.mu.Lock()
	defer w.say.mu.Unlock()
	var handed []sayEcho
	for _, e := range w.say.echo {
		if e.handed && e.State == sayQueued {
			handed = append(handed, e)
		}
	}
	return handed
}

// settleHanded brings the echoes up to what the host said after they were
// handed over. A message that is not open any more was answered or removed.
func (w *Workspace) settleHanded(handed []sayEcho, log *consoleThreadLog) {
	if len(handed) == 0 {
		return
	}
	log.mu.Lock()
	queue := log.queue
	log.mu.Unlock()
	if queue == nil {
		return
	}
	goesNext := false
	for _, e := range handed {
		at := slices.IndexFunc(queue.Messages, func(m control.QueuedMessage) bool { return string(m.ID) == e.turnID })
		switch {
		case at < 0:
			w.forgetSaid(e.id)
		case queue.Messages[at].State == "intent":
			goesNext = goesNext || !queue.Messages[at].Held
		case queue.Messages[at].State == "refused", queue.Messages[at].State == "uncertain":
			e.State, e.Why = sayFailed, "/view chat pending shows it"
			w.sayNote(e)
		default:
			e.State = saySent
			w.sayNote(e)
		}
	}
	if !goesNext {
		w.clearAnswerIf(sayWaitsNote)
	}
}

// openMessage is a message of the owner that is not settled, with its
// conversation. elsewhere is the title of one that is not open here.
type openMessage struct {
	control.QueuedMessage
	conversation, elsewhere string
}

func (m openMessage) what() string {
	switch m.State {
	case "uncertain":
		return "may not have arrived"
	case "refused":
		return "was refused"
	}
	if m.Held {
		return "is held"
	}
	return "waits"
}

// openMessages reads from the host what is not settled, first in the
// conversation that is open here, then in the project's other ones.
func (w *Workspace) openMessages(ctx context.Context) ([]openMessage, error) {
	if w.journalClient() == nil || w.runtime == nil {
		return nil, nil
	}
	current := hostedConversation(w.chatNow())
	if current == "" {
		current = loadChatBinding(w.providerRoot()).Conversation
	}
	var open []openMessage
	read := func(conversation, elsewhere string) error {
		reply, err := w.conversationOperation(ctx, conversation, "", control.ListQueue{})
		if errors.Is(err, model.ErrNotFound) {
			return nil // nothing was said in it
		}
		if err != nil {
			return err
		}
		if reply.Queue == nil {
			return nil
		}
		for _, m := range reply.Queue.Messages {
			if m.State == "intent" || m.State == "refused" || m.State == "uncertain" {
				open = append(open, openMessage{m, conversation, elsewhere})
			}
		}
		return nil
	}
	if current != "" {
		if err := read(current, ""); err != nil {
			return nil, err
		}
	}
	reply, err := w.conversationOperation(ctx, "", "", control.ListSessions{})
	if err != nil {
		return open, fmt.Errorf("the other conversations of this project cannot be read: %w", err)
	}
	if reply.Sessions == nil {
		return open, nil
	}
	for _, s := range reply.Sessions.Sessions {
		if s.Open == nil || string(s.Session) == current {
			continue // only the provider has it, so nothing waits in it here
		}
		title := chattransport.OneLine(string(s.Title), 60)
		if s.OwnName != "" {
			title = string(s.OwnName)
		}
		if title == "" {
			title = "without a title"
		}
		if err := read(string(s.Session), title); err != nil {
			return open, err
		}
	}
	return open, nil
}

// waitingLines is /view chat pending for the messages that the host keeps. What
// could not be read is said, so that an incomplete list does not look empty.
func (w *Workspace) waitingLines(ctx context.Context) []string {
	open, err := w.openMessages(ctx)
	var lines []string
	for _, m := range open {
		text := string(m.Text)
		if m.Masked && w.executionHost != nil {
			if exact, _, err := w.executionHost.ExactWaiting(w.hostOwnerContext(ctx), m.conversation, m.ID); err == nil {
				text = exact
			}
		}
		where := ""
		if m.elsewhere != "" {
			where = fmt.Sprintf(" in the conversation %q", m.elsewhere)
		}
		lines = append(lines, fmt.Sprintf("Message %s %s%s: %s", m.ID, m.what(), where, nativeChatVisibleText(text)))
	}
	if len(lines) > 0 {
		lines = append(lines, "/view chat resolve <message-ID> closes one; it is not sent again.")
	}
	if err != nil {
		lines = append(lines, "Not everything could be read: "+providerDiagnostic(err.Error(), w.GetUIState().KnownSecrets)+".")
	}
	return lines
}

// resolveWaiting is the owner's word about one of them: an uncertain message
// counts as arrived, any other is taken back. Nothing is sent again.
func (w *Workspace) resolveWaiting(ctx context.Context, id string) (found bool, err error) {
	open, err := w.openMessages(ctx)
	at := slices.IndexFunc(open, func(m openMessage) bool { return string(m.ID) == id })
	if at < 0 {
		return false, err
	}
	m := open[at]
	var op control.SessionOperation = control.RemoveQueued{Message: m.ID, Revision: m.Revision}
	if m.State == "uncertain" {
		op = control.MessageArrived{Message: m.ID}
	}
	_, err = w.settleConversation(ctx, m.conversation, op)
	return true, err
}

// holdLeftMessages keeps what waits in the conversation that the owner leaves in
// this host. It stays with that conversation, and goes out only when the owner
// lets it go on there, not by opening the conversation again.
func (w *Workspace) holdLeftMessages() {
	view := w.hostedView()
	if view == nil {
		return
	}
	ctx, cancel := context.WithTimeout(w.workers.context(), clientChatDrawn)
	defer cancel()
	if err := view.Conversation().Queue().Hold(ctx); err != nil {
		w.RecordActivity("The messages that wait in the conversation you left could not be held: " + providerDiagnostic(err.Error(), nil) + ".")
	}
}

// leftWaiting says what still waits in a conversation that is not the open one
// any more, "" for nothing.
func (w *Workspace) leftWaiting(ctx context.Context, conversation string) string {
	if conversation == "" || w.journalClient() == nil || w.runtime == nil || loadChatBinding(w.providerRoot()).Conversation == conversation {
		return ""
	}
	for _, e := range w.handedSaid() {
		w.forgetSaid(e.id) // it belongs to the other conversation
	}
	reply, err := w.conversationOperation(ctx, conversation, "", control.ListQueue{})
	if err != nil || reply.Queue == nil {
		return ""
	}
	n := 0
	for _, m := range reply.Queue.Messages {
		// An uncertain one is the message whose answer ended with the switch.
		if !m.FromMarshal && (m.State == "intent" || m.State == "refused") {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	told := fmt.Sprintf("%d %s you wrote %s in the conversation you left and %s not sent. /view chat pending shows %s.",
		n, pickWord(n, "message", "messages"), pickWord(n, "stays", "stay"), pickWord(n, "was", "were"), pickWord(n, "it", "them"))
	w.RecordActivity(told)
	return told
}

// withLeftWaiting puts that before the answer of the command that changed the
// conversation: a one-line place cuts the end.
func (w *Workspace) withLeftWaiting(ctx context.Context, answer, before string) string {
	return strings.TrimSpace(w.leftWaiting(ctx, before) + " " + answer)
}

// leftoverWait gives a message that another window is sending now the time to
// leave.
const leftoverWait = 15 * time.Second

// noteLeftoverMessages tells about messages that an earlier window saved and
// could not hand over before it ended.
func (w *Workspace) noteLeftoverMessages(ctx context.Context) {
	root := w.providerRoot()
	before, err := pendingPasteIntents(root)
	if err != nil || len(before) == 0 {
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(leftoverWait):
	}
	now, err := pendingPasteIntents(root)
	if err != nil {
		return
	}
	n := 0
	for _, turn := range now {
		if slices.ContainsFunc(before, func(old chattransport.Turn) bool { return old.ID == turn.ID }) {
			n++
		}
	}
	if n == 0 {
		return
	}
	told := fmt.Sprintf("%d earlier %s of yours %s not confirmed as sent. /view chat pending shows %s.",
		n, pickWord(n, "message", "messages"), pickWord(n, "is", "are"), pickWord(n, "it", "them"))
	w.RecordActivity(told)
	w.memoryAnswer(told, false)
}

// unsentText reports a message that the owner typed and did not send: in the
// chat's own input, in the line of the Board, or put aside while the Console's
// keys act. A command is no message.
func (w *Workspace) unsentText() bool {
	w.chat.mu.Lock()
	texts := []string{w.chat.view.Text()}
	w.chat.mu.Unlock()
	if w.composer != nil {
		texts = append(texts, w.composer.Text())
	}
	if w.palette != nil && w.palette.consoleStatus != nil && w.palette.consoleStatus.focus != nil {
		texts = append(texts, w.palette.consoleStatus.focus.text)
	}
	return slices.ContainsFunc(texts, func(text string) bool {
		text = strings.TrimSpace(text)
		return text != "" && (!strings.HasPrefix(text, "/") || slashText(text))
	})
}
