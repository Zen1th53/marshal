package hostlog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
)

// MessageState is how far a message to the provider got. Every change of state
// is saved together with one journal record, before anyone acts on it.
//
//	intent -> sending -> acknowledged -> completed
//
// A lost send or a missing result leads to uncertain. Nothing leaves uncertain
// by itself: the owner says that the message arrived, or sends it again as a
// new message. A lost notice of Marshal closes as interrupted instead.
type MessageState string

const (
	// MessageIntent: saved, and nothing was sent yet.
	MessageIntent MessageState = "intent"
	// MessageSending: the provider may get it from now on.
	MessageSending MessageState = "sending"
	// MessageAcknowledged: the send finished without an error.
	MessageAcknowledged MessageState = "acknowledged"
	// MessageCompleted: the provider reported the end of the turn.
	MessageCompleted MessageState = "completed"
	// MessageUncertain: nobody knows whether the provider got or finished it.
	MessageUncertain MessageState = "uncertain"
	// MessageRefused: it was refused, and nothing reached the provider.
	MessageRefused MessageState = "refused"
	// MessageWithdrawn: taken back before it was sent.
	MessageWithdrawn MessageState = "withdrawn"
	// MessageInterrupted: a notice of Marshal whose outcome was lost.
	MessageInterrupted MessageState = "interrupted"
	// MessageArrived: it was uncertain and the owner said that it arrived.
	MessageArrived MessageState = "arrived"
	// MessageResent: it was uncertain and the owner sent it again.
	MessageResent MessageState = "resent"
)

// messageMoves lists what MoveMessage may do. Only RepeatMessage leads to
// resent.
var messageMoves = map[MessageState][]MessageState{
	MessageIntent: {MessageSending, MessageWithdrawn},
	// The result of a short turn can be known before the send returns. Back to
	// intent only when it is certain that nothing reached the provider.
	MessageSending:      {MessageIntent, MessageAcknowledged, MessageCompleted, MessageRefused, MessageUncertain, MessageInterrupted},
	MessageAcknowledged: {MessageCompleted, MessageUncertain, MessageInterrupted},
	MessageUncertain:    {MessageArrived},
}

// Open reports whether the message still waits for something.
func (m MessageState) Open() bool { return m == MessageUncertain || len(messageMoves[m]) > 0 }

// MessageRecordKind is the Kind of the record that reports a state. Its Turn is
// the message ID.
func MessageRecordKind(state MessageState) string { return "message." + string(state) }

var (
	// ErrNoMessage means no message has this ID.
	ErrNoMessage = errors.New("the host journal has no such message")
	// ErrMessageConflict means the ID already belongs to another message.
	ErrMessageConflict = errors.New("the message ID already belongs to another message")
	// ErrMessageState means the message cannot go from its state to the asked one.
	ErrMessageState = errors.New("the message is no longer in a state that allows this")
	// ErrMessageBusy means another message of the session is being worked on.
	ErrMessageBusy = errors.New("another message of this session is not finished")
	// ErrMessageHeld means the owner has to answer an uncertain message first.
	ErrMessageHeld = errors.New("an earlier message may not have arrived, and the owner has to answer that first")
)

// Message is a new message to the provider.
type Message struct {
	// ID is unique in the journal. It is also the ID of the request to send it.
	ID string
	// Notice marks a message of Marshal itself. Everything else is the owner's.
	Notice bool
	// Text is what the provider gets, unmasked. It is kept in the receipt only
	// while it can still be needed, and is never part of a record.
	Text Payload
	// Record is the payload of the journal record, already masked.
	Record Payload
}

// Receipt is the saved state of a message. It outlives the records it was
// reported in, so an ID is never used twice, even after a Cut.
type Receipt struct {
	ID      string
	Session string
	Notice  bool
	State   MessageState
	// Generation is the provider process the message was sent to, 0 before that.
	Generation uint64
	// Failed means the provider ended the turn with an error.
	Failed bool
	// Repeats names the uncertain message this one was sent again for, and
	// RepeatedBy the message that was sent again for this one.
	Repeats, RepeatedBy string
	// FirstSeq and LastSeq number the records of the intent and of the state.
	FirstSeq, LastSeq uint64
	// Text is empty once the message is closed.
	Text Payload
}

// MessageChange is one step of a message.
type MessageChange struct {
	To MessageState
	// Generation is the process it goes to, for MessageSending.
	Generation uint64
	// Failed belongs to MessageCompleted.
	Failed bool
	// Record is the payload of the journal record, already masked.
	Record Payload
}

// The table is made with the first message. The index lets at most one message
// of a session be under way or uncertain, whatever the code above it does.
const createReceipts = `
CREATE TABLE IF NOT EXISTS receipts (
	id          TEXT PRIMARY KEY,
	session     TEXT NOT NULL,
	notice      INTEGER NOT NULL,
	digest      TEXT NOT NULL,
	state       TEXT NOT NULL,
	generation  INTEGER NOT NULL DEFAULT 0,
	failed      INTEGER NOT NULL DEFAULT 0,
	repeats     TEXT NOT NULL DEFAULT '',
	repeated_by TEXT NOT NULL DEFAULT '',
	first_seq   INTEGER NOT NULL,
	last_seq    INTEGER NOT NULL,
	text        BLOB,
	CHECK (notice = 0 OR state != 'uncertain'),
	CHECK ((text IS NULL) = (state NOT IN ('intent', 'sending', 'acknowledged', 'uncertain')))
) STRICT;
CREATE UNIQUE INDEX IF NOT EXISTS receipts_under_way ON receipts (session)
	WHERE state IN ('sending', 'acknowledged', 'uncertain');
CREATE INDEX IF NOT EXISTS receipts_open ON receipts (session, first_seq)
	WHERE text IS NOT NULL;`

const receiptColumns = "id, session, notice, digest, state, generation, failed, repeats, repeated_by, first_seq, last_seq, text"

// SaveMessage records the intent to send a message. Nothing may be sent before
// it returns. The same message again returns its present receipt and changes
// nothing; the same ID with anything else is refused with ErrMessageConflict.
func (s *Store) SaveMessage(ctx context.Context, session string, m Message) (Receipt, error) {
	ctx = beginning(ctx)
	var receipt Receipt
	err := s.writeReceipts(ctx, func(tx *sql.Tx) (err error) {
		receipt, err = s.saveMessage(ctx, tx, session, m, "")
		return err
	})
	if err != nil {
		return Receipt{}, fmt.Errorf("save a message in the host journal: %w", err)
	}
	return receipt, nil
}

func (s *Store) saveMessage(ctx context.Context, tx *sql.Tx, session string, m Message, repeats string) (Receipt, error) {
	if err := errors.Join(checkText("session", session, maxID, false), checkText("message ID", m.ID, maxID, false)); err != nil {
		return Receipt{}, err
	}
	if len(m.Text) == 0 || len(m.Text) > MaxPayload {
		return Receipt{}, fmt.Errorf("%w: a message takes 1 to %d bytes, not %d", ErrInvalid, MaxPayload, len(m.Text))
	}
	digest := messageDigest(session, m.Notice, m.Text)
	old, oldDigest, err := findReceipt(ctx, tx, m.ID)
	if err == nil {
		if oldDigest != digest {
			return Receipt{}, fmt.Errorf("%w: %s", ErrMessageConflict, m.ID)
		}
		return old, nil
	}
	if !errors.Is(err, ErrNoMessage) {
		return Receipt{}, err
	}
	seq, err := s.recordMessage(ctx, tx, session, m.ID, 0, MessageIntent, m.Record)
	if err != nil {
		return Receipt{}, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO receipts (id, session, notice, digest, state, repeats, first_seq, last_seq, text)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, session, m.Notice, digest, MessageIntent, repeats, seq, seq, blob(m.Text)); err != nil {
		return Receipt{}, err
	}
	s.step("save receipt")
	return Receipt{
		ID: m.ID, Session: session, Notice: m.Notice, State: MessageIntent, Repeats: repeats,
		FirstSeq: seq, LastSeq: seq, Text: append(Payload{}, m.Text...),
	}, nil
}

// MoveMessage changes the state of a message. It reports false, without an
// error, when the message is in that state already; so of two callers that
// want to send a message, only the one that gets true may send it.
//
// A message starts sending only when no other message of its session is under
// way (ErrMessageBusy) or uncertain (ErrMessageHeld); otherwise it stays saved.
// A notice never becomes uncertain, it becomes interrupted.
//
// With an error the state is unchanged and the receipt says what it is.
func (s *Store) MoveMessage(ctx context.Context, id string, change MessageChange) (Receipt, bool, error) {
	ctx = Settling(ctx)
	var receipt, next Receipt
	moved := false
	err := s.writeReceipts(ctx, func(tx *sql.Tx) (err error) {
		if receipt, _, err = findReceipt(ctx, tx, id); err != nil {
			return err
		}
		if receipt.Notice && change.To == MessageUncertain {
			change.To = MessageInterrupted
		}
		if receipt.State == change.To {
			return nil
		}
		if !canMove(receipt, change.To) {
			return fmt.Errorf("%w: message %s is %s, not ready to be %s", ErrMessageState, id, receipt.State, change.To)
		}
		if change.To == MessageSending {
			if err := checkFree(ctx, tx, receipt.Session); err != nil {
				return err
			}
			if change.Generation == 0 || change.Generation > math.MaxInt64 {
				return fmt.Errorf("%w: a message is sent to a numbered process", ErrInvalid)
			}
		}
		moved = true
		next, err = s.moveMessage(ctx, tx, receipt, change)
		return err
	})
	if err != nil {
		// The change was undone, so the receipt from before it is the true one.
		return receipt, false, fmt.Errorf("change a message in the host journal: %w", err)
	}
	if moved {
		receipt = next
	}
	return receipt, moved, nil
}

func canMove(r Receipt, to MessageState) bool {
	if to == MessageInterrupted && !r.Notice {
		return false
	}
	for _, next := range messageMoves[r.State] {
		if next == to {
			return true
		}
	}
	return false
}

func checkFree(ctx context.Context, tx *sql.Tx, session string) error {
	var id string
	var state MessageState
	err := tx.QueryRowContext(ctx, "SELECT id, state FROM receipts WHERE session = ? AND state IN ('sending', 'acknowledged', 'uncertain')", session).Scan(&id, &state)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return err
	case state == MessageUncertain:
		return fmt.Errorf("%w: message %s", ErrMessageHeld, id)
	}
	return fmt.Errorf("%w: message %s is %s", ErrMessageBusy, id, state)
}

// moveMessage writes a checked change and its record.
func (s *Store) moveMessage(ctx context.Context, tx *sql.Tx, r Receipt, change MessageChange) (Receipt, error) {
	switch change.To {
	case MessageSending:
		r.Generation = change.Generation
	case MessageIntent:
		r.Generation = 0
	}
	r.State, r.Failed = change.To, change.To == MessageCompleted && change.Failed
	if !r.State.Open() {
		r.Text = nil
		s.cleared.Store(true)
	}
	seq, err := s.recordMessage(ctx, tx, r.Session, r.ID, r.Generation, r.State, change.Record)
	if err != nil {
		return Receipt{}, err
	}
	r.LastSeq = seq
	if _, err := tx.ExecContext(ctx, `
UPDATE receipts SET state = ?, generation = ?, failed = ?, repeated_by = ?, last_seq = ?,
	text = CASE WHEN ? THEN text END WHERE id = ?`,
		r.State, r.Generation, r.Failed, r.RepeatedBy, r.LastSeq, r.State.Open(), r.ID); err != nil {
		return Receipt{}, err
	}
	s.step("move receipt")
	return r, nil
}

// RepeatMessage closes an uncertain message as resent and saves its text again
// as the new message newID, in one step. It returns the receipt of the new
// message, which still has to be sent. record is the payload of the new
// message's record.
//
// Repeating the same call returns the present receipt of newID. If the owner's
// question was already answered in another way, the error is ErrMessageState.
func (s *Store) RepeatMessage(ctx context.Context, id, newID string, record Payload) (Receipt, error) {
	var receipt Receipt
	err := s.writeReceipts(ctx, func(tx *sql.Tx) error {
		old, _, err := findReceipt(ctx, tx, id)
		if err != nil {
			return err
		}
		if old.State == MessageResent && old.RepeatedBy == newID {
			receipt, _, err = findReceipt(ctx, tx, newID)
			return err
		}
		if old.State != MessageUncertain {
			return fmt.Errorf("%w: message %s is %s", ErrMessageState, id, old.State)
		}
		if _, _, err := findReceipt(ctx, tx, newID); !errors.Is(err, ErrNoMessage) {
			if err == nil {
				err = fmt.Errorf("%w: %s", ErrMessageConflict, newID)
			}
			return err
		}
		text := old.Text
		old.RepeatedBy = newID
		if _, err := s.moveMessage(ctx, tx, old, MessageChange{To: MessageResent}); err != nil {
			return err
		}
		receipt, err = s.saveMessage(ctx, tx, old.Session, Message{ID: newID, Notice: old.Notice, Text: text, Record: record}, id)
		return err
	})
	if err != nil {
		return Receipt{}, fmt.Errorf("repeat a message in the host journal: %w", err)
	}
	return receipt, nil
}

// LoseMessage closes the gap a dead provider process or host leaves: the
// message of the session that is under way, if it was sent to generation
// through or an older one, becomes uncertain, or interrupted if it is a notice.
// It reports false when there is none. record is as in MessageChange.
func (s *Store) LoseMessage(ctx context.Context, session string, through uint64, record Payload) (Receipt, bool, error) {
	ctx = Settling(ctx)
	var receipt Receipt
	lost := false
	err := s.writeReceipts(ctx, func(tx *sql.Tx) error {
		found, _, err := scanReceipt(tx.QueryRowContext(ctx, "SELECT "+receiptColumns+` FROM receipts
WHERE session = ? AND state IN ('sending', 'acknowledged') AND generation <= ?`, session, int64(min(through, math.MaxInt64))))
		if errors.Is(err, ErrNoMessage) {
			return nil
		}
		if err != nil {
			return err
		}
		change := MessageChange{To: MessageUncertain, Record: record}
		if found.Notice {
			change.To = MessageInterrupted
		}
		receipt, err = s.moveMessage(ctx, tx, found, change)
		lost = err == nil
		return err
	})
	if err != nil {
		return Receipt{}, false, fmt.Errorf("change a message in the host journal: %w", err)
	}
	return receipt, lost, nil
}

// Receipt returns the present receipt of a message, or ErrNoMessage.
func (s *Store) Receipt(ctx context.Context, id string) (Receipt, error) {
	var receipt Receipt
	err := s.readReceipts(ctx, func(tx *sql.Tx) (err error) {
		receipt, _, err = findReceipt(ctx, tx, id)
		return err
	})
	if err != nil {
		return Receipt{}, fmt.Errorf("read the host journal: %w", describe(err))
	}
	return receipt, nil
}

// OpenReceipts returns the messages of a session that are not closed, in the
// order they were saved.
func (s *Store) OpenReceipts(ctx context.Context, session string) ([]Receipt, error) {
	var receipts []Receipt
	err := s.readReceipts(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT "+receiptColumns+" FROM receipts WHERE session = ? AND text IS NOT NULL ORDER BY first_seq", session)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			r, _, err := scanReceipt(rows)
			if err != nil {
				return err
			}
			receipts = append(receipts, r)
		}
		return rows.Err()
	})
	if err != nil && !errors.Is(err, ErrNoMessage) {
		return nil, fmt.Errorf("read the host journal: %w", describe(err))
	}
	return receipts, nil
}

func (s *Store) writeReceipts(ctx context.Context, change func(*sql.Tx) error) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, createReceipts); err != nil {
			return err
		}
		return change(tx)
	})
	if err == nil && s.cleared.Swap(false) {
		// The owner's exact words are kept only until the message is over. The
		// change is already durable, so a failure here only leaves them in the
		// write-ahead log until the next checkpoint. The one connection is free
		// again only after the change that set the mark.
		_, _ = s.db.ExecContext(context.WithoutCancel(ctx), "PRAGMA wal_checkpoint(TRUNCATE)")
	}
	return err
}

// readReceipts returns ErrNoMessage when no message was ever saved.
func (s *Store) readReceipts(ctx context.Context, read func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var tables int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_schema WHERE type = 'table' AND name = 'receipts'").Scan(&tables); err != nil {
		return err
	}
	if tables == 0 {
		return ErrNoMessage
	}
	return read(tx)
}

func (s *Store) recordMessage(ctx context.Context, tx *sql.Tx, session, id string, generation uint64, state MessageState, payload Payload) (uint64, error) {
	records, err := s.appendTx(ctx, tx, session, []Entry{{
		Generation: generation, Turn: id, Kind: MessageRecordKind(state), Payload: payload,
	}})
	if err != nil {
		return 0, err
	}
	return records[0].Seq, nil
}

func findReceipt(ctx context.Context, tx *sql.Tx, id string) (Receipt, string, error) {
	return scanReceipt(tx.QueryRowContext(ctx, "SELECT "+receiptColumns+" FROM receipts WHERE id = ?", id))
}

func scanReceipt(row interface{ Scan(...any) error }) (r Receipt, digest string, err error) {
	var text []byte
	err = row.Scan(&r.ID, &r.Session, &r.Notice, &digest, &r.State, &r.Generation, &r.Failed,
		&r.Repeats, &r.RepeatedBy, &r.FirstSeq, &r.LastSeq, &text)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNoMessage
	}
	r.Text = text
	return r, digest, err
}

// messageDigest covers everything that makes two messages the same one.
func messageDigest(session string, notice bool, text []byte) string {
	h := sha256.New()
	_, _ = io.WriteString(h, strconv.Quote(session)+" "+strconv.FormatBool(notice)+"\n")
	_, _ = h.Write(text)
	return hex.EncodeToString(h.Sum(nil))
}
