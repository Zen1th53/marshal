package marshal

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
)

// What the conversations tell without a window: the questions that wait, and the
// turns of messages that waited, which do not come through take.

// turnNews is what the root knows of the conversations' news.
type turnNews struct {
	over chan struct{} // closed when no more news comes

	mu      sync.Mutex
	waited  map[string]bool // the IDs of turns that do not come through take
	again   map[string]bool // conversations whose next turn is a message sent again
	waiting []waitingQuestion
	running map[string]bool              // the conversations whose reply runs
	quiet   map[string]conversation.News // by their conversations: how long the engines of those replies say nothing
}

// waitingQuestion is a question that waits for a click.
type waitingQuestion struct{ ID, Conversation, Title, Question string }

// followTurns listens until the conversation branch is closed.
func (r *root) followTurns() {
	n := &r.heard
	n.over, n.waited, n.again, n.running = make(chan struct{}), map[string]bool{}, map[string]bool{}, map[string]bool{}
	n.quiet = map[string]conversation.News{}
	all, _ := r.conversation.Conversations()
	for _, s := range all {
		if s.Waiting > 0 { // they were written before a restart
			left, _ := r.conversation.Waiting(s.ID)
			for _, w := range left {
				n.waited[w.ID] = true
			}
		}
	}
	in := r.conversation.Watch(context.Background())
	go func() {
		defer close(n.over)
		for e := range in {
			r.hear(e)
		}
	}()
}

func (r *root) hear(e conversation.News) {
	n := &r.heard
	if e.Kind == conversation.NewsStarted {
		r.markFolder(e.Conversation)
	}
	var left []conversation.Waiting
	if e.Kind == conversation.NewsWaiting { // also words that were written with an answer
		left, _ = r.conversation.Waiting(e.Conversation)
	}
	n.mu.Lock()
	switch e.Kind {
	case conversation.NewsStarted:
		n.running[e.Conversation], n.quiet[e.Conversation] = true, e
	case conversation.NewsEnded:
		delete(n.running, e.Conversation)
		delete(n.quiet, e.Conversation)
	}
	for _, w := range left {
		n.waited[w.ID] = true
	}
	if e.Kind == conversation.NewsStarted && n.again[e.Conversation] {
		delete(n.again, e.Conversation)
		n.waited[e.Turn] = true
	}
	ours := n.waited[e.Turn]
	if e.Kind == conversation.NewsEnded {
		r.talks.lookAgain() // what the engine changed just at the end
		r.beside.Go(func() {
			r.wishedPlan(e.Conversation)
			r.lookAtTree(nil) // it can have written the first files
		})
	}
	switch e.Kind {
	case conversation.NewsAsked, conversation.NewsAnswered, conversation.NewsWithdrawn, conversation.NewsEnded:
		n.waiting = slices.DeleteFunc(n.waiting, func(q waitingQuestion) bool {
			return q.Conversation == e.Conversation && (e.Kind == conversation.NewsEnded || q.ID == e.Question.ID)
		})
	}
	if e.Kind == conversation.NewsAsked {
		n.waiting = append(n.waiting, waitingQuestion{ID: e.Question.ID, Conversation: e.Conversation, Question: e.Question.Text})
	}
	n.mu.Unlock()
	if !ours || e.Kind != conversation.NewsStarted && e.Kind != conversation.NewsEnded {
		return
	}
	c, _ := r.conversation.Open(e.Conversation)
	at := slices.IndexFunc(c.Turns, func(t conversation.Turn) bool { return t.ID == e.Turn })
	if at < 0 {
		return
	}
	if t := c.Turns[at]; e.Kind == conversation.NewsStarted {
		r.noteTurn(t.Engine)
	} else {
		r.noteEnd(t.State == conversation.TurnStopped, t.EndedByMarshal, t.Failure, t.Facts.Duration)
	}
}

// markFolder remembers the user's folder as it is when a turn begins, for "since the
// last message". It can take a moment, so nothing waits for it.
func (r *root) markFolder(conversation string) {
	r.beside.Go(func() {
		r.marks.Lock()
		defer r.marks.Unlock()
		_ = r.work.Mark(r.life, conversation) // without it that one source is not offered
	})
}

func (r *root) noteTurn(engine string) {
	with := "" // left to the conversation branch when nobody chose
	if all := r.engines.Engines(); engine != "" {
		with = " with " + engine
		if at := slices.IndexFunc(all, func(e engines.Engine) bool { return e.Name == engine }); at >= 0 {
			with = " with " + all[at].Title
		}
	}
	r.note("turn", "A turn"+with+" started.")
}

func (r *root) noteEnd(stopped, byMarshal bool, failure string, took time.Duration) {
	switch {
	case stopped && byMarshal:
		r.note("turn", "The turn ended before its reply was done, because Marshal was closed.")
	case stopped:
		r.note("turn", "The turn was stopped.")
	case failure != "":
		r.note("turn", "The turn failed: "+failure)
	default:
		r.note("turn", fmt.Sprintf("The turn finished after %s.", took.Round(time.Second)))
	}
}

// stopReply is a click on Stop: for one model of the reply that the window showed, or for the
// whole reply when who is empty. A later reply is never stopped by it.
func (r *root) stopReply(id, turn string, who conversation.Seat) error {
	stopped := false
	if who == "" {
		stopped = r.conversation.StopTurn(id, turn)
	} else {
		stopped = r.conversation.StopOneTurn(id, turn, who)
	}
	if !stopped {
		return errors.New("The reply has already ended.")
	}
	return nil
}

// takeFromPage is take for the page. It ends a request by leaving it, as with "Stop and send
// again"; that is a click of the user as long as Marshal itself is not being closed.
func (r *root) takeFromPage(ctx context.Context, m conversation.Message) <-chan conversation.Event {
	own, cancel := context.WithCancel(context.WithoutCancel(ctx))
	in, out := r.take(own, m), make(chan conversation.Event)
	go func() {
		defer close(out)
		defer cancel()
		id, turn, left := m.Conversation, "", ctx.Done()
		for {
			select {
			case e, more := <-in:
				if !more {
					return
				}
				id, turn = cmp.Or(e.Conversation, id), cmp.Or(e.Turn, turn)
				out <- e
			case <-left:
				left = nil
				if r.life.Err() != nil || turn == "" || r.stopReply(id, turn, "") != nil {
					cancel()
				}
			}
		}
	}()
	return out
}

// questions are those that wait in any conversation, with the conversation's title.
func (r *root) questions() ([]waitingQuestion, error) {
	r.heard.mu.Lock()
	waiting := slices.Clone(r.heard.waiting)
	r.heard.mu.Unlock()
	if len(waiting) == 0 {
		return nil, nil
	}
	all, err := r.conversation.Conversations()
	for i := range waiting {
		for _, s := range all {
			if s.ID == waiting[i].Conversation {
				waiting[i].Title = s.Title
			}
		}
	}
	return waiting, err
}

// queue puts a message behind the running reply. The news of its turn cannot be heard
// before the turn is known here.
func (r *root) queue(m conversation.Message) error {
	if isEarlier(m.Conversation) {
		return errEarlier
	}
	if err := r.gate.enter(); err != nil {
		return err
	}
	defer r.gate.leave()
	r.makes(m.About)
	r.heard.mu.Lock()
	defer r.heard.mu.Unlock()
	id, err := r.conversation.Queue(m)
	if err == nil {
		r.heard.waited[id] = true
	}
	return err
}

func (r *root) waitingIn(id string) ([]conversation.Waiting, error) {
	if id == "" || isEarlier(id) {
		return nil, nil
	}
	return r.conversation.Waiting(id)
}

// sendNow and goOn let a message go out that waits.
func (r *root) sendNow(id, message string) error {
	if err := r.gate.enter(); err != nil {
		return err
	}
	defer r.gate.leave()
	return r.conversation.SendNow(id, message)
}

func (r *root) goOn(id string) error {
	if err := r.gate.enter(); err != nil {
		return err
	}
	defer r.gate.leave()
	return r.conversation.GoOn(id)
}

func (r *root) sendAgain(id, turn string) error {
	if err := r.gate.enter(); err != nil {
		return err
	}
	defer r.gate.leave()
	r.heard.mu.Lock()
	defer r.heard.mu.Unlock()
	if c, err := r.conversation.Open(id); err == nil {
		for _, t := range c.Turns { // the place it was about is as old as the message
			if t.ID == turn && t.About != "" && oldestOf(append([]string{t.ID}, t.Sources...)).After(r.lastForgotten()) {
				r.makes(t.About)
			}
		}
	}
	err := r.conversation.SendAgain(id, turn)
	if err == nil {
		r.heard.again[id] = true
	}
	return err
}

// workNow tells the engine of a conversation how the work is, and nothing while there
// is none.
func (r *root) workNow() string {
	tasks, err := r.work.Tasks()
	runs, bad := r.work.SavedRuns()
	if err != nil || bad != nil || len(tasks) == 0 && len(runs) == 0 {
		return ""
	}
	text, _ := r.work.Digest()
	return r.makes(r.withoutForgotten(text))
}
