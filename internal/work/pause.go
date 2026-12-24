package work

import (
	"context"
	"errors"
)

const (
	pausedWords = "You have paused it. It goes on when you say so."
	pausedStep  = "Paused by you"
)

// Pause holds a worker without ending it: what it does now is cut off, and its session
// stays open, so that Resume lets it go on with everything it knows. One that has not
// started yet does not start. Meanwhile it takes no place from other workers, and its
// time does not count. Words of Say wait until it goes on. Pausing it twice does
// nothing. When Marshal is closed, it ends as every worker does.
func (h *Head) Pause(run string) error { return h.pause(run, true) }

// Resume lets a paused worker go on at once, also when no place is free. One that is
// not paused is left alone.
func (h *Head) Resume(run string) error { return h.pause(run, false) }

// PauseAll pauses all workers that run or wait here, and says how many. Plans, reviews
// and tests go on.
func (h *Head) PauseAll() int { return h.pauseAll(true) }

// ResumeAll lets all paused workers go on, and says how many.
func (h *Head) ResumeAll() int { return h.pauseAll(false) }

func (h *Head) pauseAll(paused bool) (n int) {
	for _, j := range h.running() {
		if j.what == "build" && j.isPaused() != paused && h.pause(j.id, paused) == nil {
			n++
		}
	}
	return n
}

func (h *Head) pause(run string, paused bool) error {
	j := h.job(run)
	if j == nil || j.what != "build" {
		return errors.New(gone)
	}
	j.mu.Lock()
	if j.shut || j.ended {
		j.mu.Unlock()
		return errors.New(gone)
	}
	changed := j.paused != paused
	j.paused = paused
	if changed && paused {
		ring(j.hurry) // under the lock, as in Say
	}
	j.mu.Unlock()
	if !changed {
		return nil
	}
	state := ActivityDone
	if paused {
		state = ActivityStarted
	}
	j.step("pause", pausedStep, state)
	ring(j.poke)
	h.wake() // it may wait for its start
	return nil
}

func (j *job) isPaused() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.paused
}

// rest waits as long as a worker is paused. Its place is free meanwhile.
func (h *Head) rest(ctx context.Context, j *job) {
	if !j.isPaused() {
		return
	}
	h.mu.Lock()
	engine, placed := h.taken[j.id]
	delete(h.taken, j.id)
	h.mu.Unlock()
	h.wake()
	h.awake.Works(j.id, false)
	defer h.awake.Works(j.id, true)
	for j.isPaused() && ctx.Err() == nil {
		select {
		case <-j.poke:
		case <-ctx.Done():
		}
	}
	if placed {
		h.mu.Lock()
		h.taken[j.id] = engine
		h.mu.Unlock()
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.words) == 0 && !j.paused {
		select {
		case <-j.hurry: // it was for this pause
		default:
		}
	}
}
