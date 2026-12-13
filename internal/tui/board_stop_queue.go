package tui

import (
	"context"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The stop's action while a step still runs. A run can wait for the owner
// (a task escalated, the paused card offers "Enter retries it") while the
// Marshal is still collecting another task. Every command the stop runs
// (/marshal retry, reassign, resume, close) is refused while a step runs, so
// Enter used to fail each time with "a Marshal operation is already running;
// /stop first" — one refused retry and one error-log line per press,
// and a message that told the owner to stop the step in flight. Instead the
// first press queues the action once and says so; later presses change
// nothing; the step is never stopped; and the action runs when the step ends,
// if the Board still asks for it.

// queueStopWhileBusy queues commands, the stop's action, while a Marshal
// step runs, and reports whether it did; the caller runs them now otherwise.
func (w *Workspace) queueStopWhileBusy(stop runStop, commands []string) bool {
	m := w.marshalSession()
	m.mu.Lock()
	if !m.busy {
		m.mu.Unlock()
		return false
	}
	service, runID := m.service, m.runID
	if w.runtime != nil && service != nil && runID != "" && service.ActiveExecution(runID) != "" {
		handled := len(commands) > 0
		for _, command := range commands {
			if command == "continue" {
				continue
			}
			fields := strings.Fields(command)
			if len(fields) < 2 || fields[0] != "/marshal" || (fields[1] != "return" && fields[1] != "reassign" && fields[1] != "cancel" && fields[1] != "accept" && fields[1] != "resume") {
				handled = false
				break
			}
		}
		if handled {
			m.mu.Unlock()
			return false
		}
	}
	holder := m.currentBlockerLocked()
	m.nextStop = append([]string(nil), commands...)
	m.nextStopBinding = stop.binding
	m.mu.Unlock()
	receipt := marshal.RefusalReceipt{
		Code:         marshal.RefusalCodeBusy,
		Blocker:      holder,
		Effects:      marshal.EffectsNone,
		NextCommands: []string{"/marshal status", "/stop"},
		Message:      errMarshalBusy.Error(),
	}
	w.setOutputWithRefusal(stopQueuedAnswer(stop, commands, holder), false, receipt)
	return true
}

// stopQueuedAnswer is the one line a press shows while a step runs. It is the
// same line however often Enter is pressed.
func stopQueuedAnswer(stop runStop, commands []string, holder *marshal.OperationHolder) string {
	stop.commands = commands
	lead := "a step"
	if holder != nil && holder.ID != "" && holder.ID != "active" && holder.Title != "" && holder.Title != "Marshal operation" {
		lead = holder.Label()
	}
	return "The Marshal is finishing " + lead + ". When it ends, it will " + willText(stop) + " Nothing was stopped."
}

// queuedStopDrain is drainQueuedStop for marshalSession's onIdle, set in
// init: a direct call there would make an initialization cycle through
// boardStopHandle.
var queuedStopDrain func(*Workspace, context.Context)

func init() { queuedStopDrain = (*Workspace).drainQueuedStop }

// drainQueuedStop runs the stop's action queued while a step ran, once the
// step and the command lane are free. It runs only when the Board still shows
// a stop asking for the same commands; when the run moved on it is dropped
// with a plain note.
func (w *Workspace) drainQueuedStop(ctx context.Context) {
	m := w.marshalSession()
	m.mu.Lock()
	if m.busy || w.commandBusy.Load() || len(m.nextStop) == 0 {
		m.mu.Unlock()
		return
	}
	queued := m.nextStop
	binding := m.nextStopBinding
	m.nextStop = nil
	m.nextStopBinding = ""
	m.mu.Unlock()
	if stop, ok := w.currentStopFor(queued, binding); ok {
		w.actOnStop(ctx, stop)
		return
	}
	w.recordBoardCommandFailure("The run moved on while the Marshal finished its step, so the action you chose did not run. The Board shows what it needs now.")
}

// currentStopFor is the stop the Board shows now whose Enter runs commands:
// the paused card's choice or the inbox's stop entry.
func (w *Workspace) currentStopFor(commands []string, binding string) (runStop, bool) {
	p := w.marshalPanel()
	if p == nil {
		return runStop{}, false
	}
	same := func(s runStop) bool {
		c := s.commands
		if len(c) == 0 {
			c = []string{"continue"}
		}
		return slices.Equal(c, commands)
	}
	if z, ok := w.v2PauseNow(boardNow()); ok && !z.wait && binding == z.enter.binding && same(z.enter) {
		return z.enter, true
	}
	if s, ok := w.stopVisual(p).stopNotice(); ok && binding == "" && same(s) {
		return s, true
	}
	return runStop{}, false
}
