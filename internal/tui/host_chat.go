package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// The Marshal's conversation belongs to the Marshal host. A workspace draws a
// view of it: a hostChatView in the host's own process, a clientChat in a terminal
// that is attached to the host. Closing a view never ends the conversation.

// hostChatView is this workspace's view of the conversation in its own host. Its
// Close ends the view only.
type hostChatView struct{ *app.HostChat }

func newHostChatView(view *app.HostChat) *hostChatView { return &hostChatView{view} }

// hostedTurn is a message this window gave to the host. What its words allow is
// bound when the owner sends them, and counts from the moment the provider gets
// the message.
type hostedTurn struct {
	dropTarget   string
	mergeTargets []app.MarshalChatMergeTarget
}

// observeHostedChat connects the drawn chat with the conversation. It runs
// before the view's events are read.
func (w *Workspace) observeHostedChat(h *hostChatView) {
	surface := "terminal"
	if w.terminal == nil {
		surface = "web"
	}
	h.Observe(app.HostChatObserver{
		Surface:    surface,
		TurnBegins: func(turn chattransport.Turn) func() { return w.hostedTurnBegins(h, turn) },
		AskClosed:  func(ask chattransport.PermissionAsk) { w.closeHostedAsk(h, ask) },
		Unsent:     func(m hostlog.QueuedMessage) { w.hostedUnsent(h, m) },
		Trouble:    func(text string) { w.hostedTrouble(h, text) },
	})
}

func (w *Workspace) drawsChat(tr chattransport.Transport) bool {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	return w.chat.tr == tr
}

// hostedTurnBegins notes whose words started the turn, at the moment the host
// hands the message to the provider. A message that only waits allows nothing,
// and a notice that starts while an older order of the owner is done takes that
// order's authority away.
func (w *Workspace) hostedTurnBegins(h *hostChatView, turn chattransport.Turn) (undo func()) {
	w.chat.mu.Lock()
	current := w.chat.tr == h
	bound, mine := w.chat.sent[turn.ID]
	w.chat.mu.Unlock()
	if !current {
		return nil
	}
	if mine {
		w.setChatTurn(turn.ID, turn.Owner, true, bound.dropTarget, bound.mergeTargets)
	} else {
		w.noteNativeTurn(turn.ID, turn.Owner, turn.Text)
	}
	return func() {
		// The provider did not take it, or nobody knows. No turn may act for the
		// owner then, also not in the name of the one before.
		w.chat.mu.Lock()
		if w.chat.turnID == turn.ID {
			w.chat.turnID, w.chat.turnOwner, w.chat.turnDropTarget, w.chat.turnMergeTargets = "", false, "", nil
			w.chat.turnRunning = false
		}
		w.chat.mu.Unlock()
	}
}

// sendHostedTurn gives a message to the host. It goes to the provider when the
// messages before it are done.
func (w *Workspace) sendHostedTurn(ctx context.Context, h *hostChatView, turn chattransport.Turn) error {
	if turn.ID == "" {
		turn.ID = chattransport.NewTurn("").ID
	}
	bound := hostedTurn{}
	if turn.Owner {
		bound.dropTarget, bound.mergeTargets = w.chatTurnTargets(turn.Text)
	}
	w.chat.mu.Lock()
	if w.chat.tr != h {
		w.chat.mu.Unlock()
		return chattransport.Refuse(errChatClosed)
	}
	_, repeated := w.chat.sent[turn.ID]
	if !repeated {
		if w.chat.sent == nil {
			w.chat.sent = map[string]hostedTurn{}
		}
		w.chat.sent[turn.ID] = bound
	}
	w.chat.mu.Unlock()
	err := h.Send(ctx, turn)
	if err != nil && !repeated {
		w.chat.mu.Lock()
		delete(w.chat.sent, turn.ID)
		w.chat.mu.Unlock()
	}
	return err
}

// decideHostedAsk gives the owner's recorded answer to the host.
func (w *Workspace) decideHostedAsk(ctx context.Context, h *hostChatView, ask chattransport.PermissionAsk, d chattransport.Decision) error {
	if w.runtime == nil {
		return errNoRuntime
	}
	local, err := w.runtime.OpenLocalControl(ctx)
	if err != nil {
		return err
	}
	return h.Decide(local.Context(ctx), ask, d)
}

// closeHostedAsk removes the card of a request that was answered on another
// surface or that the provider no longer waits for.
func (w *Workspace) closeHostedAsk(h *hostChatView, ask chattransport.PermissionAsk) {
	w.chat.mu.Lock()
	key := ""
	if w.chat.tr == h {
		for k, open := range w.chat.asks {
			if open.ID == ask.ID {
				key = k
				delete(w.chat.asks, k)
				break
			}
		}
	}
	w.chat.mu.Unlock()
	if key == "" {
		return
	}
	w.permissions.mu.Lock()
	w.permissions.inbox = slices.DeleteFunc(w.permissions.inbox, func(r permission.Request) bool { return r.Key() == key })
	delete(w.permissions.outstanding, key)
	w.permissions.mu.Unlock()
	if w.executionHost != nil {
		withdrawChatAsk(sharedChatAsk{w.executionHost, key})
	}
	w.requestRepaint()
}

// hostedUnsent tells the owner about a message that did not reach the Marshal,
// or may not have.
func (w *Workspace) hostedUnsent(h *hostChatView, m hostlog.QueuedMessage) {
	if !w.drawsChat(h) {
		return
	}
	text := chattransport.OneLine(nativeChatVisibleText(string(m.Text)), 120)
	if m.Notice {
		w.RecordActivity(fmt.Sprintf("Marshal's notice %q may not have reached the Marshal chat (%s).", text, m.State))
		return
	}
	note := fmt.Sprintf("The Marshal did not take your message %q. /view chat pending shows it; /view chat resolve %s removes it.", text, m.ID)
	if m.State == hostlog.MessageUncertain {
		note = fmt.Sprintf("It is not known whether your message %q reached the Marshal. It was not sent again, and later messages wait. Check the conversation, then type /view chat resolve %s to go on.", text, m.ID)
	}
	w.chatNote(chat.Error, note)
}

func (w *Workspace) hostedTrouble(h *hostChatView, text string) {
	if !w.drawsChat(h) {
		return
	}
	w.chat.mu.Lock()
	if !w.chat.turnRunning {
		w.chat.view.EndTurn()
	}
	w.chat.mu.Unlock()
	w.chatNote(chat.Error, providerDiagnostic(text, w.GetUIState().KnownSecrets))
}

// showBegunTurn draws a message that starts a turn. What this window sent is on
// the screen already.
func (w *Workspace) showBegunTurnLocked(e chattransport.Event, turn chattransport.Turn, known bool, now time.Time) {
	v := &w.chat.view
	w.chat.status = "live"
	v.SetThinking(true)
	if _, mine := w.chat.sent[e.TurnID]; mine || known && !turn.Owner {
		return
	}
	visible := nativeChatVisibleText(e.Text)
	entries := v.Entries()
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].MessageID == e.TurnID {
			return // from the provider's own history
		}
		if entries[i].Role == chat.You {
			if entries[i].MessageID == "" && strings.TrimSpace(entries[i].Text) == strings.TrimSpace(visible) {
				return // an answer given on this Board
			}
			break
		}
	}
	role := chat.You
	if visible != e.Text {
		role = chat.Note
	}
	v.Append(chat.Entry{Role: role, At: now, Text: visible, MessageID: e.TurnID})
}

// hostedPending lists the messages that did not reach the Marshal, in words.
func (w *Workspace) hostedPending(ctx context.Context, h *hostChatView) ([]string, error) {
	open, err := h.Conversation().Queue().Open(ctx)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, m := range open {
		what := ""
		switch m.State {
		case hostlog.MessageUncertain:
			what = "may not have arrived"
		case hostlog.MessageRefused:
			what = "was refused"
		case hostlog.MessageIntent:
			what = "waits"
		default:
			continue
		}
		lines = append(lines, fmt.Sprintf("Message %s %s: %s", m.ID, what, nativeChatVisibleText(string(m.Text))))
	}
	return lines, nil
}

// resolveHosted is the owner's word about one of them: an uncertain message
// counts as arrived, any other is taken back. Nothing is sent again.
func (w *Workspace) resolveHosted(ctx context.Context, h *hostChatView, id string) (found bool, err error) {
	c := h.Conversation()
	open, err := c.Queue().Open(ctx)
	if err != nil {
		return false, err
	}
	for _, m := range open {
		if m.ID != id {
			continue
		}
		switch m.State {
		case hostlog.MessageUncertain:
			return true, c.Arrived(ctx, m.Message)
		case hostlog.MessageRefused, hostlog.MessageIntent:
			_, err := c.Queue().Remove(ctx, m.ID, m.Revision)
			c.Wake()
			return true, err
		}
		return true, errors.New("message is still active; wait for the turn to end, then try again")
	}
	return false, nil
}

// noteOldPendingChat shows a message that an earlier version sent and did not
// know the fate of.
func (w *Workspace) noteOldPendingChat(root string) {
	path := statepath.Path(root, "chat-outbox.json")
	if err := statepath.CheckPath(root, path); err != nil {
		return
	}
	old, err := chattransport.Persisted(nil, path)
	if err != nil {
		w.RecordActivity("Marshal chat outbox: " + err.Error())
		return
	}
	defer old.Close()
	w.notePendingNativeChat(old)
}

// continueHostedChat opens the conversation that this project's Marshal host had
// open, so that its waiting messages go on and every terminal finds it. The one of
// an earlier version is continued too, as that version did at its start.
func (w *Workspace) continueHostedChat(ctx context.Context) {
	root := w.providerRoot()
	if saved := loadChatBinding(root); saved.Conversation == "" && saved.SessionID == "" {
		return
	}
	w.startBackground(ctx, func(ctx context.Context) {
		if err := w.startHostedChat(ctx); err != nil && ctx.Err() == nil {
			w.RecordActivity("Marshal chat: " + err.Error())
			w.reportMarshalStartFailure(err)
		}
	})
}

// startHostedChat starts the Marshal's conversation in a host without a terminal.
func (w *Workspace) startHostedChat(ctx context.Context) error {
	w.chatBinding.launchMu.Lock()
	defer w.chatBinding.launchMu.Unlock()
	return w.startHostedChatLocked(ctx)
}

func (w *Workspace) startHostedChatLocked(ctx context.Context) error {
	if _, running := w.nativeChatDecisionTarget(); !running && w.nativeChatActive() {
		w.stopNativeChat()
	}
	return w.startMarshalChat(ctx, w.providerRoot())
}

type ownerOpensChatKey struct{}

// byOwner marks a chat start that the owner asked for just now. Only then is a
// conversation tried again that was not continued before.
func byOwner(ctx context.Context) context.Context {
	return context.WithValue(ctx, ownerOpensChatKey{}, true)
}

func ownerOpensChat(ctx context.Context) bool { return ctx.Value(ownerOpensChatKey{}) != nil }

// openChatForClient opens the Marshal's conversation that the owner asked for in
// any terminal: a new one, the last one, or an earlier one of the list. last asks
// for the one that was open last when the terminal knows no name for it.
func (w *Workspace) openChatForClient(ctx context.Context, conversation string, last bool) (app.HostConversation, error) {
	w.chatBinding.launchMu.Lock()
	defer w.chatBinding.launchMu.Unlock()
	root := w.providerRoot()
	if conversation != "" {
		if loadChatBinding(root).Conversation != conversation {
			return w.openEarlierChatLocked(ctx, root, conversation)
		}
	} else if view := w.hostedView(); !last && (view == nil || !view.Blank(ctx) || loadChatBinding(root).continuesEarlier()) {
		// A blank conversation is a new one already: two terminals that ask at
		// the same moment get the same.
		w.leaveSaidConversation()
		w.stopNativeChat()
		if err := forgetChatConversation(root); err != nil {
			return app.HostConversation{}, err
		}
	}
	if err := w.startHostedChatLocked(byOwner(ctx)); err != nil {
		w.reportMarshalStartFailure(err)
		return app.HostConversation{}, err
	}
	view := w.hostedView()
	if view == nil {
		return app.HostConversation{}, fmt.Errorf("%w: the conversation has ended", model.ErrUnavailable)
	}
	return view.Conversation().State().Conversation, nil
}

func (w *Workspace) hostedView() *hostChatView {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	view, _ := w.chat.tr.(*hostChatView)
	return view
}
