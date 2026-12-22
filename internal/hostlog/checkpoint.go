package hostlog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"
)

// CheckpointState says how far the provider process of a session got. It is
// saved before and after each start, so the host after a crash knows what the
// one before it was doing.
//
//	starting -> running -> ended
//
// A host that died leaves starting or running behind. The next one makes cut off
// or lost of it, once.
type CheckpointState string

const (
	// CheckpointStarting: a process may exist from now on.
	CheckpointStarting CheckpointState = "starting"
	CheckpointRunning  CheckpointState = "running"
	// CheckpointEnded: the process is gone and everything about it is saved.
	CheckpointEnded CheckpointState = "ended"
	// CheckpointRefused: the provider did not continue the session.
	CheckpointRefused CheckpointState = "refused"
	// CheckpointLost: the host died while the process ran.
	CheckpointLost CheckpointState = "lost"
	// CheckpointCutOff: the host died during a start, and nobody knows whether
	// the provider had begun.
	CheckpointCutOff CheckpointState = "cut-off"
)

// RecordCheckpoint is the Kind of the record that reports a new state. Its
// payload is a small JSON object with the state and the reason.
const RecordCheckpoint = "process.state"

const maxCheckpointReason = 4 << 10

// ErrCheckpoint means the process is no longer in a state that allows the step.
var ErrCheckpoint = errors.New("the provider process of this session is in another state")

// Checkpoint is the saved state of a session's newest provider process.
type Checkpoint struct {
	Session string
	State   CheckpointState
	// Generation numbers the process, HostEpoch names the host run that saved
	// this.
	Generation uint64
	HostEpoch  string
	Reason     string // masked by the caller, or empty
	At         time.Time
}

// Unfinished reports a process that another host run left behind and nobody
// settled yet.
func (c Checkpoint) Unfinished(hostEpoch string) bool {
	return c.HostEpoch != hostEpoch && (c.State == CheckpointStarting || c.State == CheckpointRunning)
}

// A journal that is older than this table gets it with its first checkpoint.
const createCheckpoints = `
CREATE TABLE IF NOT EXISTS checkpoints (
	session    TEXT PRIMARY KEY,
	state      TEXT NOT NULL,
	generation INTEGER NOT NULL,
	host_epoch TEXT NOT NULL,
	reason     TEXT NOT NULL,
	at         INTEGER NOT NULL
) STRICT;`

// SaveCheckpoint records a step of the session's process with the given
// generation. It reports false, and changes nothing, when the step came too
// late: a newer process exists, or this one is past it already.
//
// Starting is a claim, so its failure is an error: there may be no process yet
// that this host still runs, and a generation is not started twice.
func (s *Store) SaveCheckpoint(ctx context.Context, session string, generation uint64, state CheckpointState, reason string) (Checkpoint, bool, error) {
	if state != CheckpointStarting {
		ctx = Settling(ctx)
	}
	var saved Checkpoint
	moved := false
	err := s.write(ctx, func(tx *sql.Tx) error {
		if err := checkText("session", session, maxID, false); err != nil {
			return err
		}
		if generation == 0 || generation > math.MaxInt64 || len(reason) > maxCheckpointReason {
			return fmt.Errorf("%w: a checkpoint has a numbered process and a short reason", ErrInvalid)
		}
		if _, err := tx.ExecContext(ctx, createCheckpoints); err != nil {
			return err
		}
		old, err := findCheckpoint(ctx, tx, session)
		if err != nil {
			return err
		}
		next := Checkpoint{Session: session, State: state, Generation: generation, Reason: reason}
		if !s.allows(old, next) {
			if state == CheckpointStarting {
				return fmt.Errorf("%w: process %d is %s", ErrCheckpoint, old.Generation, old.State)
			}
			saved = old
			return nil
		}
		saved, err = s.putCheckpoint(ctx, tx, next)
		moved = err == nil
		return err
	})
	if err != nil {
		return Checkpoint{}, false, fmt.Errorf("save a checkpoint in the host journal: %w", err)
	}
	return saved, moved, nil
}

func (s *Store) allows(old, next Checkpoint) bool {
	alive := old.State == CheckpointStarting || old.State == CheckpointRunning
	switch next.State {
	case CheckpointStarting:
		// Only what this host run left alive itself can be started over.
		return !old.Unfinished(s.epoch) && (next.Generation > old.Generation || next.Generation == old.Generation && !alive)
	case CheckpointRunning:
		return old.State == CheckpointStarting && old.Generation == next.Generation && old.HostEpoch == s.epoch
	case CheckpointEnded:
		return old.State == "" || alive && old.Generation <= next.Generation
	case CheckpointRefused:
		return old.Generation <= next.Generation
	}
	return false // lost and cut off come from LoseProcess alone
}

// LoseProcess settles what a dead host left: a process that ran is lost and one
// that was being started is cut off. Call it after everything else about the
// session is settled, because nothing looks at the session again afterwards. It
// changes nothing when there is nothing to settle. The second result is false
// when the session never had a checkpoint.
func (s *Store) LoseProcess(ctx context.Context, session, reason string) (Checkpoint, bool, error) {
	ctx = Settling(ctx)
	var c Checkpoint
	err := s.write(ctx, func(tx *sql.Tx) error {
		if len(reason) > maxCheckpointReason {
			return fmt.Errorf("%w: the reason is too long", ErrInvalid)
		}
		if _, err := tx.ExecContext(ctx, createCheckpoints); err != nil {
			return err
		}
		var err error
		if c, err = findCheckpoint(ctx, tx, session); err != nil || !c.Unfinished(s.epoch) {
			return err
		}
		next := Checkpoint{Session: session, State: CheckpointLost, Generation: c.Generation, Reason: reason}
		if c.State == CheckpointStarting {
			next.State = CheckpointCutOff
		}
		c, err = s.putCheckpoint(ctx, tx, next)
		return err
	})
	if err != nil {
		return Checkpoint{}, false, fmt.Errorf("save a checkpoint in the host journal: %w", err)
	}
	return c, c.State != "", nil
}

// Checkpoints returns the checkpoint of every session that has one.
func (s *Store) Checkpoints(ctx context.Context) (map[string]Checkpoint, error) {
	all, err := s.checkpoints(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the host journal: %w", describe(err))
	}
	return all, nil
}

func (s *Store) checkpoints(ctx context.Context) (map[string]Checkpoint, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	all := map[string]Checkpoint{}
	var made bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM sqlite_schema WHERE type = 'table' AND name = 'checkpoints')").Scan(&made); err != nil || !made {
		return all, err
	}
	rows, err := tx.QueryContext(ctx, selectCheckpoint)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		c, err := scanCheckpoint(rows)
		if err != nil {
			return nil, err
		}
		all[c.Session] = c
	}
	return all, rows.Err()
}

const selectCheckpoint = "SELECT session, state, generation, host_epoch, reason, at FROM checkpoints"

// findCheckpoint returns a zero Checkpoint when the session has none.
func findCheckpoint(ctx context.Context, tx *sql.Tx, session string) (Checkpoint, error) {
	c, err := scanCheckpoint(tx.QueryRowContext(ctx, selectCheckpoint+" WHERE session = ?", session))
	if errors.Is(err, sql.ErrNoRows) {
		return Checkpoint{}, nil
	}
	return c, err
}

func scanCheckpoint(row interface{ Scan(...any) error }) (Checkpoint, error) {
	var c Checkpoint
	var at int64
	if err := row.Scan(&c.Session, &c.State, &c.Generation, &c.HostEpoch, &c.Reason, &at); err != nil {
		return Checkpoint{}, err
	}
	c.At = time.Unix(0, at).UTC()
	return c, nil
}

// putCheckpoint writes a checked state together with its record.
func (s *Store) putCheckpoint(ctx context.Context, tx *sql.Tx, c Checkpoint) (Checkpoint, error) {
	payload, err := json.Marshal(struct {
		State  CheckpointState `json:"state"`
		Reason string          `json:"reason,omitempty"`
	}{c.State, c.Reason})
	if err != nil {
		return Checkpoint{}, err
	}
	records, err := s.appendTx(ctx, tx, c.Session, []Entry{{Generation: c.Generation, Kind: RecordCheckpoint, Payload: payload}})
	if err != nil {
		return Checkpoint{}, err
	}
	c.HostEpoch, c.At = s.epoch, records[0].At
	if _, err := tx.ExecContext(ctx, `
INSERT INTO checkpoints (session, state, generation, host_epoch, reason, at) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (session) DO UPDATE SET state = excluded.state, generation = excluded.generation,
	host_epoch = excluded.host_epoch, reason = excluded.reason, at = excluded.at`,
		c.Session, c.State, c.Generation, c.HostEpoch, c.Reason, c.At.UnixNano()); err != nil {
		return Checkpoint{}, err
	}
	s.step("save checkpoint")
	return c, nil
}
