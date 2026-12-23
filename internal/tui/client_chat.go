package tui

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
	"github.com/google/uuid"
)

// clientChat is an attached terminal's view of the conversation in the running
// host. It reads the host's journal and sends the owner's messages there. It
// never starts a provider and never ends the conversation.
type clientChat struct {
	client       control.Client
	sessions     control.SessionClient
	project      string
	conversation string
	generation   atomic.Uint64
	provider     string
	ctx          context.Context
	cancel       context.CancelFunc
	src          chan chattransport.Event
	poke         chan struct{}

	mu    sync.Mutex
	turns map[string]chattransport.Turn
}

const (
	clientChatRetry = 3
	clientChatPause = 250 * time.Millisecond
	clientChatDrawn = 5 * time.Second
)

func newClientChat(client control.Client, sessions control.SessionClient, project, conversation, provider string) *clientChat {
	c := &clientChat{client: client, sessions: sessions, project: project, conversation: conversation, provider: provider,
		src: make(chan chattransport.Event), poke: make(chan struct{}, 1), turns: map[string]chattransport.Turn{}}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	return c
}

func (c *clientChat) ConversationID() string { return c.conversation }

// SessionID is empty: the provider's session is the host's business.
func (c *clientChat) SessionID() string { return "" }

func (c *clientChat) Start(context.Context, chattransport.Session) error { return errAttachedChat }
func (c *clientChat) Resume(context.Context, string) error               { return errAttachedChat }

// Permissions is empty: a request is answered through the host's own list.
func (c *clientChat) Permissions() <-chan chattransport.PermissionAsk { return nil }

func (c *clientChat) Decide(context.Context, chattransport.PermissionAsk, chattransport.Decision) error {
	return chattransport.Refuse(errors.New("this window cannot answer the request; answer it in the window of the Marshal host or in the Web Board"))
}

// Close ends the view only.
func (c *clientChat) Close() error {
	c.cancel()
	return nil
}

func (c *clientChat) turn(id string) (chattransport.Turn, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.turns[id]
	return t, ok
}

func (c *clientChat) Events() <-chan chattransport.Event { return c.src }

// changed makes the view read what is new.
func (c *clientChat) changed() {
	select {
	case c.poke <- struct{}{}:
	default:
	}
}

// Send gives the owner's message to the host. A lost answer is asked for again
// with the same command, which the host carries out once.
func (c *clientChat) Send(ctx context.Context, turn chattransport.Turn) error {
	if !turn.Owner {
		return chattransport.Refuse(errors.New("only the Marshal host sends Marshal's own notices"))
	}
	command := control.Command{RequestID: turn.ID, IdempotencyKey: turn.ID, ProjectID: c.project, TargetID: c.conversation,
		Operation: control.ChatSend{Session: c.conversation, TurnID: turn.ID, Text: turn.Text}}
	var err error
	for try := range clientChatRetry {
		if try > 0 {
			select {
			case <-ctx.Done():
				return err
			case <-time.After(clientChatPause):
			}
		}
		var receipt control.Receipt
		if receipt, err = c.client.Submit(ctx, command); err == nil {
			if receipt.State == control.Failed {
				return errors.New("the Marshal did not take this message; look at the conversation before you send it again")
			}
			return nil
		}
		for _, refused := range []error{model.ErrInvalid, model.ErrConflict, model.ErrNotFound, model.ErrUnavailable, authz.ErrDenied} {
			if errors.Is(err, refused) {
				return chattransport.Refuse(err)
			}
		}
	}
	return err
}

// sendFromClient sends a message this window has already drawn.
func (w *Workspace) sendFromClient(ctx context.Context, c *clientChat, turn chattransport.Turn) error {
	if turn.ID == "" {
		turn.ID = chattransport.NewTurn("").ID
	}
	w.chat.mu.Lock()
	if w.chat.sent == nil {
		w.chat.sent = map[string]hostedTurn{}
	}
	w.chat.sent[turn.ID] = hostedTurn{}
	w.nameSentLocked(turn.ID, turn.Text)
	w.chat.mu.Unlock()
	err := c.Send(ctx, turn)
	if errors.Is(err, chattransport.ErrRefused) {
		w.chat.mu.Lock()
		delete(w.chat.sent, turn.ID)
		w.chat.mu.Unlock()
	}
	return err
}

// read shows the journal from the start and then what is added. It returns when
// the view is closed or when the conversation cannot be followed any more; then
// the caller opens a new view.
func (c *clientChat) read(ctx context.Context) error {
	defer close(c.src)
	stop := context.AfterFunc(ctx, c.cancel)
	defer stop()
	var cursor control.JournalCursor
	failed := 0
	for {
		reply, err := c.sessions.SessionOperation(c.ctx, control.SessionCommand{ProjectID: c.project, Session: c.conversation, Operation: control.ReadJournal{After: cursor}})
		switch {
		case c.ctx.Err() != nil:
			return c.ctx.Err()
		case err != nil || reply.Journal == nil:
			if failed++; failed > clientChatRetry {
				return errors.Join(errors.New("the conversation cannot be read"), err)
			}
			if !c.pause(clientChatPause) {
				return c.ctx.Err()
			}
			continue
		}
		failed = 0
		page := reply.Journal
		c.generation.Store(page.Generation)
		if page.Reset != "" && cursor != (control.JournalCursor{}) {
			return errChatReset
		}
		for _, r := range page.Records {
			for _, e := range c.events(r) {
				select {
				case c.src <- e:
				case <-c.ctx.Done():
					return c.ctx.Err()
				}
			}
		}
		more := page.Next.Seq < page.Head && page.Next != cursor
		cursor = page.Next
		if more {
			continue
		}
		select {
		case <-c.poke:
		case <-c.ctx.Done():
			return c.ctx.Err()
		}
	}
}

func (c *clientChat) pause(d time.Duration) bool {
	select {
	case <-time.After(d):
		return true
	case <-c.ctx.Done():
		return false
	}
}

// chatNote is a line of Marshal's own in the drawn chat, not of the provider.
const chatNote chattransport.EventKind = "marshal_note"

// events is one record of the journal as the drawn chat knows it, with the time
// at which it was written.
func (c *clientChat) events(r control.JournalRecord) []chattransport.Event {
	events := c.drawn(r)
	for i := range events {
		events[i].At = r.At
	}
	return events
}

func (c *clientChat) drawn(r control.JournalRecord) []chattransport.Event {
	if r.Own {
		return nil // no turn of the agent; the answer was a note here
	}
	id, text := string(r.Turn), string(r.Text)
	switch r.State {
	case "running":
		turn := chattransport.Turn{ID: id, Text: text, Owner: !r.FromMarshal && nativeChatVisibleText(text) == text}
		c.mu.Lock()
		c.turns[id] = turn
		c.mu.Unlock()
		return []chattransport.Event{{Kind: app.HostTurnBegan, TurnID: id, Text: text}}
	case "refused", "interrupted":
		cut := vm.CutOffLine(r.CutBy)
		if r.FromMarshal {
			cut = vm.CutOffWords(r.CutBy) // there is no message to send again
		}
		if cut != "" {
			return []chattransport.Event{{Kind: chattransport.EventResult, TurnID: id}, {Kind: chatNote, TurnID: id, Text: cut}}
		}
		return []chattransport.Event{{Kind: chattransport.EventResult, TurnID: id}}
	}
	e := chattransport.Event{Kind: chattransport.EventKind(r.Kind), TurnID: id, MessageID: string(r.Message), ToolID: string(r.Call), ToolName: r.Tool, Text: text, IsError: r.Failed}
	if r.Note != "" && e.Kind != chattransport.EventToolUse {
		note := chattransport.Event{Kind: chatNote, TurnID: id, Text: string(r.Detail)}
		switch r.Note {
		case control.NoteAdded, control.NoteHelper:
			note.Note = r.Note // stands below its turn; see chat.Entry.Kept
		}
		return []chattransport.Event{note}
	}
	switch e.Kind {
	case chattransport.EventText, chattransport.EventTextDelta:
		if r.ParentCall != "" {
			return nil
		}
	case chattransport.EventToolUse:
		e.ToolInput, e.Text = text, ""
	case chattransport.EventToolResult, chattransport.EventResult, chattransport.EventError, chattransport.EventExit:
	case chattransport.EventHandOver:
		e.Kind = chatNote
	default:
		return nil
	}
	if e.Text == "" {
		e.Text = unsaidEnding(e)
	}
	return []chattransport.Event{e}
}

// unsaidEnding says what happened when the journal has no words for it: it keeps
// none of an ended process or of a provider's error.
func unsaidEnding(e chattransport.Event) string {
	switch {
	case e.Kind == chattransport.EventExit:
		return "The provider process ended"
	case e.Kind == chattransport.EventError, e.Kind == chattransport.EventResult && e.IsError:
		return "The provider reported an error"
	}
	return ""
}

var (
	errAttachedChat = &chatRefusal{"this window is attached to a running Marshal host, which runs the Marshal; its conversation appears here when it is open"}
	errNoChatHost   = &chatRefusal{"the Marshal runs in the Marshal host, and this window has none; start `marshal serve` in this folder, then open this window again"}
	errChatReset    = errors.New("the conversation was started over in the host")
)

// attachedWindow reports a window whose Marshal runs in another process.
func (w *Workspace) attachedWindow() bool { return w.executionHost == nil && w.executionClient != nil }

// followHostedChat draws the conversation that the host has open, and goes on to
// the next one when the host does.
func (w *Workspace) followHostedChat(client control.Client) {
	sessions, ok := client.(control.SessionClient)
	if !ok || w.runtime == nil {
		return
	}
	w.startBackground(w.workers.context(), w.noteLeftoverMessages)
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		var view *clientChat
		var ended chan error
		last, lastMode := "", "" // the conversation drawn before, and its work mode
		leave := func() {
			if view == nil {
				return
			}
			_ = view.Close()
			<-ended
			if w.drawsChat(view) {
				w.endNativeChat(false, "", true)
			}
			view, ended = nil, nil
		}
		defer leave()
		cursor := control.Cursor{}
		for ctx.Err() == nil {
			sub, err := client.Subscribe(ctx, cursor)
			if err != nil {
				select {
				case <-ctx.Done():
				case <-time.After(clientChatPause):
				}
				continue
			}
			// After the subscription, so that nothing falls between the two.
			look := func() {
				binding := loadChatBinding(w.providerRoot())
				switch {
				case binding.Conversation == "":
					return
				case view != nil && view.conversation == binding.Conversation:
					view.changed()
					return
				}
				leave()
				// A host that cannot show a conversation yet leaves the window as it is.
				if _, err := sessions.SessionOperation(ctx, control.SessionCommand{ProjectID: w.runtime.ProjectIdentity(), Session: binding.Conversation, Operation: control.ReadJournal{Limit: 1}}); err != nil {
					return
				}
				view = newClientChat(client, sessions, w.runtime.ProjectIdentity(), binding.Conversation, binding.Provider)
				ended = make(chan error, 1)
				w.chat.mu.Lock()
				chosen := w.say.switching > 0 // the command of this window tells it
				w.chat.mu.Unlock()
				mode, note := w.chosenWorkMode(ctx), w.earlierChatNote(binding.Conversation)
				if note == "" && last != "" && lastMode != "" && mode != "" && mode != lastMode && !chosen {
					note = "Changing the work mode began a new conversation. The earlier one is kept: type /sessions to open it."
				}
				lastMode = mode
				w.attachNativeChat(view, "", nil, nil, nil, nil, note, false, binding.Provider)
				go func(view *clientChat, ended chan<- error) { ended <- view.read(ctx); close(ended) }(view, ended)
				before := last
				last = binding.Conversation
				if !chosen {
					if told := w.leftWaiting(ctx, before); told != "" {
						w.memoryAnswer(told, false)
					}
				}
			}
			look()
			for open := true; open; {
				select {
				case e, ok := <-sub.Events():
					if !ok {
						open = false
						break
					}
					cursor = e.Cursor
					if e.Kind != control.ObservationPublished {
						look()
					}
				case <-ended:
					leave()
					if ctx.Err() == nil {
						select {
						case <-time.After(clientChatPause):
						case <-ctx.Done():
						}
						look()
					}
				}
			}
			sub.Close()
		}
	})
}

// openHostChat asks the host to open the Marshal's conversation, and returns when
// this window draws it. The host starts the provider, never this window.
func (w *Workspace) openHostChat(ctx context.Context, fresh bool) (string, error) {
	sessions, ok := w.executionClient.(control.SessionClient)
	if !ok || w.runtime == nil {
		return "", errAttachedChat
	}
	opened := "The Marshal's conversation is open. " + w.chatOpenHint()
	if !fresh && w.nativeChatActive() {
		return opened, nil
	}
	command := control.SessionCommand{RequestID: uuid.NewString(), ProjectID: w.runtime.ProjectIdentity(), Operation: control.NewSession{Last: !fresh}}
	if saved := loadChatBinding(w.providerRoot()).Conversation; saved != "" && !fresh {
		command.Session, command.Operation = saved, control.ResumeSession{}
	}
	reply, err := sessions.SessionOperation(ctx, command)
	if err != nil {
		return "", &chatRefusal{chattransport.OneLine(RedactContent(err.Error(), nil), 300)}
	}
	if reply.Session == nil {
		// Asked with the same request before, and still under way.
		return "", errAttachedChat
	}
	if err := w.waitForConversation(ctx, string(reply.Session.Session)); err != nil {
		return "", err
	}
	if command.Session == "" && w.earlierChatNote(string(reply.Session.Session)) == "" {
		w.chatNote(chat.Note, "Session opened.") // as in the host's own window
	}
	return opened, nil
}

// waitForConversation returns when this window draws a conversation that the
// host has opened.
func (w *Workspace) waitForConversation(ctx context.Context, id string) error {
	drawn, cancel := context.WithTimeout(ctx, clientChatDrawn)
	defer cancel()
	for !w.drawsConversation(id) {
		select {
		case <-drawn.Done():
			return &chatRefusal{"the Marshal host opened the conversation, but this window cannot show it yet"}
		case <-time.After(clientChatPause / 10):
		}
	}
	return nil
}

func (w *Workspace) drawsConversation(id string) bool {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	view, ok := w.chat.tr.(*clientChat)
	return ok && view.conversation == id
}
