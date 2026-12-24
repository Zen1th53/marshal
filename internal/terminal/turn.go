package terminal

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// stoppedWord stands under a reply that the user stopped.
const stoppedWord = "Stopped"

// turn is a reply that is coming.
type turn struct {
	cancel   context.CancelFunc
	closed   chan struct{} // the stream has ended
	since    time.Time
	began    bool // something of the reply is on the screen
	ended    bool // Finished or Failed has come
	stopped  bool // by the user
	thinking bool
	thought  string
	writing  bool             // text was the last thing to come
	asked    []questionOnCard // in the order they came
}

type questionOnCard struct {
	entry   int // its key
	id      string
	choices []QuestionChoice
}

func (t *turn) word() string {
	switch {
	case t.thinking || !t.began:
		return "Thinking"
	case t.writing:
		return "Writing"
	}
	return "Working"
}

// send gives what is written to the conversation.
func (w *window) send() {
	if !w.ready() {
		if w.turn != nil {
			w.notice = "The reply is still coming."
		}
		return
	}
	// The model and the effort go along only as chosen. Naming the usual ones as
	// soon as they are known would look like another choice than before.
	m := Message{Text: strings.TrimRight(w.draft.String(), " \n"), Files: w.files,
		Conversation: w.conversation, Engine: w.present().EngineID, Model: w.choice.ModelID, Effort: w.choice.Effort}
	entry := screen.Entry{Kind: screen.You, At: w.clock(w.now()), Text: m.Text}
	for _, f := range m.Files {
		entry.Files = append(entry.Files, f.Name)
	}
	w.add(entry)
	w.draft.Set("")
	w.files, w.trouble, w.page = nil, false, nil
	w.screen.Follow()

	ctx, cancel := context.WithCancel(w.ctx)
	t := &turn{cancel: cancel, closed: make(chan struct{}), since: w.now()}
	w.turn, w.moved = t, w.now() // Stop now stands in the place of Send
	go func() {
		defer w.closeOnPanic()
		defer close(t.closed)
		if stream := w.needs.Send(ctx, m); stream != nil {
			for e := range stream { // to its end, also after a stop
				w.post(func() { w.take(t, e) })
			}
		}
		w.post(func() { w.end(t) })
	}()
}

func (w *window) stop() {
	if w.turn != nil {
		w.turn.stopped = true
		w.progress = ""
		w.turn.cancel()
	}
}

// say adds an entry of the reply; the first one carries the time.
func (w *window) say(t *turn, e screen.Entry) *screen.Entry {
	if !t.began {
		t.began = true
		e.At = w.clock(w.now())
	}
	return w.add(e)
}

// take puts one event of the reply on the screen.
func (w *window) take(t *turn, e Event) {
	if e.Conversation != "" {
		w.conversation = e.Conversation
	}
	if t.ended {
		return
	}
	// That the engine thinks is told before anything is made ready for it, so the
	// first such event says nothing about the progress.
	if e.Kind != Thinking || e.Text != "" || t.thinking {
		w.progress = ""
	}
	t.writing = false
	switch e.Kind {
	case TextPiece:
		t.writing, t.thinking = true, false
		if last := &w.entries[len(w.entries)-1]; last.Kind == screen.Reply {
			last.Text += e.Text
			last.Rev++
		} else if strings.TrimSpace(e.Text) != "" {
			w.say(t, screen.Entry{Kind: screen.Reply, Text: e.Text})
		}
	case Thinking:
		if e.On && !t.thinking {
			t.thought = ""
		}
		t.thinking = e.On
		t.thought += e.Text
	case Activity:
		t.thinking = false
		state := stepState(e.State)
		if state != screen.Started {
			for i := len(w.entries) - 1; i >= 0 && w.entries[i].Kind != screen.You; i-- {
				if s := &w.entries[i]; s.Kind == screen.Step && s.State == screen.Started && s.Text == e.Title {
					s.State = state
					s.Rev++
					return
				}
			}
		}
		w.say(t, screen.Entry{Kind: screen.Step, Text: e.Title, State: state})
	case Question:
		t.thinking = false
		card := w.say(t, screen.Entry{Kind: screen.Question, Text: e.Text})
		for i, c := range e.Choices {
			card.Choices = append(card.Choices, screen.Button{ID: numbered(answer+strconv.Itoa(card.Key)+".", i), Label: c.Label})
		}
		t.asked = append(t.asked, questionOnCard{card.Key, e.QuestionID, e.Choices})
		w.page, w.moved = nil, w.now() // an open list would hide the question
		w.screen.Follow()
	case Finished:
		t.ended = true
		if text := factsLine(e.Facts); text != "" {
			w.say(t, screen.Entry{Kind: screen.Facts, Text: text})
		}
	case Failed:
		t.ended = true
		if !t.stopped {
			w.fail(t, e.Text, e.Button)
		}
	}
}

func (w *window) fail(t *turn, sentence string, b *Button) {
	if strings.TrimSpace(sentence) == "" {
		sentence = "The reply broke off."
	}
	w.trouble = true
	entry := w.say(t, screen.Entry{Kind: screen.Trouble, Text: sentence})
	if b == nil || strings.TrimSpace(b.Title) == "" || w.needs.Press == nil {
		return
	}
	entry.Choices = []screen.Button{{ID: numbered(pressButton, entry.Key), Label: b.Title}}
	if w.buttons == nil {
		w.buttons = map[int]Button{}
	}
	w.buttons[entry.Key] = *b
	w.moved = w.now()
}

// press passes the click on the button of a failure on.
func (w *window) press(key int) {
	b, ok := w.buttons[key]
	if !ok {
		return
	}
	w.later(func() func() {
		say := w.needs.Press(w.ctx, b)
		return func() {
			if say != "" {
				w.notice = say
			}
		}
	})
}

// end closes the turn when its stream is closed.
func (w *window) end(t *turn) {
	if t.stopped {
		w.say(t, screen.Entry{Kind: screen.Facts, Text: stoppedWord})
	} else if !t.ended {
		w.fail(t, "", nil)
	}
	w.progress = ""
	for i := range w.entries {
		if e := &w.entries[i]; e.Kind == screen.Question && e.Answer == "" {
			e.Answer = "Not answered"
			e.Rev++
		}
	}
	t.cancel()
	w.turn, w.moved = nil, w.now() // Send is back in the place of Stop
	w.refresh()
}

// asking returns the card of a question that is still open, or nil.
func (w *window) asking() *screen.Entry {
	for i := len(w.entries) - 1; i >= 0 && w.entries[i].Kind != screen.You; i-- {
		if e := &w.entries[i]; e.Kind == screen.Question && e.Answer == "" {
			return e
		}
	}
	return nil
}

// answerQuestion gives the clicked choice back. The card closes at once, so that
// a second click cannot give a second answer.
func (w *window) answerQuestion(key, choice int) {
	t := w.turn
	if t == nil || t.stopped {
		return
	}
	card := slices.IndexFunc(w.entries, func(e screen.Entry) bool { return e.Key == key })
	asked := slices.IndexFunc(t.asked, func(q questionOnCard) bool { return q.entry == key })
	if card < 0 || asked < 0 || w.entries[card].Answer != "" || choice >= len(t.asked[asked].choices) {
		return
	}
	q := t.asked[asked]
	w.entries[card].Answer = cmp.Or(strings.TrimSpace(q.choices[choice].Label), "Answered")
	w.entries[card].Rev++
	conversation := w.conversation
	w.later(func() func() {
		var err error
		if w.needs.AnswerIn != nil {
			err = w.needs.AnswerIn(w.ctx, conversation, q.id, q.choices[choice].ID)
		} else {
			err = w.needs.Answer(w.ctx, q.id, q.choices[choice].ID)
		}
		return func() {
			if err == nil || w.turn != t {
				return
			}
			w.notice = "Your answer did not arrive. The question is open again."
			w.entries[card].Answer = ""
			w.entries[card].Rev++
		}
	})
}

func stepState(s ActivityState) screen.StepState {
	switch s {
	case ActivityDone:
		return screen.Done
	case ActivityFailed:
		return screen.Failed
	}
	return screen.Started
}

// factsLine leaves out what is not known.
func factsLine(f Facts) string {
	var parts, tokens []string
	for _, name := range []string{f.Engine, f.Model} {
		if name != "" {
			parts = append(parts, name)
		}
	}
	if f.TokensIn > 0 {
		tokens = append(tokens, grouped(f.TokensIn)+" tokens in")
	}
	if f.TokensOut > 0 {
		tokens = append(tokens, grouped(f.TokensOut)+" tokens out")
	}
	if len(tokens) > 0 {
		parts = append(parts, strings.Join(tokens, ", "))
	}
	switch {
	case f.Took >= time.Minute:
		parts = append(parts, fmt.Sprintf("%d min %d s", int(f.Took.Minutes()), int(f.Took.Seconds())%60))
	case f.Took > 0:
		parts = append(parts, fmt.Sprintf("%.1f s", f.Took.Seconds()))
	}
	return strings.Join(parts, " · ")
}

func grouped(n int) string {
	text := strconv.Itoa(n)
	for i := len(text) - 3; i > 0; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}

// clock is the time of a message, with the day when it is not today.
func (w *window) clock(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	at, now := at.Local(), w.now().Local()
	switch {
	case at.Year() != now.Year():
		return at.Format("2 Jan 2006 15:04")
	case at.YearDay() != now.YearDay():
		return at.Format("2 Jan 15:04")
	}
	return at.Format("15:04")
}
