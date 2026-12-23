package hostlog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
)

// MaxQueued is how many messages of one session can wait.
const MaxQueued = 32

// maxQueueID leaves room for the number a changed text adds to its message ID.
const maxQueueID = 100

var (
	// ErrQueueFull refuses a message because too many are waiting already.
	ErrQueueFull = fmt.Errorf("%d messages are waiting already; remove one or let the agent finish first", MaxQueued)
	// ErrQueueChanged means the caller saw an older version of the message.
	ErrQueueChanged = errors.New("the waiting message was changed meanwhile")
)

// QueuedMessage is a message that waits for its turn, or did.
//
// It can be edited or removed until it is sent. Taking it out of the queue
// saves a Receipt under the ID in Message, and from then on the receipt says how
// far it got. A receipt belongs to one text, so an edited message is sent under
// another ID than its own.
//
// A message added to a running turn has no receipt, because its session has one
// message under way at most. Its state is kept here, and follows the turn.
type QueuedMessage struct {
	ID, Session string
	Notice      bool // written by Marshal, not by the owner
	// Revision changes with the message. Edit and remove name the one they saw.
	Revision uint64
	// State is MessageIntent while it waits. A refused message keeps its text
	// here and is not sent again until it is edited.
	State MessageState
	// Held means that it waits until ContinueQueue.
	Held bool
	// Message is the ID it is sent under, once it was taken.
	Message string
	// Turn is the running turn it was added to, or empty.
	Turn string
	// Repeats and RepeatedBy are as in Receipt, and name IDs of messages.
	Repeats, RepeatedBy string
	// Text is unmasked. It is empty once it is no longer needed.
	Text Payload

	digest string
	place  int64
}

// The table is made with the first waiting message. A row stays when its message
// is gone, so a repeated request finds it. The trigger removes the second copy
// of a text in the same step that makes it useless, whoever takes that step.
const createQueue = `
CREATE TABLE IF NOT EXISTS queue (
	id          TEXT PRIMARY KEY,
	session     TEXT NOT NULL,
	notice      INTEGER NOT NULL,
	digest      TEXT NOT NULL,
	place       INTEGER NOT NULL,
	revision    INTEGER NOT NULL DEFAULT 1,
	state       TEXT NOT NULL DEFAULT 'intent',
	held        INTEGER NOT NULL DEFAULT 0,
	message     TEXT NOT NULL DEFAULT '',
	turn        TEXT NOT NULL DEFAULT '',
	repeats     TEXT NOT NULL DEFAULT '',
	repeated_by TEXT NOT NULL DEFAULT '',
	text        BLOB,
	UNIQUE (session, place)
) STRICT;
CREATE INDEX IF NOT EXISTS queue_message ON queue (message);
CREATE INDEX IF NOT EXISTS queue_turn ON queue (turn) WHERE turn != '';
CREATE TRIGGER IF NOT EXISTS queue_text AFTER UPDATE OF state ON receipts BEGIN
	UPDATE queue SET text = NULL
	WHERE message = NEW.id AND turn = '' AND NEW.state NOT IN ('intent', 'sending', 'refused');
	UPDATE queue SET text = NULL
	WHERE turn = NEW.id AND state = 'acknowledged' AND NEW.state = 'completed';
END;`

// selectQueued reads rows with the state they really have: the one of the
// receipt, or for an addition the provider took, what became of the turn.
const selectQueued = `
SELECT * FROM (
	SELECT q.id, q.session, q.notice, q.revision, CASE
			WHEN q.turn = '' THEN COALESCE(r.state, q.state)
			WHEN q.state != 'acknowledged' OR t.state IN ('sending', 'acknowledged') THEN q.state
			WHEN t.state = 'completed' THEN 'completed'
			ELSE 'uncertain'
		END AS state, q.held, q.message, q.turn, q.repeats, COALESCE(r.repeated_by, q.repeated_by) AS repeated_by, COALESCE(q.text, r.text) AS text, q.digest, q.place
	FROM queue q
	LEFT JOIN receipts r ON r.id = q.message AND q.turn = ''
	LEFT JOIN receipts t ON t.id = q.turn
) WHERE `

// AddQueued puts a message at the end of the session's queue. The same message
// again returns it as it is now, also after it was edited, removed or sent. The
// same ID with anything else is refused with ErrMessageConflict, and a message
// more than MaxQueued with ErrQueueFull.
func (s *Store) AddQueued(ctx context.Context, session string, id string, notice bool, text Payload) (QueuedMessage, error) {
	ctx = beginning(ctx)
	return s.changeQueue(ctx, "add to the queue", func(tx *sql.Tx) (QueuedMessage, error) {
		if err := errors.Join(checkText("session", session, maxID, false), checkQueued(id, text)); err != nil {
			return QueuedMessage{}, err
		}
		digest := messageDigest(session, notice, text)
		old, err := oneQueued(ctx, tx, "id = ?", id)
		if err == nil {
			if old.digest != digest {
				return QueuedMessage{}, fmt.Errorf("%w: %s", ErrMessageConflict, id)
			}
			return old, nil
		}
		if !errors.Is(err, ErrNoMessage) {
			return QueuedMessage{}, err
		}
		if err := checkUnused(ctx, tx, id); err != nil {
			return QueuedMessage{}, err
		}
		var waiting int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM queue WHERE session = ? AND turn = '' AND text IS NOT NULL", session).Scan(&waiting); err != nil {
			return QueuedMessage{}, err
		}
		if waiting >= MaxQueued {
			return QueuedMessage{}, ErrQueueFull
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO queue (id, session, notice, digest, place, text)
VALUES (?, ?, ?, ?, (SELECT COALESCE(MAX(place), 0) + 1 FROM queue WHERE session = ?), ?)`,
			id, session, notice, digest, session, blob(text)); err != nil {
			return QueuedMessage{}, err
		}
		return s.queued(ctx, tx, session, id, "added", nil)
	})
}

// EditQueued changes the text of a message that was not sent, and lets a refused
// one wait again. It keeps its place. A notice of Marshal is not edited.
func (s *Store) EditQueued(ctx context.Context, session, id string, revision uint64, text Payload) (QueuedMessage, error) {
	return s.changeQueue(ctx, "edit a waiting message", func(tx *sql.Tx) (QueuedMessage, error) {
		if err := checkQueued(id, text); err != nil {
			return QueuedMessage{}, err
		}
		m, err := changeable(ctx, tx, session, id, revision, func(m QueuedMessage) bool {
			return m.State == MessageIntent && string(m.Text) == string(text)
		})
		if err != nil || m.Revision != revision {
			return m, err
		}
		if m.Notice {
			return QueuedMessage{}, fmt.Errorf("%w: a notice of Marshal cannot be edited", ErrInvalid)
		}
		if err := s.detach(ctx, tx, &m); err != nil {
			return QueuedMessage{}, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE queue SET text = ?, revision = ? WHERE id = ?", blob(text), revision+1, id); err != nil {
			return QueuedMessage{}, err
		}
		s.cleared.Store(true)
		return s.queued(ctx, tx, session, id, "edited", nil)
	})
}

// MoveQueued exchanges adjacent waiting rows. Both revisions change, so an
// old key press can neither reverse the swap nor move a different neighbour.
func (s *Store) MoveQueued(ctx context.Context, session, first, second string, firstRev, secondRev uint64) (QueuedMessage, error) {
	return s.changeQueue(ctx, "move a waiting message", func(tx *sql.Tx) (QueuedMessage, error) {
		rows, err := listQueued(ctx, tx, "session = ? AND state IN ('intent','refused') AND text IS NOT NULL ORDER BY place", session)
		if err != nil {
			return QueuedMessage{}, err
		}
		for i := 1; i < len(rows); i++ {
			a, b := rows[i-1], rows[i]
			if a.ID != first || b.ID != second || a.Revision != firstRev || b.Revision != secondRev {
				continue
			}
			// Place is unique even for settled rows. Park one past the end
			// until both places have changed hands inside this transaction.
			if _, err = tx.ExecContext(ctx, "UPDATE queue SET place = (SELECT MAX(place)+1 FROM queue WHERE session = ?) WHERE id = ?", session, a.ID); err != nil {
				return QueuedMessage{}, err
			}
			const move = "UPDATE queue SET place = ?, revision = revision + 1 WHERE id = ?"
			if _, err = tx.ExecContext(ctx, move, a.place, b.ID); err != nil {
				return QueuedMessage{}, err
			}
			if _, err = tx.ExecContext(ctx, move, b.place, a.ID); err != nil {
				return QueuedMessage{}, err
			}
			return s.queued(ctx, tx, session, second, "moved", nil)
		}
		return QueuedMessage{}, ErrQueueChanged
	})
}

// RemoveQueued takes back a message that was not sent.
func (s *Store) RemoveQueued(ctx context.Context, session, id string, revision uint64) (QueuedMessage, error) {
	ctx = Settling(ctx)
	return s.changeQueue(ctx, "remove a waiting message", func(tx *sql.Tx) (QueuedMessage, error) {
		m, err := changeable(ctx, tx, session, id, revision, func(m QueuedMessage) bool { return m.State == MessageWithdrawn })
		if err != nil || m.State == MessageWithdrawn {
			return m, err
		}
		if err := s.detach(ctx, tx, &m); err != nil {
			return QueuedMessage{}, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE queue SET state = ?, text = NULL WHERE id = ?", MessageWithdrawn, id); err != nil {
			return QueuedMessage{}, err
		}
		s.cleared.Store(true)
		return s.queued(ctx, tx, session, id, "removed", nil)
	})
}

// changeable finds a message the owner may still change. done recognizes a
// request that was already carried out; that is not an error.
func changeable(ctx context.Context, tx *sql.Tx, session, id string, revision uint64, done func(QueuedMessage) bool) (QueuedMessage, error) {
	m, err := oneQueued(ctx, tx, "session = ? AND id = ?", session, id)
	switch {
	case err != nil || done(m):
		return m, err
	case m.State != MessageIntent && m.State != MessageRefused:
		return m, fmt.Errorf("%w: message %s is %s", ErrMessageState, id, m.State)
	case m.Revision != revision:
		return m, fmt.Errorf("%w: %s", ErrQueueChanged, id)
	}
	return m, nil
}

// detach separates a waiting message from the receipt it was taken under, if it
// has one. The receipt is closed, so whoever wanted to send it finds that out,
// and its ID is used up.
func (s *Store) detach(ctx context.Context, tx *sql.Tx, m *QueuedMessage) error {
	if m.Message == "" {
		return nil
	}
	receipt, _, err := findReceipt(ctx, tx, m.Message)
	if err != nil {
		return err
	}
	// This comes before the receipt is closed: the trigger would take the text.
	m.Message = ""
	m.Revision++
	if _, err := tx.ExecContext(ctx, "UPDATE queue SET message = '', revision = ? WHERE id = ?", m.Revision, m.ID); err != nil {
		return err
	}
	if receipt.State != MessageIntent {
		return nil // it was refused
	}
	_, err = s.moveMessage(ctx, tx, receipt, MessageChange{To: MessageWithdrawn})
	return err
}

// Take says which waiting message to take.
type Take struct {
	// ID and Revision name one message, also a held one. Without an ID it is the
	// first one that is not held.
	ID       string
	Revision uint64
	// Steer adds the named message to the running turn, if there is one. The
	// provider must support that. A notice of Marshal is never added: if its
	// outcome were lost, the owner would have to answer for it.
	Steer bool
}

// TakeQueued takes a message out of the queue to send it. It returns
// ErrNoMessage when nothing waits, ErrMessageBusy while a message is under way,
// and ErrMessageHeld while the owner has to answer for an uncertain one.
//
// Without a Turn in the result, the message now has a receipt in the state
// MessageIntent. It still counts as waiting until the receipt moves on, and
// after a failed try it is taken again under the same receipt.
//
// With a Turn it is an addition to that turn, in the state MessageSending, and
// the caller must report the outcome with SettleSteer.
//
// record makes the journal payload with the masked text. It must not use the
// Store.
func (s *Store) TakeQueued(ctx context.Context, session string, take Take, record func(QueuedMessage) Payload) (QueuedMessage, error) {
	return s.changeQueue(ctx, "take a waiting message", func(tx *sql.Tx) (QueuedMessage, error) {
		var m QueuedMessage
		var err error
		if take.ID == "" {
			m, err = oneQueued(ctx, tx, "session = ? AND state = 'intent' AND held = 0 ORDER BY place LIMIT 1", session)
		} else {
			m, err = changeable(ctx, tx, session, take.ID, take.Revision, func(QueuedMessage) bool { return false })
			if err == nil && m.State == MessageRefused {
				err = fmt.Errorf("%w: message %s was refused; edit it first", ErrMessageState, m.ID)
			}
		}
		if err != nil {
			return QueuedMessage{}, err
		}
		if open, err := oneQueued(ctx, tx, "session = ? AND turn != '' AND state IN ('sending', 'uncertain') LIMIT 1", session); err == nil {
			if open.State == MessageUncertain {
				return QueuedMessage{}, fmt.Errorf("%w: message %s", ErrMessageHeld, open.Message)
			}
			return QueuedMessage{}, fmt.Errorf("%w: message %s is %s", ErrMessageBusy, open.Message, open.State)
		} else if !errors.Is(err, ErrNoMessage) {
			return QueuedMessage{}, err
		}
		if take.ID != "" && take.Steer && !m.Notice {
			running, _, err := scanReceipt(tx.QueryRowContext(ctx, "SELECT "+receiptColumns+" FROM receipts WHERE session = ? AND state = 'acknowledged'", session))
			if err == nil {
				return s.steer(ctx, tx, m, running.ID, record)
			}
			if !errors.Is(err, ErrNoMessage) {
				return QueuedMessage{}, err
			}
		}
		if err := checkFree(ctx, tx, session); err != nil {
			return QueuedMessage{}, err
		}
		if m.Message == "" {
			if err := nameMessage(ctx, tx, &m); err != nil {
				return QueuedMessage{}, err
			}
			if _, err := s.saveMessage(ctx, tx, session, Message{ID: m.Message, Notice: m.Notice, Text: m.Text, Record: record(m)}, m.Repeats); err != nil {
				return QueuedMessage{}, err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE queue SET held = 0, message = ?, revision = ? WHERE id = ?", m.Message, m.Revision, m.ID); err != nil {
			return QueuedMessage{}, err
		}
		return oneQueued(ctx, tx, "id = ?", m.ID)
	})
}

func (s *Store) steer(ctx context.Context, tx *sql.Tx, m QueuedMessage, turn string, record func(QueuedMessage) Payload) (QueuedMessage, error) {
	if err := s.detach(ctx, tx, &m); err != nil {
		return QueuedMessage{}, err
	}
	if err := nameMessage(ctx, tx, &m); err != nil {
		return QueuedMessage{}, err
	}
	m.Turn = turn
	if _, err := tx.ExecContext(ctx, "UPDATE queue SET state = ?, held = 0, message = ?, revision = ?, turn = ? WHERE id = ?",
		MessageSending, m.Message, m.Revision, turn, m.ID); err != nil {
		return QueuedMessage{}, err
	}
	return s.queued(ctx, tx, m.Session, m.ID, "steering", record(m))
}

// nameMessage gives a waiting message an ID that no other message has or had.
func nameMessage(ctx context.Context, tx *sql.Tx, m *QueuedMessage) error {
	for ; ; m.Revision++ {
		m.Message = m.ID
		if m.Revision > 1 {
			m.Message += "#" + strconv.FormatUint(m.Revision, 10)
		}
		var used bool
		if err := tx.QueryRowContext(ctx, `
SELECT EXISTS (SELECT 1 FROM receipts WHERE id = ?1) OR EXISTS (SELECT 1 FROM queue WHERE id != ?2 AND ?1 IN (id, message))`,
			m.Message, m.ID).Scan(&used); err != nil || !used {
			return err
		}
	}
}

// SettleSteer saves the outcome of adding a message to a running turn:
// MessageAcknowledged, MessageUncertain, or MessageIntent if it is certain that
// nothing reached the provider; then it waits again at its place. An
// acknowledged addition ends as its turn does: completed with it, or uncertain
// when the outcome of the turn is lost.
func (s *Store) SettleSteer(ctx context.Context, session, id string, to MessageState, record Payload) (QueuedMessage, error) {
	ctx = Settling(ctx)
	return s.changeQueue(ctx, "save the outcome of an addition", func(tx *sql.Tx) (QueuedMessage, error) {
		m, err := oneQueued(ctx, tx, "session = ? AND id = ?", session, id)
		if err != nil {
			return QueuedMessage{}, err
		}
		step := map[MessageState]string{MessageIntent: "returned", MessageAcknowledged: "steered", MessageUncertain: "uncertain"}[to]
		if m.Turn == "" || m.State != MessageSending || step == "" {
			return m, fmt.Errorf("%w: message %s is %s, not ready to be %s", ErrMessageState, id, m.State, to)
		}
		if to == MessageIntent {
			m.Message, m.Turn = "", ""
		}
		if _, err := tx.ExecContext(ctx, "UPDATE queue SET state = ?, message = ?, turn = ? WHERE id = ?", to, m.Message, m.Turn, id); err != nil {
			return QueuedMessage{}, err
		}
		if m, err = s.queued(ctx, tx, session, id, step, record); err != nil || m.State != MessageCompleted {
			return m, err
		}
		// The turn ended before the provider's answer to the addition was seen.
		m.Text = nil
		s.cleared.Store(true)
		_, err = tx.ExecContext(ctx, "UPDATE queue SET text = NULL WHERE id = ?", id)
		return m, err
	})
}

// LoseSteer makes an addition whose outcome nobody will report uncertain. It
// must not be called while the addition is being sent.
func (s *Store) LoseSteer(ctx context.Context, session string, record Payload) error {
	m, err := s.queue(ctx, "session = ? AND turn != '' AND state = 'sending'", session)
	if err != nil || len(m) == 0 {
		return err
	}
	_, err = s.SettleSteer(ctx, session, m[0].ID, MessageUncertain, record)
	return err
}

// SteerArrived is the owner's answer that an uncertain addition arrived.
// message is the ID it was sent under. If that was no addition, the error is
// ErrNoMessage.
func (s *Store) SteerArrived(ctx context.Context, session, message string) (QueuedMessage, error) {
	ctx = Settling(ctx)
	return s.changeQueue(ctx, "answer for an addition", func(tx *sql.Tx) (QueuedMessage, error) {
		m, err := oneQueued(ctx, tx, "session = ? AND message = ? AND turn != ''", session, message)
		if err != nil || m.State == MessageArrived {
			return m, err
		}
		return s.answerSteer(ctx, tx, m, MessageArrived, "")
	})
}

func (s *Store) answerSteer(ctx context.Context, tx *sql.Tx, m QueuedMessage, to MessageState, newID string) (QueuedMessage, error) {
	if m.State != MessageUncertain {
		return m, fmt.Errorf("%w: message %s is %s", ErrMessageState, m.Message, m.State)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE queue SET state = ?, repeated_by = ?, text = NULL WHERE id = ?", to, newID, m.ID); err != nil {
		return QueuedMessage{}, err
	}
	s.cleared.Store(true)
	return s.queued(ctx, tx, m.Session, m.ID, string(to), nil)
}

// RepeatQueued is the owner's answer that an uncertain message has to be sent
// again. In one step it closes the message, which may be an addition to a turn,
// and puts its text first in the queue as the new message newID. message is the
// ID it was sent under. record is as in TakeQueued.
//
// Repeating the same call returns the new message as it is now. If the owner
// already answered in another way, the error is ErrMessageState.
func (s *Store) RepeatQueued(ctx context.Context, session, message, newID string, record func(QueuedMessage) Payload) (QueuedMessage, error) {
	return s.changeQueue(ctx, "repeat a message", func(tx *sql.Tx) (QueuedMessage, error) {
		steered, err := oneQueued(ctx, tx, "session = ? AND message = ? AND turn != ''", session, message)
		steer := err == nil
		var old Receipt
		if steer {
			old = Receipt{Notice: steered.Notice, State: steered.State, RepeatedBy: steered.RepeatedBy, Text: steered.Text}
		} else if errors.Is(err, ErrNoMessage) {
			if old, _, err = findReceipt(ctx, tx, message); err == nil && old.Session != session {
				err = ErrNoMessage
			}
		}
		if err != nil {
			return QueuedMessage{}, err
		}
		if old.State == MessageResent && old.RepeatedBy == newID {
			return oneQueued(ctx, tx, "id = ?", newID)
		}
		if old.State != MessageUncertain {
			return QueuedMessage{}, fmt.Errorf("%w: message %s is %s", ErrMessageState, message, old.State)
		}
		if err := errors.Join(checkQueued(newID, old.Text), checkUnused(ctx, tx, newID)); err != nil {
			return QueuedMessage{}, err
		}
		text := old.Text
		if steer {
			_, err = s.answerSteer(ctx, tx, steered, MessageResent, newID)
		} else {
			old.RepeatedBy = newID
			_, err = s.moveMessage(ctx, tx, old, MessageChange{To: MessageResent})
		}
		if err != nil {
			return QueuedMessage{}, err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO queue (id, session, notice, digest, place, repeats, message, text)
VALUES (?1, ?2, ?3, ?4, (SELECT COALESCE(MIN(place), 0) - 1 FROM queue WHERE session = ?2), ?5, ?1, ?6)`,
			newID, session, old.Notice, messageDigest(session, old.Notice, text), message, blob(text)); err != nil {
			return QueuedMessage{}, err
		}
		// The receipt is there at once, so RepeatedBy never names nothing.
		m := QueuedMessage{ID: newID, Session: session, Notice: old.Notice, Message: newID, Repeats: message, Text: text}
		if _, err := s.saveMessage(ctx, tx, session, Message{ID: newID, Notice: old.Notice, Text: text, Record: record(m)}, message); err != nil {
			return QueuedMessage{}, err
		}
		return s.queued(ctx, tx, session, newID, "added", nil)
	})
}

// StopQueue holds every message that waits now, until ContinueQueue or until it
// is taken by its ID. Messages added later are not held. A message that was
// taken and not sent is not sent any more. One that is being sent is held in case
// it comes back.
//
// It returns the receipt of the message that is under way at the same moment, if
// there is one, so the caller can interrupt it.
func (s *Store) StopQueue(ctx context.Context, session string) (Receipt, bool, error) {
	ctx = Settling(ctx)
	var running Receipt
	_, err := s.changeQueue(ctx, "stop the queue", func(tx *sql.Tx) (QueuedMessage, error) {
		waiting, err := listQueued(ctx, tx, "session = ? AND held = 0 AND text IS NOT NULL AND state IN ('intent', 'sending', 'refused')", session)
		if err != nil {
			return QueuedMessage{}, err
		}
		for _, m := range waiting {
			if m.State == MessageIntent {
				if err := s.detach(ctx, tx, &m); err != nil {
					return QueuedMessage{}, err
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE queue SET held = 1 WHERE id = ?", m.ID); err != nil {
				return QueuedMessage{}, err
			}
		}
		if len(waiting) > 0 {
			if err := s.recordQueue(ctx, tx, session, "", "stopped", nil); err != nil {
				return QueuedMessage{}, err
			}
		}
		running, _, err = scanReceipt(tx.QueryRowContext(ctx, "SELECT "+receiptColumns+" FROM receipts WHERE session = ? AND state IN ('sending', 'acknowledged')", session))
		if errors.Is(err, ErrNoMessage) {
			err = nil
		}
		return QueuedMessage{}, err
	})
	if err != nil {
		return Receipt{}, false, err
	}
	return running, running.ID != "", nil
}

// ContinueQueue lets every held message wait for its turn again.
func (s *Store) ContinueQueue(ctx context.Context, session string) error {
	return s.ContinueQueueSeen(ctx, session, func(string) bool { return true })
}

// ContinueQueueSeen is ContinueQueue for somebody who saw which messages are
// held. If one that seen does not know is held too, a later stop came between:
// the error is ErrQueueChanged and all of them stay held.
func (s *Store) ContinueQueueSeen(ctx context.Context, session string, seen func(id string) bool) error {
	_, err := s.changeQueue(ctx, "continue the queue", func(tx *sql.Tx) (QueuedMessage, error) {
		held, err := listQueued(ctx, tx, "session = ? AND held = 1 AND text IS NOT NULL", session)
		if err != nil {
			return QueuedMessage{}, err
		}
		for _, m := range held {
			if !seen(m.ID) {
				return QueuedMessage{}, fmt.Errorf("%w: %s", ErrQueueChanged, m.ID)
			}
		}
		result, err := tx.ExecContext(ctx, "UPDATE queue SET held = 0 WHERE session = ? AND held = 1", session)
		if err != nil {
			return QueuedMessage{}, err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return QueuedMessage{}, err
		}
		return QueuedMessage{}, s.recordQueue(ctx, tx, session, "", "continued", nil)
	})
	return err
}

// Queued returns one message of a session's queue, also a closed one.
func (s *Store) Queued(ctx context.Context, session, id string) (QueuedMessage, error) {
	m, err := s.queue(ctx, "session = ? AND id = ?", session, id)
	if err == nil && len(m) == 0 {
		err = fmt.Errorf("read the host journal: %w", ErrNoMessage)
	}
	if err != nil {
		return QueuedMessage{}, err
	}
	return m[0], nil
}

const openQueued = "session = ? AND text IS NOT NULL ORDER BY place"

// OpenQueued returns the messages of a session that need something: the waiting
// ones in their order, and also the ones under way, refused or uncertain.
func (s *Store) OpenQueued(ctx context.Context, session string) ([]QueuedMessage, error) {
	return s.queue(ctx, openQueued, session)
}

func (s *Store) queue(ctx context.Context, where string, args ...any) ([]QueuedMessage, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("read the host journal: %w", describe(err))
	}
	defer func() { _ = tx.Rollback() }()
	messages, err := readQueued(ctx, tx, where, args...)
	if err != nil {
		return nil, fmt.Errorf("read the host journal: %w", describe(err))
	}
	return messages, nil
}

// readQueued is listQueued for a journal that may have no queue yet.
func readQueued(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]QueuedMessage, error) {
	var tables int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_schema WHERE type = 'table' AND name = 'queue'").Scan(&tables); err != nil || tables == 0 {
		return nil, err
	}
	return listQueued(ctx, tx, where, args...)
}

func (s *Store) changeQueue(ctx context.Context, what string, change func(*sql.Tx) (QueuedMessage, error)) (QueuedMessage, error) {
	var m QueuedMessage
	err := s.writeReceipts(ctx, func(tx *sql.Tx) (err error) {
		if _, err := tx.ExecContext(ctx, createQueue); err != nil {
			return err
		}
		m, err = change(tx)
		return err
	})
	if err != nil {
		return QueuedMessage{}, fmt.Errorf("%s: %w", what, err)
	}
	return m, nil
}

// queued records a step and returns the message after it.
func (s *Store) queued(ctx context.Context, tx *sql.Tx, session, id, step string, payload Payload) (QueuedMessage, error) {
	s.step("change queue")
	if err := s.recordQueue(ctx, tx, session, id, step, payload); err != nil {
		return QueuedMessage{}, err
	}
	return oneQueued(ctx, tx, "id = ?", id)
}

// recordQueue tells readers of the journal that the queue changed. Its Turn is
// the ID of the waiting message. Only an addition to a turn has its masked text
// here; every other message gets a record of its own when it is taken.
func (s *Store) recordQueue(ctx context.Context, tx *sql.Tx, session, id, step string, payload Payload) error {
	_, err := s.appendTx(ctx, tx, session, []Entry{{Turn: id, Kind: "queue." + step, Payload: payload}})
	return err
}

func checkQueued(id string, text Payload) error {
	if err := checkText("message ID", id, maxQueueID, false); err != nil {
		return err
	}
	if len(text) == 0 || len(text) > MaxPayload {
		return fmt.Errorf("%w: a message takes 1 to %d bytes, not %d", ErrInvalid, MaxPayload, len(text))
	}
	return nil
}

// checkUnused refuses an ID that any message has or had.
func checkUnused(ctx context.Context, tx *sql.Tx, id string) error {
	var used bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM receipts WHERE id = ?1) OR EXISTS (SELECT 1 FROM queue WHERE ?1 IN (id, message))", id).Scan(&used)
	if err == nil && used {
		err = fmt.Errorf("%w: %s", ErrMessageConflict, id)
	}
	return err
}

func oneQueued(ctx context.Context, tx *sql.Tx, where string, args ...any) (QueuedMessage, error) {
	messages, err := listQueued(ctx, tx, where, args...)
	if err != nil {
		return QueuedMessage{}, err
	}
	if len(messages) == 0 {
		return QueuedMessage{}, ErrNoMessage
	}
	return messages[0], nil
}

func listQueued(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]QueuedMessage, error) {
	rows, err := tx.QueryContext(ctx, selectQueued+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var messages []QueuedMessage
	for rows.Next() {
		var m QueuedMessage
		var text []byte
		if err := rows.Scan(&m.ID, &m.Session, &m.Notice, &m.Revision, &m.State, &m.Held, &m.Message, &m.Turn,
			&m.Repeats, &m.RepeatedBy, &text, &m.digest, &m.place); err != nil {
			return nil, err
		}
		m.Text = text
		messages = append(messages, m)
	}
	return messages, rows.Err()
}
