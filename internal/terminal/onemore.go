package terminal

import (
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// What the user does with an earlier message: send one again whose reply was cut
// off, go back to one, or go on in a copy of the conversation. And what the engine
// says about a reply that is coming beside its text.

const (
	sendAgain = "again." // the key of the entry
	leaveIt   = "leave."
)

// cutOff is a reply that Marshal did not live to see the end of.
type cutOff struct {
	key  int // of its entry, 0 for none
	turn string
}

// sayCutOff says so at the end of what is known of the reply, with the two buttons
// when nothing was said after it.
func (w *window) sayCutOff(k *talk, turn string, last bool) {
	e := w.sayEndedByMarshal(k)
	if !last || turn == "" || w.needs.SendAgain == nil {
		return
	}
	e.Choices = []screen.Button{{ID: numbered(sendAgain, e.Key), Label: "Send it again"}, {ID: numbered(leaveIt, e.Key), Label: "Leave it"}}
	k.cut = cutOff{e.Key, turn}
}

const endedByMarshal = "Marshal ended before this reply was complete. It is not known how far the engine came."

func (w *window) sayEndedByMarshal(k *talk) *screen.Entry {
	return w.add(k, screen.Entry{Kind: screen.Trouble, Text: endedByMarshal})
}

// settle takes these buttons away.
func (k *talk) settle() {
	if e := k.entry(k.cut.key); e != nil {
		e.Choices = nil
		e.Rev++
	}
	k.cut = cutOff{}
}

// decideCutOff carries out one of them. Until it is done nothing else is sent, and
// then the conversation is read again, also after a failure: another window may have
// decided first.
func (w *window) decideCutOff(key int, again bool) {
	k := w.main
	if w.at != k || k.turn != nil || w.busy || k.cut.key != key {
		return
	}
	do, failed := w.needs.Leave, "This could not be done. Another window may have been first."
	if again {
		do, failed = w.needs.SendAgain, "The message could not be sent again."
	}
	conversation, turn := k.conversation, k.cut.turn
	k.settle()
	w.behind, w.stale, w.moved = true, true, w.now()
	w.screen.Follow()
	w.change(failed, func() (func(), error) { return func() {}, do(w.ctx, conversation, turn) })
}

// name remembers what Needs calls the turn of a message.
func (k *talk) name(key int, turn string) {
	if key == 0 || turn == "" || k.job != nil {
		return
	}
	if k.turns == nil {
		k.turns = map[int]string{}
	}
	k.turns[key] = turn
}

// lastYou is the key of the last message of the user, 0 when there is none.
func (k *talk) lastYou() int {
	for _, e := range slices.Backward(k.entries) {
		if e.Kind == screen.You {
			return e.Key
		}
	}
	return 0
}

// openBack lists the messages one can go back to, the newest first.
func (w *window) openBack() {
	k := w.main
	w.openSheet(&sheet{title: "Go back to an earlier message", wide: true, rows: func(width int) []row {
		rows := append(words("A new conversation begins with what was said before the message you click, and the message comes into the box. This conversation and your files stay as they are.",
			screen.Quiet, 0, width), gap())
		for _, e := range slices.Backward(k.entries) {
			turn := k.turns[e.Key]
			if e.Kind != screen.You || turn == "" {
				continue
			}
			text := strings.Join(strings.Fields(e.Text), " ")
			if text == "" {
				text = strings.Join(e.Files, ", ")
			}
			rows = append(rows, item(text, e.At, func() { w.goBack(turn) }))
		}
		return rows
	}})
}

func (w *window) goBack(before string) { w.copyConversation(w.main.conversation, before) }

func (w *window) goOnInCopy(conversation string) { w.copyConversation(conversation, "") }

// copyConversation makes a copy and shows it. What stands in the box is not lost.
func (w *window) copyConversation(conversation, before string) {
	if w.bound() {
		w.notice = "The reply is still coming."
		return
	}
	if w.busy {
		return
	}
	from := w.main.conversation
	w.page, w.moved = nil, w.now()
	w.change("The conversation could not be copied.", func() (func(), error) {
		c, err := w.needs.CopyConversation(w.ctx, conversation, before)
		if err != nil {
			return nil, err
		}
		past, err := w.needs.OpenConversation(w.ctx, c.ID)
		return func() {
			if err != nil {
				w.notice = "The copy is made, but could not be opened. It is in the list of conversations."
				return
			}
			keep, second := w.shown(), w.second
			said := "This is the copy. The first conversation stays as it is."
			if conversation != from && w.leaveBox() { // else what is written goes on in the copy
				said = "This is the copy. " + isAside
			}
			w.show(c.ID, past)
			if conversation == from {
				w.second = second
			}
			if conversation != from || keep.EngineID == "" {
				keep = c.GoesOn
			}
			w.goesOn(keep)
			if before != "" {
				if w.written() != "" || len(w.files) > 0 {
					said = "This is the copy. " + isAside
				}
				w.again(c.Text)
				w.files = c.Files
			}
			w.notice = said
		}, nil
	})
}

// shown is what the last line says that the next message goes to.
func (w *window) shown() Choice {
	c := w.present()
	c.Permission = w.permission().ID
	return c
}

// goesOn makes the conversation on the screen go on with that, as if the user had chosen
// it there. Another conversation does not get it.
func (w *window) goesOn(c Choice) {
	if c.EngineID == "" {
		return
	}
	if w.before == nil {
		w.before = &picked{w.choice, w.picks}
	}
	w.allowed = allowed{engine: c.EngineID, id: c.Permission, unsent: c.Permission != ""}
	c.Permission = ""
	w.choice, w.picks = c, 1
}

// todoMost is how many lines of the engine's own list are shown at once.
const todoMost = 6

// toDo is the engine's own list and its helpers, while the reply is coming.
func (k *talk) toDo() []screen.Entry {
	if k.turn == nil || k.turn.stopped {
		return nil
	}
	of := ""
	if k.turn.by != nil {
		of = " (" + k.turn.by.name + ")"
	}
	return append(stepList("To do"+of, k.turn.todo), stepList("Helpers"+of, k.turn.helpers)...)
}

// keepToDo puts the engine's own list into the reply when that ends, so that it can still
// be read. Nothing is being done any more then, whatever the engine told last.
func (w *window) keepToDo(k *talk, t *turn) {
	all := t.todo
	if t.todo = nil; len(all) == 0 {
		return
	}
	var steps []screen.Entry
	done := 0
	for _, s := range all {
		state := screen.Ahead
		if s.State != 0 && s.State != ActivityStarted {
			state = stepState(s.State)
		}
		if state == screen.Done {
			done++
		}
		steps = append(steps, screen.Entry{Kind: screen.Step, Text: oneLine(s.Text), State: state})
	}
	e := w.say(k, screen.Entry{Kind: screen.List, Text: howFar("To do", done, len(all)), Steps: steps, Whole: len(all) <= todoMost})
	if !e.Whole {
		e.All.ID = numbered(showWhole, e.Key)
	}
}

func howFar(name string, done, of int) string {
	return name + ": " + numbered("", done) + " of " + numbered("", of) + " done"
}

// stepList is how far a list is, and the lines around the one that is being done.
func stepList(name string, all []ToDoStep) []screen.Entry {
	if len(all) == 0 {
		return nil
	}
	done := 0
	for _, s := range all {
		if s.State == ActivityDone {
			done++
		}
	}
	first := slices.IndexFunc(all, func(s ToDoStep) bool { return s.State != ActivityDone })
	if first < 0 {
		first = len(all)
	}
	first = max(min(first-1, len(all)-todoMost), 0) // the last one that is done stays in sight
	out := []screen.Entry{{Kind: screen.Facts, Text: howFar(name, done, len(all))}}
	for _, s := range all[first:min(first+todoMost, len(all))] {
		state := screen.Ahead
		if s.State != 0 {
			state = stepState(s.State)
		}
		out = append(out, screen.Entry{Kind: screen.Step, Text: strings.Join(strings.Fields(s.Text), " "), State: state})
	}
	return out
}

// quietWords says that a command has printed nothing for some time.
func quietWords(e Event) string {
	said := "Nothing printed for some time"
	if e.Took >= time.Second {
		said = "Nothing printed for " + span(e.Took)
		if e.Took < time.Minute {
			said = "Nothing printed for " + took(e.Took)
		}
	}
	said += ", it may wait for somebody to type"
	if title := strings.Join(strings.Fields(stepWords(e.Title)), " "); title != "" {
		said += ": " + title
	}
	return said
}
