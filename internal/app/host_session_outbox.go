package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// SessionOutbox sends the messages of one conversation and keeps their
// receipts. It saves what it is about to do before it does it, so after a crash
// of the provider or of the host no message is sent twice and none is forgotten.
//
// When the outcome of an owner's message is lost, the message is uncertain and
// the conversation sends nothing more until the owner answers with Arrived or
// SendAgain. A lost notice of Marshal closes as interrupted and holds nothing:
// nobody has to be asked about it.
//
// There must be one SessionOutbox for a conversation. The caller checks who
// may send and answer.
type SessionOutbox struct {
	journal *hostlog.Store
	session string
	secrets []string
	step    func(string) // tests stop the host here

	mu sync.Mutex
	// newest is the newest provider process seen, ended the newest one known to
	// be gone.
	newest, ended uint64
	// inCall is the message a Send call is busy with, and lost says that its
	// process ended meanwhile. The call itself then decides what is true.
	inCall string
	lost   bool
	// unsaved is the outcome of a send that the journal did not take.
	unsaved *unsavedOutcome
}

type unsavedOutcome struct {
	id     string
	change hostlog.MessageChange
}

// OutboxMessage is one message to the agent.
type OutboxMessage struct {
	ID     string // of the request; the same ID never sends twice
	Text   string
	Notice bool // written by Marshal, not by the owner
}

// outboxRecord is the payload of a message record in the journal. The text is
// masked; the exact text stays in the receipt while it is needed.
type outboxRecord struct {
	From    string `json:"from,omitempty"` // "owner" or "marshal"
	Text    string `json:"text,omitempty"`
	Repeats string `json:"repeats,omitempty"`
	Failed  bool   `json:"failed,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

const (
	// outboxSaveTime bounds saving an outcome. It is separate from the caller's
	// time, because a client that leaves must not take the receipt with it.
	outboxSaveTime = 10 * time.Second
	outboxReason   = 500
)

// OpenSessionOutbox opens the outbox of a conversation. Whatever an earlier host
// left under way has no known outcome and is settled as lost. Messages that
// were saved and never sent are still in Open.
//
// secrets are values to mask in the journal besides the ones that are
// recognized.
func OpenSessionOutbox(ctx context.Context, journal *hostlog.Store, session string, secrets []string) (*SessionOutbox, error) {
	o := &SessionOutbox{journal: journal, session: session, secrets: secrets, step: func(string) {}}
	if _, _, err := journal.LoseMessage(ctx, session, math.MaxUint64, o.record(outboxRecord{Reason: "The Marshal host ended before the outcome was known."})); err != nil {
		return nil, err
	}
	return o, nil
}

// Open lists the messages that are not closed, oldest first.
func (o *SessionOutbox) Open(ctx context.Context) ([]hostlog.Receipt, error) {
	return o.journal.OpenReceipts(ctx, o.session)
}

// Prepare saves a message without sending it. It works while the conversation is
// held. The same message again returns its present receipt; the same ID with
// another text is refused with hostlog.ErrMessageConflict.
func (o *SessionOutbox) Prepare(ctx context.Context, m OutboxMessage) (hostlog.Receipt, error) {
	if strings.TrimSpace(m.Text) == "" {
		return hostlog.Receipt{}, fmt.Errorf("%w: a message needs text", hostlog.ErrInvalid)
	}
	receipt, err := o.journal.SaveMessage(ctx, o.session, hostlog.Message{
		ID: m.ID, Notice: m.Notice, Text: hostlog.Payload(m.Text), Record: o.intent(m.Text, m.Notice, ""),
	})
	o.step("prepared")
	return receipt, err
}

// Deliver sends a prepared message to the provider process with the given
// generation. Only the first call for a message sends it; every other one returns
// the receipt as it is.
//
// The receipt says what happened. While it is still an intent, nothing was sent
// and Deliver can be called again: the conversation is busy
// (hostlog.ErrMessageBusy, chattransport.ErrTurnBusy), is held
// (hostlog.ErrMessageHeld), the process is gone (chattransport.ErrNotRunning), or
// the caller left too early. Any other error comes from the provider or
// from saving the outcome, and the message must not be sent in another way. An
// outcome that could not be saved is settled as lost when the process ends.
func (o *SessionOutbox) Deliver(ctx context.Context, driver chattransport.SessionDriver, generation uint64, id string) (hostlog.Receipt, error) {
	receipt, claimed, err := o.claim(ctx, generation, id)
	if err != nil || !claimed {
		return receipt, err
	}
	o.step("claimed")
	// No lock is held here: the provider may need its events read before it
	// takes the message.
	sent := driver.Send(ctx, chattransport.Turn{ID: id, Text: string(receipt.Text), Owner: !receipt.Notice}, chattransport.Delivery{})
	o.step("sent")

	ctx, cancel := saveContext(ctx)
	defer cancel()
	o.mu.Lock()
	defer o.mu.Unlock()
	change := hostlog.MessageChange{To: hostlog.MessageAcknowledged}
	switch {
	case errors.Is(sent, chattransport.ErrRefused) && badTime(sent):
		change = o.change(hostlog.MessageIntent, sent.Error())
	case errors.Is(sent, chattransport.ErrRefused):
		change = o.change(hostlog.MessageRefused, sent.Error())
	case sent != nil:
		change = o.change(hostlog.MessageUncertain, sent.Error())
	case o.lost:
		change = o.change(hostlog.MessageUncertain, "The provider ended before it finished the message.")
	}
	receipt, _, err = o.journal.MoveMessage(ctx, id, change)
	if errors.Is(err, hostlog.ErrMessageState) {
		err = nil // the provider finished the turn before the call returned
	}
	if err != nil && !o.lost {
		o.unsaved = &unsavedOutcome{id, change}
	}
	if err != nil && o.lost {
		// The message is still marked as sending. Let the next look at this
		// process, or the next process, settle it.
		o.ended = generation - 1
	}
	o.inCall, o.lost = "", false
	o.step("settled")
	return receipt, errors.Join(o.maskError(sent), err)
}

// saveUnsaved saves the outcome that Deliver could not save, so that a journal
// that was full or busy for a moment does not stop the conversation.
func (o *SessionOutbox) saveUnsaved(ctx context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.unsaved == nil {
		return nil
	}
	ctx, cancel := saveContext(ctx)
	defer cancel()
	_, _, err := o.journal.MoveMessage(ctx, o.unsaved.id, o.unsaved.change)
	if err != nil && !errors.Is(err, hostlog.ErrMessageState) {
		return err
	}
	o.unsaved = nil // saved, or its turn or its process has ended meanwhile
	return nil
}

func (o *SessionOutbox) hasUnsaved() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.unsaved != nil
}

// badTime reports a refusal that says nothing about the message itself: the
// process is gone or busy, or the caller left.
func badTime(err error) bool {
	for _, reason := range []error{
		chattransport.ErrNotRunning, chattransport.ErrDriverClosed, chattransport.ErrTurnBusy,
		context.Canceled, context.DeadlineExceeded,
	} {
		if errors.Is(err, reason) {
			return true
		}
	}
	return false
}

// claim makes this call the one that sends the message.
func (o *SessionOutbox) claim(ctx context.Context, generation uint64, id string) (hostlog.Receipt, bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	receipt, err := o.receipt(ctx, id)
	if err != nil || receipt.State != hostlog.MessageIntent {
		return receipt, false, err
	}
	if err := o.meet(ctx, generation); err != nil {
		return receipt, false, err
	}
	if generation < o.newest || generation <= o.ended {
		return receipt, false, fmt.Errorf("process %d of this conversation is gone: %w", generation, chattransport.ErrNotRunning)
	}
	receipt, claimed, err := o.journal.MoveMessage(ctx, id, hostlog.MessageChange{To: hostlog.MessageSending, Generation: generation})
	if claimed {
		o.inCall, o.lost = id, false
	}
	return receipt, claimed, err
}

// Observe applies what the driver reports: the end of a turn and the end of the
// process. Everything else is ignored, and so is every event of an older
// process. If saving fails, call it again with the same observation.
func (o *SessionOutbox) Observe(ctx context.Context, seen chattransport.Observation) error {
	if seen.Event == nil {
		return nil
	}
	ctx, cancel := saveContext(ctx)
	defer cancel()
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.meet(ctx, seen.Generation); err != nil {
		return err
	}
	if seen.Generation < o.newest {
		return nil
	}
	switch seen.Event.Kind {
	case chattransport.EventExit:
		return o.lose(ctx, seen.Generation, "The provider ended before it finished the message.")
	case chattransport.EventResult:
		return o.complete(ctx, seen)
	}
	return nil
}

func (o *SessionOutbox) complete(ctx context.Context, seen chattransport.Observation) error {
	if seen.Turn == "" {
		return nil
	}
	receipt, err := o.receipt(ctx, string(seen.Turn))
	if errors.Is(err, hostlog.ErrNoMessage) {
		return nil // a turn the provider or somebody else started
	}
	// A message that is uncertain stays so, whatever comes late.
	if err != nil || receipt.Generation != seen.Generation ||
		(receipt.State != hostlog.MessageSending && receipt.State != hostlog.MessageAcknowledged) {
		return err
	}
	change := hostlog.MessageChange{To: hostlog.MessageCompleted}
	if seen.Event.IsError {
		change = o.change(hostlog.MessageCompleted, seen.Event.Text)
		change.Failed = true
	}
	_, _, err = o.journal.MoveMessage(ctx, receipt.ID, change)
	o.step("completed")
	return err
}

// Cut closes a message that the agent had taken and was still answering, because
// Marshal ends its process now. Like a turn that the owner stops, it is over
// without an answer, so nobody is asked whether it arrived. A message whose
// arrival is not known yet stays under way and is settled as lost.
func (o *SessionOutbox) Cut(ctx context.Context, id, reason string) error {
	ctx, cancel := saveContext(ctx)
	defer cancel()
	o.mu.Lock()
	defer o.mu.Unlock()
	receipt, err := o.receipt(ctx, id)
	if err != nil || receipt.State != hostlog.MessageAcknowledged {
		return err
	}
	change := o.change(hostlog.MessageCompleted, reason)
	change.Failed = true
	_, _, err = o.journal.MoveMessage(ctx, id, change)
	return err
}

// Ended says that the process with this generation, and every older one, is
// gone. Call it when the driver's event stream closes and before Resume.
func (o *SessionOutbox) Ended(ctx context.Context, generation uint64) error {
	ctx, cancel := saveContext(ctx)
	defer cancel()
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.lose(ctx, generation, "The provider ended before it finished the message.")
}

// Withdraw takes back a message that was not sent yet.
func (o *SessionOutbox) Withdraw(ctx context.Context, id string) (hostlog.Receipt, error) {
	return o.move(ctx, id, hostlog.MessageWithdrawn)
}

// Arrived is the owner's answer that an uncertain message did arrive.
func (o *SessionOutbox) Arrived(ctx context.Context, id string) (hostlog.Receipt, error) {
	return o.move(ctx, id, hostlog.MessageArrived)
}

func (o *SessionOutbox) move(ctx context.Context, id string, to hostlog.MessageState) (hostlog.Receipt, error) {
	if receipt, err := o.receipt(ctx, id); err != nil {
		return receipt, err
	}
	receipt, _, err := o.journal.MoveMessage(ctx, id, hostlog.MessageChange{To: to})
	return receipt, err
}

// SendAgain is the owner's answer that an uncertain message has to be sent
// again. It closes the message and prepares its text as the new message newID,
// which Deliver then sends.
func (o *SessionOutbox) SendAgain(ctx context.Context, id, newID string) (hostlog.Receipt, error) {
	old, err := o.receipt(ctx, id)
	if err != nil {
		return hostlog.Receipt{}, err
	}
	receipt, err := o.journal.RepeatMessage(ctx, id, newID, o.intent(string(old.Text), old.Notice, id))
	o.step("repeated")
	return receipt, err
}

// receipt finds a message of this conversation.
func (o *SessionOutbox) receipt(ctx context.Context, id string) (hostlog.Receipt, error) {
	receipt, err := o.journal.Receipt(ctx, id)
	if err == nil && receipt.Session != o.session {
		return hostlog.Receipt{}, hostlog.ErrNoMessage
	}
	return receipt, err
}

// meet notes a newer process. The ones before it are gone.
func (o *SessionOutbox) meet(ctx context.Context, generation uint64) error {
	if generation <= o.newest {
		return nil
	}
	if err := o.lose(ctx, generation-1, "The provider was started again before it finished the message."); err != nil {
		return err
	}
	o.newest = generation
	return nil
}

func (o *SessionOutbox) lose(ctx context.Context, through uint64, reason string) error {
	if through <= o.ended {
		return nil
	}
	// One message at most is under way, so there is no second one to look for.
	if o.inCall != "" {
		o.lost = true
	} else if _, _, err := o.journal.LoseMessage(ctx, o.session, through, o.record(outboxRecord{Reason: reason})); err != nil {
		return err
	}
	o.ended = through
	return nil
}

func (o *SessionOutbox) change(to hostlog.MessageState, reason string) hostlog.MessageChange {
	return hostlog.MessageChange{To: to, Record: o.record(outboxRecord{
		Failed: to == hostlog.MessageCompleted, Reason: boundedRedacted(o.mask(reason), outboxReason),
	})}
}

func (o *SessionOutbox) intent(text string, notice bool, repeats string) hostlog.Payload {
	from := "owner"
	if notice {
		from = "marshal"
	}
	return o.record(outboxRecord{From: from, Text: o.mask(text), Repeats: repeats})
}

func (o *SessionOutbox) record(r outboxRecord) hostlog.Payload {
	payload, _ := json.Marshal(r) // strings and a bool always encode
	return payload
}

// mask does what the chat already does with the text it keeps.
func (o *SessionOutbox) mask(text string) string {
	return redaction.RedactAll(redaction.RedactContent(constitution.HideMarshalProtocol(text), o.secrets))
}

// maskError hides secrets in a provider's error and keeps its type.
func (o *SessionOutbox) maskError(err error) error {
	if err == nil {
		return nil
	}
	return &providerError{text: o.mask(redactWorkerDiagnostic(err.Error())), cause: err}
}

func saveContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), outboxSaveTime)
}
