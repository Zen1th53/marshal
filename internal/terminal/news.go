package terminal

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// What happens in the conversations without this window: a reply that was begun
// in the Web window or in another terminal window, and a question that waits
// there. The conversation on the screen is brought up to date by itself; another
// one gets a button in the top line.

// other is a conversation in which a reply is coming.
type other struct {
	id   string
	asks bool // a question waits there
}

// followNews listens for as long as the window is open. When the news break off,
// they are asked for again.
func (w *window) followNews() {
	if w.needs.News == nil {
		return
	}
	w.stream(func(ctx context.Context) {
		for reconnect := false; ctx.Err() == nil; reconnect = true {
			news := w.needs.News(ctx)
			if news == nil {
				return
			}
			w.post(func() { // they begin with what is under way
				w.others = nil
				if reconnect {
					// A merge or a queue edit can leave the same messages in the chat.
					w.stale = true
					w.askQueue()
				}
				w.behind = true
				w.catchUp()
			})
			for n := range news {
				w.post(func() { w.hear(n) })
			}
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	})
}

func (w *window) hear(n News) {
	if n.Conversation == "" {
		return
	}
	if n.Kind == Remarked {
		// The one that is being opened may have been read before this was saved.
		if n.Conversation == w.main.conversation || w.busy && n.Conversation == w.opening {
			w.behind, w.stale = true, true
			w.catchUp()
		}
		return
	}
	if n.Kind == QueueChanged {
		if n.Conversation == w.main.conversation {
			w.askQueue()
		}
		return
	}
	if n.Kind == PermissionMoved {
		if n.Conversation == w.main.conversation {
			w.permissionChanged(n.Permission)
			if w.catching { // what is being read may be older
				w.behind, w.stale = true, true
			}
		}
		return
	}
	if n.Kind == PairChanged {
		if n.Conversation == w.main.conversation {
			w.hearPair(n)
		}
		return
	}
	if n.Kind == Settled {
		// What is being read just now may be older than this.
		if k := w.main; n.Conversation == k.conversation && (k.cut.key != 0 || w.catching || w.busy) {
			if k.cut.key != 0 {
				k.settle()
				w.moved = w.now()
			}
			w.behind, w.stale = true, true
			w.catchUp()
		}
		w.askCuts()
		return
	}
	if n.Kind < ReplyBegan || n.Kind > ReplyEnded {
		return // not known here
	}
	if n.Kind != ReplyGoesOn && slices.ContainsFunc(w.cutReplies, func(c cut) bool { return c.id == n.Conversation }) {
		w.askCuts() // it went on in another window
	}
	before := w.calls()
	at := slices.IndexFunc(w.others, func(o other) bool { return o.id == n.Conversation })
	if n.Kind == ReplyEnded {
		if at >= 0 {
			w.others = slices.Delete(w.others, at, at+1)
			if n.Conversation != w.main.conversation { // that one is counted by its turn
				w.ended.Ended++
			}
		}
	} else {
		if at < 0 {
			at = len(w.others)
			w.others = append(w.others, other{id: n.Conversation})
		}
		w.others[at].asks = n.Kind == ReplyAsks
	}
	if w.calls() != before {
		w.moved = w.now()
	}
	if n.Conversation == w.main.conversation && n.Kind != ReplyGoesOn {
		w.behind = true
		w.catchUp()
	}
}

// elsewhere is the conversation out of sight that wants a look most: one with a
// question, else one at work.
func (w *window) elsewhere() (other, bool) {
	if w.main.turn != nil && w.main.conversation == "" {
		return other{}, false // the news may be about the one that begins here
	}
	var found other
	for _, o := range w.others {
		if o.id != w.main.conversation && (found.id == "" || o.asks && !found.asks) {
			found = o
		}
	}
	return found, found.id != ""
}

func (w *window) openElsewhere() {
	o, ok := w.elsewhere()
	if !ok {
		return
	}
	if w.bound() {
		w.notice = "The reply is still coming."
		return
	}
	w.page = nil
	w.open(o.id)
}

// noteOf says in the list of conversations what goes on in one.
func (w *window) noteOf(id string) string {
	for _, o := range w.others {
		if o.id == id && o.asks {
			return "asks you"
		} else if o.id == id {
			return "at work"
		}
	}
	return ""
}

// standing is a conversation as it is now, with the reply that is coming.
type standing struct {
	past    []Past
	running int // the message whose reply is coming, or -1
	events  <-chan Event
	cancel  context.CancelFunc
}

// drop leaves the reply alone. Its stream is read to the end, as promised.
func (s standing) drop() {
	if s.events != nil {
		s.cancel()
		go func() {
			for range s.events {
			}
		}()
	}
}

type follower = func(context.Context, string) (<-chan Event, bool)

// stands reads a conversation and, when a reply is coming, follows that. With
// sure it looks for one even when no message says so: a reply can begin a moment
// before its message is saved.
func (w *window) stands(id string, follow follower, sure bool) (standing, error) {
	for try := 0; ; try++ {
		past, err := w.needs.OpenConversation(w.ctx, id)
		s := standing{past: past, running: slices.IndexFunc(past, func(p Past) bool { return p.Running })}
		if err != nil || follow == nil || s.running < 0 && !sure {
			return s, err
		}
		ctx, cancel := context.WithCancel(w.ctx)
		events, ok := follow(ctx, id)
		if !ok { // it has ended in between, or none was coming
			cancel()
			s.past, err = w.needs.OpenConversation(w.ctx, id)
			s.running = -1
			return s, err
		}
		s.events, s.cancel = events, cancel
		if s.running >= 0 {
			return s, nil
		}
		s.drop()
		if s.events = nil; try == 20 {
			return s, nil
		}
		select {
		case <-w.ctx.Done():
			return s, w.ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// goOn follows the reply that is coming, after its conversation was shown.
func (w *window) goOn(s standing) {
	switch {
	case s.events != nil:
		asked := s.past[s.running]
		t := &turn{cancel: s.cancel, id: asked.Turn, followed: true, since: asked.At, you: w.main.lastYou()}
		w.begin(w.main, t, func() <-chan Event { return s.events })
		lead, second := asked.Choice, asked.Second
		if asked.Asked.EngineID != "" {
			lead, second = asked.Asked, asked.AskedSecond
		}
		w.main.last = Message{Text: asked.Text, Files: asked.Files, Conversation: w.main.conversation,
			Engine: lead.EngineID, Model: lead.ModelID, Effort: lead.Effort, Permission: lead.Permission,
			Second: second, To: asked.To}
		w.asks(w.main, t, lead, second, asked.To)
	case s.running >= 0:
		w.add(w.main, screen.Entry{Kind: screen.Facts, Text: "The reply to this is still coming, in another window."})
	}
}

// catchUp brings the conversation on the screen up to date with what was said in
// another window. What is being written, the open page and the place that is being
// read stay. While a reply is coming here it waits for its end.
func (w *window) catchUp() {
	id := w.main.conversation
	if !w.behind || id == "" || w.main.turn != nil || w.busy || w.catching {
		return
	}
	stale := w.stale // it has to be read after that was said
	w.behind, w.stale, w.catching = false, false, true
	pairs := w.pairs
	w.later(func() func() {
		s, err := w.stands(id, w.needs.Follow, true)
		return func() {
			w.catching = false
			k := w.main
			switch {
			case k.conversation != id:
				s.drop()
			case err != nil:
				s.drop()
				w.stale = w.stale || stale
			case k.turn != nil || w.busy:
				s.drop()
				w.behind, w.stale = true, w.stale || stale
			case s.events != nil || stale || k.misses(s.past):
				w.giveBack(s.past)
				if w.pairs == pairs && len(w.telling) == 0 { // else what was read is older than the choice
					if w.before != nil || w.picks == 0 || !w.unsent { // nobody has chosen an engine here since
						w.lend(s.past)
					}
					w.second = w.secondOf(s.past)
				}
				w.permissionFrom(s.past)
				w.put(id, s.past)
				w.goOn(s)
			}
			w.catchUp()
		}
	})
}

// misses reports whether something was said that is not on the screen.
func (k *talk) misses(past []Past) bool { return len(unsaid(past, k.said())) > 0 }

func (k *talk) said() []string {
	var all []string
	for _, e := range k.entries {
		if e.Kind == screen.You {
			all = append(all, strings.TrimSpace(e.Text))
		}
	}
	return all
}

// unsaid returns the messages of past that are not among said.
func unsaid(past []Past, said []string) []string {
	var all []string
	for _, p := range past {
		if !p.FromUser {
			continue
		}
		text := strings.TrimSpace(p.Text)
		if at := slices.Index(said, text); at >= 0 {
			said = slices.Delete(said, at, at+1)
		} else {
			all = append(all, text)
		}
	}
	return all
}

// giveBack puts a message that was refused because the other window was first into
// the message box again, so that it is not lost with the old rows.
func (w *window) giveBack(past []Past) {
	k := w.main
	if !k.trouble || w.draft.String() != "" || len(w.files) > 0 ||
		slices.ContainsFunc(past, func(p Past) bool { return p.FromUser && strings.TrimSpace(p.Text) == strings.TrimSpace(k.last.Text) }) {
		return
	}
	w.draft.Set(k.last.Text)
	w.files = k.last.Files
	if w.paired() {
		w.who, w.discuss = k.last.To, k.last.Discuss
	}
	w.allowed.unsent = k.last.Permission != "" // it goes with that message again
	w.unsent = k.last.Engine != ""             // and so does the model
	w.notice = "Another window was first. Your message is in the box again."
}
