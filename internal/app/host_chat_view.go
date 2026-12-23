package app

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

// HostTurnBegan is an event of a HostChat only: the host has handed a message to
// the provider. TurnID and Text are the message's; HostChat.Turn has the rest.
// Every other event of the turn comes after it.
const HostTurnBegan chattransport.EventKind = "turn_began"

// HostChatObserver is told what a drawn chat has to know beside the events. The
// functions must not block; a nil one is not called.
type HostChatObserver struct {
	// Surface is where the owner answers: "terminal" or "web".
	Surface string
	// TurnBegins is called before the provider gets a message as a new turn, on
	// whatever surface it was written, so that nothing the turn does can come
	// before it. undo is called when the provider did not take the message. It
	// goes on after Close, until the conversation ends.
	TurnBegins func(chattransport.Turn) (undo func())
	// AskClosed is a permission request that no longer waits: it was answered,
	// here or on another surface, or the provider took it back.
	AskClosed func(chattransport.PermissionAsk)
	// Allowed is a request that the owner allowed on any surface, told before the
	// provider gets the answer. over is called when the call has ended. Like
	// TurnBegins it goes on after Close.
	Allowed func(chattransport.PermissionAsk) (over func())
	// Unsent is a message the provider refused, or one of which nobody knows
	// whether it arrived. Each state is told once.
	Unsent func(hostlog.QueuedMessage)
	// Trouble is what went wrong last in the conversation, already masked.
	Trouble func(string)
}

// HostChat is one surface's view of a conversation of this host, in the form in
// which a chat is drawn. Any number of views can look at one conversation. Close
// ends only the view: the provider, its turn and the waiting messages go on, and
// Send and Decide still work.
//
// A message is saved by the host and sent when the ones before it are done, so
// Send can be called while the agent works.
type HostChat struct {
	session *HostSession
	ctx     context.Context
	cancel  context.CancelFunc

	events     chan chattransport.Event
	perms      chan chattransport.PermissionAsk
	startLive  sync.Once
	startPerms sync.Once
	poke       chan struct{} // a turn was handed over
	since      uint64        // the last turn that was over when the view was made

	mu       sync.Mutex
	observer HostChatObserver
}

// hostChatTurns knows the messages that were handed to the provider, with their
// author.
type hostChatTurns struct {
	mu     sync.Mutex
	seq    uint64
	recent []hostChatTurn
	views  map[*HostChat]struct{}
	// allowed are the tool calls under way that the owner allowed.
	allowed []allowedCall
}

type hostChatTurn struct {
	chattransport.Turn
	seq uint64
}

// hostChatRecent is how many turns a slow view can lag behind.
const hostChatRecent = 256

func newHostChatTurns() *hostChatTurns { return &hostChatTurns{views: map[*HostChat]struct{}{}} }

func (t *hostChatTurns) begin(turn chattransport.Turn) (undo func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.seq++
	t.recent = append(t.recent, hostChatTurn{turn, t.seq})
	if len(t.recent) > hostChatRecent {
		t.recent = append([]hostChatTurn(nil), t.recent[1:]...)
	}
	var undos []func()
	for v := range t.views {
		if begins := v.observed().TurnBegins; begins != nil {
			if undo := begins(turn); undo != nil {
				undos = append(undos, undo)
			}
		}
		select {
		case v.poke <- struct{}{}:
		default:
		}
	}
	return func() {
		for _, undo := range undos {
			undo()
		}
	}
}

// find returns the newest handover of the message.
func (t *hostChatTurns) find(id string) (hostChatTurn, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := len(t.recent) - 1; i >= 0; i-- {
		if id != "" && t.recent[i].ID == id {
			return t.recent[i], true
		}
	}
	return hostChatTurn{}, false
}

// newest is the ID of the turn that was handed over last, or empty.
func (t *hostChatTurns) newest() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.recent) == 0 {
		return ""
	}
	return t.recent[len(t.recent)-1].ID
}

func newHostChat(session *HostSession) *HostChat {
	v := &HostChat{session: session, poke: make(chan struct{}, 1),
		events: make(chan chattransport.Event, 64), perms: make(chan chattransport.PermissionAsk, 16)}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	session.turns.mu.Lock()
	defer session.turns.mu.Unlock()
	v.since = session.turns.seq
	if n := len(session.turns.recent); n > 0 && session.turns.recent[n-1].ID == string(session.State().Turn) {
		v.since--
	}
	return v
}

// Observe sets the observer. If a turn runs now, TurnBegins is told at once.
func (v *HostChat) Observe(o HostChatObserver) {
	v.session.turns.mu.Lock()
	defer v.session.turns.mu.Unlock()
	v.mu.Lock()
	v.observer = o
	v.mu.Unlock()
	v.session.turns.views[v] = struct{}{}
	if o.TurnBegins == nil {
		return
	}
	running := string(v.session.State().Turn)
	for i := len(v.session.turns.recent) - 1; i >= 0 && running != ""; i-- {
		if v.session.turns.recent[i].ID == running {
			o.TurnBegins(v.session.turns.recent[i].Turn)
			return
		}
	}
}

func (v *HostChat) observed() HostChatObserver {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.observer
}

// ConversationID is the host's own ID of the conversation. It stays the same when
// the provider starts a new session or process.
func (v *HostChat) ConversationID() string { return v.session.ID() }

// SessionID is the provider's ID, or empty until the provider has said it.
func (v *HostChat) SessionID() string { return v.session.State().Conversation.ProviderSession }

// Conversation is the host's side: the waiting messages, Stop and the facts.
func (v *HostChat) Conversation() *HostSession { return v.session }

// Turn returns a message that was handed to the provider lately.
func (v *HostChat) Turn(id string) (chattransport.Turn, bool) {
	turn, ok := v.session.turns.find(id)
	return turn.Turn, ok
}

// Announce makes attached terminals look at the conversation again, after what
// they read about it elsewhere was saved.
func (v *HostChat) Announce() { v.session.publish() }

// InFlight reports that the agent works on a message.
func (v *HostChat) InFlight() bool { return v.session.busy() }

// Close ends this view. The conversation goes on.
func (v *HostChat) Close() error { v.cancel(); return nil }

// Start and Resume belong to the host.
func (v *HostChat) Start(context.Context, chattransport.Session) error {
	return errors.New("the Marshal host starts the provider")
}

func (v *HostChat) Resume(context.Context, string) error {
	return errors.New("the Marshal host starts the provider")
}

// Send hands a message to the host, which saves it. An error that matches
// chattransport.ErrRefused means that nothing was saved or sent. What happens to
// the message later is told to HostChatObserver.
func (v *HostChat) Send(ctx context.Context, turn chattransport.Turn) error {
	saved, err := v.session.Send(ctx, HostMessage{ID: turn.ID, Text: turn.Text, Notice: !turn.Owner})
	if err != nil {
		return chattransport.Refuse(hostSessionError(err))
	}
	switch saved.State {
	case hostlog.MessageRefused, hostlog.MessageWithdrawn:
		return chattransport.Refuse(fmt.Errorf("this message was already %s", saved.State))
	case hostlog.MessageUncertain, hostlog.MessageInterrupted:
		return errors.New("it is not known whether this message arrived")
	}
	return nil
}

// Decide gives the owner's answer to a request of Permissions. ctx carries the
// owner's identity. The first answer counts, on whatever surface it is given.
func (v *HostChat) Decide(ctx context.Context, ask chattransport.PermissionAsk, d chattransport.Decision) error {
	for _, waits := range v.session.Asks() {
		if waits.Seen.Ask.ID == ask.ID {
			return v.session.Decide(ctx, HostAnswer{ID: waits.Decision.ID, Allow: d.Allow, Message: d.Message, Surface: v.observed().Surface})
		}
	}
	return chattransport.Refuse(fmt.Errorf("the Marshal no longer waits for this permission: %w", chattransport.ErrNotPending))
}

// Events is the live output from the first call on. A turn that ran or began
// after the view was made and is over by then is still told, with its begin and
// its end. It closes with the view or the conversation. It has one reader.
func (v *HostChat) Events() <-chan chattransport.Event {
	v.startLive.Do(func() {
		// Read before the steps are followed: a turn that begins in between comes
		// with them, after the last words of the one before it.
		newest := v.session.turns.newest()
		live := v.session.Follow(v.ctx)
		go v.follow(live, v.changes(), newest)
	})
	return v.events
}

// Permissions are the requests that wait for the owner, those of now first.
func (v *HostChat) Permissions() <-chan chattransport.PermissionAsk {
	v.startPerms.Do(func() { go v.followAsks(v.changes()) })
	return v.perms
}

// changes gets a value after the conversation changed, and one at the start.
func (v *HostChat) changes() <-chan struct{} {
	changed := make(chan struct{}, 1)
	hub, id := v.session.sessions.host.hub, v.session.ID()
	tell := func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	}
	go func() {
		for v.ctx.Err() == nil {
			sub, err := hub.Subscribe(v.ctx, hub.Cursor())
			if err != nil {
				return // the host has ended
			}
			tell()
			for e := range sub.Events() {
				if e.TargetID == id || e.Kind == control.ResyncRequired {
					tell()
				}
			}
			sub.Close()
		}
	}()
	return changed
}

func (v *HostChat) emit(e chattransport.Event) bool {
	select {
	case v.events <- e:
		return true
	case <-v.ctx.Done():
		return false
	}
}

func (v *HostChat) follow(live <-chan HostLive, changed <-chan struct{}, newest string) {
	defer close(v.events)
	begun := v.since // the newest turn shown
	running := ""    // the turn shown as running
	begin := func(id string) bool {
		turn, ok := v.session.turns.find(id)
		if !ok || turn.seq <= begun {
			return true
		}
		ended := running == "" || v.emit(chattransport.Event{Kind: chattransport.EventResult, TurnID: running})
		begun, running = turn.seq, turn.ID
		return ended && v.emit(chattransport.Event{Kind: HostTurnBegan, TurnID: turn.ID, Text: turn.Text})
	}
	// settle shows a turn whose begin or end was not among the live steps: this
	// view came later, was too slow, or the provider never took the message.
	settle := func() bool {
		now := string(v.session.State().Turn)
		if len(live) > 0 {
			return true // what is still unread may say it
		}
		if now != "" {
			return begin(now)
		}
		if running == "" {
			return true
		}
		ended := running
		running = ""
		return v.emit(chattransport.Event{Kind: chattransport.EventResult, TurnID: ended})
	}
	// The provider may have named its session before this view looked.
	if state := v.session.State(); state.Running && state.Conversation.ProviderSession != "" &&
		!v.emit(chattransport.Event{Kind: chattransport.EventSession, SessionID: state.Conversation.ProviderSession, Model: state.Facts.Model.Current}) {
		return
	}
	// A turn that this view came too late for, also when it is over: settle
	// tells its end.
	if !begin(newest) {
		return
	}
	told, trouble, shortened := map[string]hostlog.MessageState{}, "", ""
	for {
		select {
		case <-v.ctx.Done():
			return
		case seen, ok := <-live:
			if !ok {
				return
			}
			if e, ok := chatEvent(seen.Observation); ok {
				if !begin(e.TurnID) {
					return
				}
				if (e.Kind == chattransport.EventResult || e.Kind == chattransport.EventExit) && (e.TurnID == "" || e.TurnID == running) {
					running = ""
				}
				if !v.emit(e) {
					return
				}
			}
			if seen.Skipped > 0 {
				// Once for a turn: a slow view loses steps again and again.
				if turn, lost := string(v.session.State().Turn), seen.SkippedSteps > 0; lost && (turn == "" || turn != shortened) {
					shortened = turn
					if !v.emit(chattransport.Event{Kind: chattransport.EventError, TurnID: turn, EventRecord: chattransport.EventRecord{Note: "skipped"},
						Text: "Some steps of this answer are not shown here, because this window could not keep up. The Console shows them."}) {
						return
					}
				}
				if !settle() {
					return
				}
			}
		case <-v.poke:
			if !settle() {
				return
			}
		case <-changed:
			if !settle() {
				return
			}
			trouble = v.report(told, trouble)
		}
	}
}

// chatEvent keeps the steps that a drawn chat knows. What a helper of the agent
// writes is not a reply to the owner.
func chatEvent(seen chattransport.Observation) (chattransport.Event, bool) {
	if seen.Event == nil {
		return chattransport.Event{}, false
	}
	e := *seen.Event
	switch e.Kind {
	case chattransport.EventText, chattransport.EventTextDelta:
		if seen.Parent != "" {
			return e, false
		}
	case chattransport.EventSession, chattransport.EventToolUse, chattransport.EventToolResult,
		chattransport.EventResult, chattransport.EventError, chattransport.EventExit:
	default:
		return e, false
	}
	if e.TurnID == "" {
		e.TurnID = string(seen.Turn)
	}
	if e.ToolID == "" {
		e.ToolID = seen.Call
	}
	return e, true
}

// report tells what did not reach the provider. The queue is read only between
// turns: while one runs, nothing in it can have failed.
func (v *HostChat) report(told map[string]hostlog.MessageState, trouble string) string {
	state, o := v.session.State(), v.observed()
	if state.Turn != "" {
		return trouble
	}
	if o.Unsent != nil {
		open, err := v.session.Queue().Open(v.ctx)
		if err != nil {
			return trouble
		}
		for _, m := range open {
			if (m.State == hostlog.MessageRefused || m.State == hostlog.MessageUncertain) && told[m.ID] != m.State {
				o.Unsent(m)
			}
			told[m.ID] = m.State
		}
	}
	if state.Trouble != "" && state.Trouble != trouble && o.Trouble != nil {
		o.Trouble(state.Trouble)
	}
	return state.Trouble
}

func (v *HostChat) followAsks(changed <-chan struct{}) {
	shown := map[string]chattransport.PermissionAsk{}
	for {
		select {
		case <-v.ctx.Done():
			return
		case <-changed:
		}
		waits := map[string]bool{}
		for _, ask := range v.session.Asks() {
			if ask.onCard {
				continue
			}
			id := ask.Decision.ID
			waits[id] = true
			if _, old := shown[id]; old {
				continue
			}
			shown[id] = *ask.Seen.Ask
			select {
			case v.perms <- *ask.Seen.Ask:
			case <-v.ctx.Done():
				return
			}
		}
		for id, ask := range shown {
			if waits[id] {
				continue
			}
			delete(shown, id)
			if closed := v.observed().AskClosed; closed != nil {
				closed(ask)
			}
		}
	}
}
