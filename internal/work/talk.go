package work

import (
	"context"
	"errors"
	"strings"
)

// mailbox holds what the user says to a worker until its session takes it. It is
// guarded by the lock of its job.
type mailbox struct {
	words []said
	talk  bool          // the session stays open for more words
	shut  bool          // nothing is taken any more
	idle  bool          // the worker waits for words
	poke  chan struct{} // has something when words, or talk, changed
	hurry chan struct{} // has something when the present answer is to end for the words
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
	ring(j.poke)
	return nil
}

func ring(bell chan struct{}) {
	select {
	case bell <- struct{}{}:
	default:
	}
}

// next is what the user said to the worker while it gave its last answer. more is
// false when the session can end; then nothing is taken any more.
func (j *job) next(ctx context.Context, last Event) (words string, more bool) {
	waiting := false
	for {
		j.mu.Lock()
		all := j.words
		j.words, j.asked = nil, nil
		select {
		case <-j.hurry:
		default:
		}
		stay := j.talk && last.Kind == Finished && ctx.Err() == nil
		if len(all) == 0 && !stay || ctx.Err() != nil {
			j.words, j.shut = all, true
			j.mu.Unlock()
			j.shutBox()
			if waiting {
				j.step("talk", "The worker waits for your words", ActivityDone)
			}
			return "", false
		}
		j.idle = len(all) == 0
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
			return strings.Join(texts, "\n\n"), true
		}
		if !waiting {
			waiting = true
			j.step("talk", "The worker waits for your words", ActivityStarted)
		}
		select {
		case <-j.poke:
		case <-ctx.Done():
		}
	}
}

// shutBox takes no more words, and says of those that wait that they were not given.
func (j *job) shutBox() {
	j.mu.Lock()
	all := j.words
	j.words, j.shut, j.idle = nil, true, false
	j.mu.Unlock()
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
