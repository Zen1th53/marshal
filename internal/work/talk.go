package work

import (
	"context"
	"errors"
	"strings"
)

// mailbox holds what the user says to a worker until its session takes it. It is
// guarded by the lock of its job.
type mailbox struct {
	words  []said
	talk   bool          // the session stays open for more words
	shut   bool          // nothing is taken any more
	idle   bool          // the worker waits for words
	poke   chan struct{} // has something when words, or talk, changed
	hurry  chan struct{} // has something when the present answer is to end, for the words or for a pause
	paused bool          // the user has paused it
	again  bool          // the user has sent its work again, because it stood still
}

type said struct{ id, text, title string }

const gone = "This worker has ended. You can send its work back with your words instead."

// Say gives a running worker the user's words. They reach it when its present
// answer ends; with now that answer is ended first. The text of an error is a
// sentence for the user.
func (h *Head) Say(run, text string, now bool) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("There is nothing to say yet.")
	}
	j := h.job(run)
	if j == nil || j.what != "build" {
		return errors.New(gone)
	}
	one := said{id: "said-" + newID(), text: text, title: "You: " + oneLine(text, 200)}
	j.mu.Lock()
	if j.shut || j.ended {
		j.mu.Unlock()
		return errors.New(gone)
	}
	j.words = append(j.words, one)
	if now {
		ring(j.hurry) // under the lock, so that it never cuts off the answer to the words
	}
	j.mu.Unlock()
	j.step(one.id, one.title, ActivityStarted) // it is done when the worker gets it
	ring(j.poke)
	return nil
}

// SendAgain ends the present answer of a worker that stands still, and lets it go on in the same
// session with what it knows. The text of an error is a sentence for the user.
func (h *Head) SendAgain(run string) error {
	j := h.job(run)
	if j == nil || j.what != "build" {
		return errors.New(gone)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	switch {
	case j.shut || j.ended:
		return errors.New(gone)
	case j.still.IsZero():
		return errors.New("The worker is at work again, so nothing was sent.")
	}
	j.again = true
	ring(j.hurry) // under the lock, as in Say
	return nil
}

func (j *job) sendsAgain() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.again
}

// Talk keeps a running worker's session open, so that the user can go on talking
// with it by Say after each answer. Without on the worker ends after its next
// answer, or at once when it waits.
func (h *Head) Talk(run string, on bool) error {
	j := h.job(run)
	if j == nil || j.what != "build" {
		return errors.New(gone)
	}
	j.mu.Lock()
	if j.shut || j.ended {
		j.mu.Unlock()
		return errors.New(gone)
	}
	j.talk = on
	j.mu.Unlock()
	h.changed()
	ring(j.poke)
	return nil
}

func ring(bell chan struct{}) {
	select {
	case bell <- struct{}{}:
	default:
	}
}

// next is the next message to a worker: what the user said while it gave its last
// answer, or, after a pause that cut the answer off, that it goes on. more is false when
// the session can end; then nothing is taken any more.
func (h *Head) next(ctx context.Context, j *job, last Event, cutOff bool) (message string, more bool) {
	waiting := false
	for {
		j.mu.Lock()
		if len(j.asked) > 0 { // the words have cut it off, or the engine did not wait
			j.asked = nil
			h.changed()
		}
		stay := j.talk && last.Kind == Finished && ctx.Err() == nil
		if j.paused && ctx.Err() == nil && (cutOff || stay || len(j.words) > 0) {
			j.mu.Unlock()
			h.rest(ctx, j)
			continue
		}
		all, again := j.words, j.again
		j.words, j.again = nil, false
		select {
		case <-j.hurry:
		default:
		}
		if len(all) == 0 && !stay && !cutOff || ctx.Err() != nil {
			j.words, j.shut = all, true
			j.mu.Unlock()
			j.shutBox()
			if waiting {
				j.step("talk", "The worker waits for your words", ActivityDone)
			}
			return "", false
		}
		j.idle = len(all) == 0 && !cutOff
		j.mu.Unlock()
		if len(all) > 0 {
			if waiting {
				j.step("talk", "The worker waits for your words", ActivityDone)
			}
			var texts []string
			for _, one := range all {
				j.step(one.id, one.title, ActivityDone)
				texts = append(texts, one.text)
			}
			message = strings.Join(texts, "\n\n")
			if cutOff {
				message = "The user interrupts you with this:\n" + message + "\n\nAnswer it, or take it into account. Then go on where you were and bring your task to its end, unless the user has just told you otherwise."
			}
			return message, true
		}
		if cutOff && again {
			return "Nothing came from you for a while, so the user has ended that answer. Look at how far you were, go on there and bring your task to its end. If something you did was cut off, look whether it has to be done again.", true
		}
		if cutOff {
			return "The user had paused you and lets you go on now. Look at how far you were, go on there and bring your task to its end. If something you did was cut off, look whether it has to be done again.", true
		}
		if !waiting {
			waiting = true
			j.step("talk", "The worker waits for your words", ActivityStarted)
		}
		h.awake.Works(j.id, false)
		select {
		case <-j.poke:
		case <-ctx.Done():
		}
		h.awake.Works(j.id, true)
	}
}

// shutBox takes no more words, and says of those that wait that they were not given.
func (j *job) shutBox() {
	j.mu.Lock()
	all, paused := j.words, j.paused
	j.words, j.shut, j.idle, j.paused = nil, true, false, false
	j.mu.Unlock()
	if paused {
		j.step("pause", pausedStep, ActivityDone)
	}
	for _, one := range all {
		j.step(one.id, one.title+" (the worker ended before it got this)", ActivityFailed)
	}
}

// oneLine is a text on one line, shortened to most letters.
func oneLine(text string, most int) string {
	r := []rune(strings.Join(strings.Fields(text), " "))
	if len(r) > most {
		return string(r[:most-1]) + "…"
	}
	return string(r)
}
