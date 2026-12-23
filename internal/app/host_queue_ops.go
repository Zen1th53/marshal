package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
)

// The owner's changes to the messages of a conversation that are not settled:
// edit, remove, send now, let held ones go on, and the answer to "did this
// arrive?". The journal decides, so the first of two answers counts wherever
// they come from, and every client reads the queue again afterwards.

var (
	errQueueAnswered = errors.New("this message was already settled; look at the conversation again")
	errQueueMasked   = errors.New("this message has parts that are hidden here, and saving it would lose them; edit it in the terminal that runs Marshal's host, or remove it and write it again")
	errQueueChanged  = errors.New("the waiting messages changed meanwhile; look at them again")
	errQueueBusy     = errors.New("the agent is still working and takes no message in between; this one waits for its turn")
	errQueueStopped  = errors.New("this conversation is not running now; open it first, the message is kept")
)

func init() {
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.MoveQueued) (control.SessionReply, error) {
		return h.Sessions().change(ctx, c.Session, op.Second, func(q *hostQueue, second hostlog.QueuedMessage) error {
			first, err := q.find(ctx, op.First)
			if err != nil {
				return err
			}
			if first.Revision != op.FirstRevision || second.Revision != op.SecondRevision {
				return hostlog.ErrQueueChanged
			}
			return q.Move(ctx, first, second)
		})
	})
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.EditQueued) (control.SessionReply, error) {
		return h.Sessions().change(ctx, c.Session, op.Message, func(q *hostQueue, m hostlog.QueuedMessage) error {
			// The client had only the masked text, so this holds whatever it sends.
			if h.Sessions().messageOnWire(c.Session, m).Masked {
				return fmt.Errorf("%w: %w", model.ErrPolicyDenied, errQueueMasked)
			}
			_, err := q.Edit(ctx, m.ID, op.Revision, op.Text)
			return err
		})
	})
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.RemoveQueued) (control.SessionReply, error) {
		return h.Sessions().change(ctx, c.Session, op.Message, func(q *hostQueue, m hostlog.QueuedMessage) error {
			_, err := q.Remove(ctx, m.ID, op.Revision)
			return err
		})
	})
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.SendQueuedNow) (control.SessionReply, error) {
		return h.Sessions().change(ctx, c.Session, op.Message, func(q *hostQueue, m hostlog.QueuedMessage) error {
			if q.running == nil {
				return errQueueStopped
			}
			sent, err := q.running.SendNow(ctx, m.ID, op.Revision)
			if err != nil && sent.State != "" && sent.State != hostlog.MessageIntent {
				// It left, and its state says how far it got. An error here
				// would invite a second try.
				return nil
			}
			return err
		})
	})
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.MessageArrived) (control.SessionReply, error) {
		return h.Sessions().change(ctx, c.Session, op.Message, func(q *hostQueue, m hostlog.QueuedMessage) error {
			if m.Notice {
				return hostlog.ErrMessageState
			}
			if q.running != nil {
				return q.running.Arrived(ctx, m.Message)
			}
			return q.Arrived(ctx, m.Message)
		})
	})
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.SendMessageAgain) (control.SessionReply, error) {
		return h.Sessions().change(ctx, c.Session, op.Message, func(q *hostQueue, m hostlog.QueuedMessage) error {
			if m.Notice {
				return hostlog.ErrMessageState
			}
			if q.running == nil {
				return errQueueStopped
			}
			again, err := q.running.SendAgain(ctx, m.Message, string(op.NewID))
			q.answer = again.ID
			return err
		})
	})
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.ContinueQueue) (control.SessionReply, error) {
		s := h.Sessions()
		err := s.withQueue(ctx, c.Session, func(q *hostQueue) error {
			seen := map[control.Ref]bool{}
			for _, id := range op.Held {
				seen[id] = true
			}
			return q.outbox.journal.ContinueQueueSeen(ctx, c.Session, func(id string) bool { return seen[journalRef(id)] })
		})
		if err != nil {
			return control.SessionReply{}, queueError(err)
		}
		queue, err := s.waiting(ctx, c.Session)
		if err != nil {
			return control.SessionReply{}, hostSessionError(err)
		}
		return control.SessionReply{Queue: queue}, nil
	})
}

// hostQueue is the queue of a conversation for one change. running is nil when
// this host does not run the conversation. What only changes the journal works
// then too, so a card that the page still shows can be answered.
type hostQueue struct {
	*SessionQueue
	running *HostSession
	answer  string // the message to reply with, when it is another one
}

// withQueue carries out one change of the owner. A change can let the next
// message go, so the conversation looks again afterwards.
func (s *HostSessions) withQueue(ctx context.Context, id string, do func(*hostQueue) error) error {
	if _, err := s.readable(ctx, id); err != nil {
		return err
	}
	running, err := s.Session(id)
	if err != nil {
		// Nobody opens it while the change is made.
		s.launch.Lock()
		defer s.launch.Unlock()
		running, err = s.Session(id)
	}
	if err == nil {
		if err := do(&hostQueue{SessionQueue: running.queue, running: running}); err != nil {
			return err
		}
		running.want(true)
		return nil
	}
	journal, err := s.readable(ctx, id)
	if err != nil {
		return err
	}
	// What an earlier host left under way has no known outcome.
	outbox, err := OpenSessionOutbox(ctx, journal, id, nil)
	if err != nil {
		return err
	}
	queue, err := OpenSessionQueue(ctx, outbox)
	if err != nil {
		return err
	}
	return do(&hostQueue{SessionQueue: queue})
}

// change carries out one change of one message and replies with what it is now.
func (s *HostSessions) change(ctx context.Context, id string, message control.Ref, do func(*hostQueue, hostlog.QueuedMessage) error) (control.SessionReply, error) {
	var now control.QueuedMessage
	err := s.withQueue(ctx, id, func(q *hostQueue) error {
		m, err := q.find(ctx, message)
		if err != nil {
			return err
		}
		q.answer = m.ID
		if err := do(q, m); err != nil {
			return err
		}
		if m, err = q.outbox.journal.Queued(ctx, id, q.answer); err != nil {
			return err
		}
		now = s.messageOnWire(id, m)
		return nil
	})
	if err != nil {
		return control.SessionReply{}, queueError(err)
	}
	return control.SessionReply{Message: &now}, nil
}

// find returns the message that a client names, also a settled one, so that a
// repeated answer finds what became of it.
func (q *hostQueue) find(ctx context.Context, message control.Ref) (hostlog.QueuedMessage, error) {
	open, err := q.Open(ctx)
	if err != nil {
		return hostlog.QueuedMessage{}, err
	}
	for _, m := range open {
		if journalRef(m.ID) == message {
			return m, nil
		}
	}
	return q.outbox.journal.Queued(ctx, q.outbox.session, string(message))
}

// queueError words a refusal for the owner.
func queueError(err error) error {
	for _, known := range []struct{ cause, kind, say error }{
		{errQueueStopped, model.ErrUnavailable, errQueueStopped},
		{hostlog.ErrMessageState, model.ErrConflict, errQueueAnswered},
		{hostlog.ErrQueueChanged, model.ErrConflict, errQueueChanged},
		{hostlog.ErrMessageBusy, model.ErrConflict, errQueueBusy},
	} {
		if errors.Is(err, known.cause) {
			return fmt.Errorf("%w: %w", known.kind, known.say)
		}
	}
	return hostSessionError(err)
}

// ExactWaiting returns the text of a waiting message word for word, with its
// revision, for an editor in the host's own process. ctx carries the owner's
// identity. This text never goes over the wire; a client there gets it masked.
func (h *ExecutionHost) ExactWaiting(ctx context.Context, conversation string, message control.Ref) (text string, revision uint64, err error) {
	if _, err := h.runtime.decisionOwner(ctx); err != nil {
		return "", 0, h.maskSessionError(err)
	}
	journal, err := h.Sessions().readable(ctx, conversation)
	if err != nil {
		return "", 0, h.maskSessionError(hostSessionError(err))
	}
	open, err := journal.OpenQueued(ctx, conversation)
	if err != nil {
		return "", 0, h.maskSessionError(hostSessionError(err))
	}
	for _, m := range open {
		if journalRef(m.ID) == message {
			return string(m.Text), m.Revision, nil
		}
	}
	return "", 0, h.maskSessionError(queueError(hostlog.ErrMessageState))
}

// EditExactWaiting saves what the owner made of the text of ExactWaiting.
func (h *ExecutionHost) EditExactWaiting(ctx context.Context, conversation string, message control.Ref, revision uint64, text string) error {
	if _, err := h.runtime.decisionOwner(ctx); err != nil {
		return h.maskSessionError(err)
	}
	_, err := h.Sessions().change(ctx, conversation, message, func(q *hostQueue, m hostlog.QueuedMessage) error {
		_, err := q.Edit(ctx, m.ID, revision, text)
		return err
	})
	if err != nil {
		return h.maskSessionError(err)
	}
	h.hub.Publish(conversation, 0)
	return nil
}
