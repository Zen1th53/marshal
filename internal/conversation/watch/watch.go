package watch

import (
	"context"
	"slices"
	"sync"

	"github.com/Zen1th53/marshal/internal/conversation/watch/silence"
)

type Silence = silence.Pair

// Kind says what a News is.
type Kind int

const (
	Started Kind = iota
	Ended
	Asked
	Answered
	Withdrawn
	Waiting  // what waits in a conversation has changed; there is no turn
	Voices   // other models answer from the next message on; there is no turn
	Moved    // the engine is in another permission mode; Turn is the last one, which is over
	Remarked // a line was saved below the turn
	Settled  // the user decided about a turn that was cut off
)

// News is one thing that happened to a turn. Q is a question.
type News[Q any] struct {
	Kind         Kind
	Silence      *Silence
	Conversation string
	Turn         string
	Question     Q      // Asked and Answered
	Answer       string // Answered
	Words        string // Answered: what the user wrote with it
	Remark       string // Remarked
	Mode         string // Moved
}

// Board knows the running turns and tells every watcher what changes. Nothing
// here waits for a watcher, and nothing here calls out, so it can be told
// something while the caller holds a lock.
type Board[Q any] struct {
	mu       sync.Mutex
	closed   bool
	turns    []*turn[Q] // in the order they started
	watchers map[*watcher[Q]]bool
}

type turn[Q any] struct {
	conversation string
	id           string
	questions    []*question[Q]
	silence      *Silence
}

type question[Q any] struct {
	id       string
	question Q
	answered bool // kept until the turn ends: the answer may not arrive
}

type watcher[Q any] struct {
	waiting []News[Q]
	news    chan struct{} // holds one sign that something waits
}

// New returns a board on which nothing runs.
func New[Q any]() *Board[Q] { return &Board[Q]{watchers: map[*watcher[Q]]bool{}} }

// Start tells that a turn runs.
func (b *Board[Q]) Start(conversation, id string) *Silence {
	pair := new(Silence)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.turns = append(b.turns, &turn[Q]{conversation: conversation, id: id, silence: pair})
	b.tell(News[Q]{Kind: Started, Conversation: conversation, Turn: id, Silence: pair})
	return pair
}

// End tells that a turn is over, and its questions with it. A turn that was not
// started is not told.
func (b *Board[Q]) End(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, t := range b.turns {
		if t.id == id {
			b.turns = slices.Delete(b.turns, i, i+1)
			b.tell(News[Q]{Kind: Ended, Conversation: t.conversation, Turn: id})
			return
		}
	}
}

// Ask tells that a question of a running turn waits.
func (b *Board[Q]) Ask(id, questionID string, q Q) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.turn(id)
	if t == nil {
		return
	}
	t.questions = slices.DeleteFunc(t.questions, func(known *question[Q]) bool { return known.id == questionID })
	t.questions = append(t.questions, &question[Q]{id: questionID, question: q})
	b.tell(News[Q]{Kind: Asked, Conversation: t.conversation, Turn: id, Question: q})
}

// Answer tells that a question has got its answer, with the words that the user wrote with it,
// or with "" that it waits again.
func (b *Board[Q]) Answer(id, questionID, answer, words string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.turn(id)
	if t == nil {
		return
	}
	for _, q := range t.questions {
		if q.id != questionID {
			continue
		}
		q.answered = answer != ""
		n := News[Q]{Kind: Asked, Conversation: t.conversation, Turn: id, Question: q.question}
		if q.answered {
			n.Kind, n.Answer, n.Words = Answered, answer, words
		}
		b.tell(n)
	}
}

// Waits tells that the messages that wait in a conversation have changed.
func (b *Board[Q]) Waits(conversation string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tell(News[Q]{Kind: Waiting, Conversation: conversation})
}

// Chosen tells that other models answer in a conversation from the next message on.
func (b *Board[Q]) Chosen(conversation string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tell(News[Q]{Kind: Voices, Conversation: conversation})
}

// Remark tells watchers about a saved line, even after the turn ends.
func (b *Board[Q]) Remark(conversation, turn, text string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tell(News[Q]{Kind: Remarked, Conversation: conversation, Turn: turn, Remark: text})
}

// Settled tells that the user decided about a turn that was cut off.
func (b *Board[Q]) Settled(conversation, turn string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tell(News[Q]{Kind: Settled, Conversation: conversation, Turn: turn})
}

// Moves tells that the engine went into another permission mode while no turn runs.
func (b *Board[Q]) Moves(conversation, turn, mode string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tell(News[Q]{Kind: Moved, Conversation: conversation, Turn: turn, Mode: mode})
}

// Watch tells first what runs and waits now, then every change as it comes. The
// channel is closed when ctx ends or the board is closed.
func (b *Board[Q]) Watch(ctx context.Context) <-chan News[Q] {
	out := make(chan News[Q])
	w := &watcher[Q]{news: make(chan struct{}, 1)}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		close(out)
		return out
	}
	for _, t := range b.turns {
		w.add(News[Q]{Kind: Started, Conversation: t.conversation, Turn: t.id, Silence: t.silence})
		for _, q := range t.questions {
			if !q.answered {
				w.add(News[Q]{Kind: Asked, Conversation: t.conversation, Turn: t.id, Question: q.question})
			}
		}
	}
	b.watchers[w] = true
	go b.serve(ctx, w, out)
	return out
}

// Close ends all watching.
func (b *Board[Q]) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for w := range b.watchers {
		close(w.news)
	}
	b.watchers = nil
}

func (b *Board[Q]) serve(ctx context.Context, w *watcher[Q], out chan<- News[Q]) {
	defer close(out)
	defer func() {
		b.mu.Lock()
		delete(b.watchers, w)
		b.mu.Unlock()
	}()
	for open := true; open; {
		select {
		case _, open = <-w.news:
		case <-ctx.Done():
			return
		}
		b.mu.Lock()
		waiting := w.waiting
		w.waiting = nil
		b.mu.Unlock()
		for _, n := range waiting {
			select {
			case out <- n:
			case <-ctx.Done():
				return
			}
		}
	}
}

func (b *Board[Q]) turn(id string) *turn[Q] {
	for _, t := range b.turns {
		if t.id == id {
			return t
		}
	}
	return nil
}

func (b *Board[Q]) tell(n News[Q]) {
	for w := range b.watchers {
		w.add(n)
	}
}

func (w *watcher[Q]) add(n News[Q]) {
	w.waiting = append(w.waiting, n)
	select {
	case w.news <- struct{}{}:
	default: // the sign is already there
	}
}

// Withdraw removes an unanswered card when its session ends.
func (b *Board[Q]) Withdraw(id, questionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if t := b.turn(id); t != nil {
		for i, q := range t.questions {
			if q.id == questionID {
				t.questions = slices.Delete(t.questions, i, i+1)
				b.tell(News[Q]{Kind: Withdrawn, Conversation: t.conversation, Turn: id, Question: q.question})
				return
			}
		}
	}
}
