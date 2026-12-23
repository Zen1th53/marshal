package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

// SessionQueue holds the messages of one conversation while the agent works.
// They go out in order, one turn at a time, and the owner can edit or remove
// each of them until it is sent.
//
// Nothing overtakes the queue by itself. SendNow is a separate request of the
// owner, and it adds to the running turn only where the provider can do that.
// Marshal never interrupts the agent to send a message.
//
// Once a conversation has a queue, everything it sends goes through it: the
// outbox alone does not know about additions to a turn, so it would not wait for
// an uncertain one. Observations still go to SessionOutbox.Observe and Ended.
// The caller checks who may send, change and answer.
type SessionQueue struct {
	outbox *SessionOutbox
	step   func(string) // tests stop the host here
	// unsaved means that the outcome of an addition could not be saved.
	unsaved atomic.Bool
}

// queueRecordSpare is room in a record for everything but the message's text.
const queueRecordSpare = 512

// OpenSessionQueue opens the queue of the outbox's conversation. What waited in an
// earlier host still waits. An addition that host was sending is uncertain.
func OpenSessionQueue(ctx context.Context, outbox *SessionOutbox) (*SessionQueue, error) {
	q := &SessionQueue{outbox: outbox, step: func(string) {}}
	if err := q.loseSteer(ctx, "The Marshal host ended before the outcome was known."); err != nil {
		return nil, err
	}
	return q, nil
}

func (q *SessionQueue) loseSteer(ctx context.Context, reason string) error {
	return q.outbox.journal.LoseSteer(ctx, q.outbox.session, q.outbox.record(outboxRecord{Reason: reason}))
}

// Open lists the messages that are not closed, in order: waiting, under way,
// refused and uncertain ones. Their text is not masked.
func (q *SessionQueue) Open(ctx context.Context) ([]hostlog.QueuedMessage, error) {
	return q.outbox.journal.OpenQueued(ctx, q.outbox.session)
}

// Add puts a message at the end. The same message again returns it as it is
// now. It is refused with hostlog.ErrQueueFull when too many wait, and with
// hostlog.ErrMessageConflict when its ID belongs to another message.
func (q *SessionQueue) Add(ctx context.Context, m OutboxMessage) (hostlog.QueuedMessage, error) {
	if err := q.check(m.Text, m.Notice); err != nil {
		return hostlog.QueuedMessage{}, err
	}
	return q.outbox.journal.AddQueued(ctx, q.outbox.session, m.ID, m.Notice, hostlog.Payload(m.Text))
}

// Edit changes a message that was not sent yet, or one the provider refused,
// which then waits again. revision is the one the owner saw.
func (q *SessionQueue) Edit(ctx context.Context, id string, revision uint64, text string) (hostlog.QueuedMessage, error) {
	if err := q.check(text, false); err != nil {
		return hostlog.QueuedMessage{}, err
	}
	return q.outbox.journal.EditQueued(ctx, q.outbox.session, id, revision, hostlog.Payload(text))
}

// Move swaps the two neighbours the owner saw.
func (q *SessionQueue) Move(ctx context.Context, first, second hostlog.QueuedMessage) error {
	_, err := q.outbox.journal.MoveQueued(ctx, q.outbox.session, first.ID, second.ID, first.Revision, second.Revision)
	return err
}

// Remove takes back a message that was not sent yet.
func (q *SessionQueue) Remove(ctx context.Context, id string, revision uint64) (hostlog.QueuedMessage, error) {
	return q.outbox.journal.RemoveQueued(ctx, q.outbox.session, id, revision)
}

// check refuses at once what could not be recorded when its turn comes; it would
// hold up everything behind it.
func (q *SessionQueue) check(text string, notice bool) error {
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("%w: a message needs text", hostlog.ErrInvalid)
	}
	if len(q.outbox.intent(text, notice, "")) > hostlog.MaxPayload-queueRecordSpare {
		return fmt.Errorf("%w: the message is too long", hostlog.ErrInvalid)
	}
	return nil
}

// Next sends the first waiting message as a new turn. The error is
// hostlog.ErrNoMessage when nothing waits, hostlog.ErrMessageBusy while a turn
// runs, and hostlog.ErrMessageHeld while the owner has to answer for an
// uncertain message.
//
// The state of the returned message says what happened. As long as it is
// hostlog.MessageIntent, nothing was sent and it still waits: the provider could
// not take it now, or the owner changed, removed or stopped it first. The
// caller must not call Next again at once after an error.
func (q *SessionQueue) Next(ctx context.Context, driver chattransport.SessionDriver, generation uint64) (hostlog.QueuedMessage, error) {
	return q.send(ctx, driver, generation, hostlog.Take{})
}

// SendNow sends one waiting message before the others, also a held one. If a
// turn is running and the driver can steer, the message is added to that turn;
// its Turn then says so. If the driver cannot, or the message is a notice of
// Marshal, the error is hostlog.ErrMessageBusy and nothing changes. Otherwise it
// is like Next.
//
// An addition that the provider certainly did not get waits again at its place.
// One with an unknown outcome is uncertain, also when its turn is lost, and is
// never sent again without the owner's answer.
func (q *SessionQueue) SendNow(ctx context.Context, driver chattransport.SessionDriver, generation uint64, id string, revision uint64) (hostlog.QueuedMessage, error) {
	if id == "" {
		return hostlog.QueuedMessage{}, hostlog.ErrNoMessage
	}
	return q.send(ctx, driver, generation, hostlog.Take{ID: id, Revision: revision, Steer: driver.Capabilities().Steer})
}

func (q *SessionQueue) send(ctx context.Context, driver chattransport.SessionDriver, generation uint64, take hostlog.Take) (hostlog.QueuedMessage, error) {
	if q.unsaved.Load() {
		if err := q.loseSteer(ctx, "The outcome could not be saved."); err != nil {
			return hostlog.QueuedMessage{}, err
		}
		q.unsaved.Store(false)
	}
	m, err := q.outbox.journal.TakeQueued(ctx, q.outbox.session, take, q.record)
	if err != nil {
		return hostlog.QueuedMessage{}, err
	}
	q.step("taken")
	if m.Turn != "" {
		return q.steer(ctx, driver, m)
	}
	_, sent := q.outbox.Deliver(ctx, driver, generation, m.Message)
	if errors.Is(sent, hostlog.ErrMessageState) {
		sent = nil // the owner was faster; the message below says what is true now
	}
	q.step("delivered")

	ctx, cancel := saveContext(ctx)
	defer cancel()
	message := m.Message
	m, err = q.outbox.journal.Queued(ctx, q.outbox.session, m.ID)
	if err == nil && m.Held && m.Message == message && m.State == hostlog.MessageAcknowledged {
		// The owner stopped the agent while the message was on its way. Stop
		// could not interrupt a turn that had not begun.
		err = q.interrupt(ctx, driver, message)
		if errors.Is(err, chattransport.ErrUnsupported) {
			err = nil // Stop already said so
		}
	}
	return m, errors.Join(sent, err)
}

func (q *SessionQueue) steer(ctx context.Context, driver chattransport.SessionDriver, m hostlog.QueuedMessage) (hostlog.QueuedMessage, error) {
	sent := driver.Send(ctx, chattransport.Turn{ID: m.Message, Text: string(m.Text), Owner: !m.Notice},
		chattransport.Delivery{Steer: chattransport.TurnID(m.Turn)})
	q.step("steered")
	ctx, cancel := saveContext(ctx)
	defer cancel()
	change := hostlog.MessageChange{To: hostlog.MessageAcknowledged}
	switch {
	case errors.Is(sent, chattransport.ErrRefused):
		// The turn has ended or takes no additions. That says nothing about
		// the message, which can still have a turn of its own.
		change = q.outbox.change(hostlog.MessageIntent, sent.Error())
	case sent != nil:
		change = q.outbox.change(hostlog.MessageUncertain, sent.Error())
	}
	settled, err := q.outbox.journal.SettleSteer(ctx, q.outbox.session, m.ID, change.To, change.Record)
	if err != nil {
		q.unsaved.Store(true)
		settled = m
	}
	q.step("settled")
	return settled, errors.Join(q.outbox.maskError(sent), err)
}

// Stop holds every message that waits now and then interrupts the running turn.
// The held ones wait for Continue or SendNow, also after a restart. What the
// owner writes afterwards is not held. If the driver cannot interrupt, the
// messages are held and the error is chattransport.ErrUnsupported.
func (q *SessionQueue) Stop(ctx context.Context, driver chattransport.SessionDriver) error {
	running, found, err := q.outbox.journal.StopQueue(ctx, q.outbox.session)
	if err != nil || !found {
		return err
	}
	q.step("stopped")
	return q.interrupt(ctx, driver, running.ID)
}

// Hold holds every message that waits now, as Stop does, without a word to the
// agent. It is for a conversation that the owner leaves.
func (q *SessionQueue) Hold(ctx context.Context) error {
	_, _, err := q.outbox.journal.StopQueue(ctx, q.outbox.session)
	return err
}

// interrupt names the turn, so it never hits a later one.
func (q *SessionQueue) interrupt(ctx context.Context, driver chattransport.SessionDriver, turn string) error {
	err := driver.Interrupt(ctx, chattransport.TurnID(turn))
	if errors.Is(err, chattransport.ErrRefused) && errors.Is(err, chattransport.ErrNotRunning) {
		return nil
	}
	return q.outbox.maskError(err)
}

// Continue lets the held messages wait for their turn again.
func (q *SessionQueue) Continue(ctx context.Context) error {
	return q.outbox.journal.ContinueQueue(ctx, q.outbox.session)
}

// Arrived is the owner's answer that an uncertain message did arrive. message is
// the ID it was sent under (QueuedMessage.Message).
func (q *SessionQueue) Arrived(ctx context.Context, message string) error {
	_, err := q.outbox.journal.SteerArrived(ctx, q.outbox.session, message)
	if errors.Is(err, hostlog.ErrNoMessage) {
		_, err = q.outbox.Arrived(ctx, message)
	}
	return err
}

// SendAgain is the owner's answer that an uncertain message has to be sent
// again. Its text becomes the new message newID, first in the queue.
func (q *SessionQueue) SendAgain(ctx context.Context, message, newID string) (hostlog.QueuedMessage, error) {
	return q.outbox.journal.RepeatQueued(ctx, q.outbox.session, message, newID, q.record)
}

// record is what the journal says about a message that is sent.
func (q *SessionQueue) record(m hostlog.QueuedMessage) hostlog.Payload {
	return q.outbox.intent(string(m.Text), m.Notice, m.Repeats)
}
