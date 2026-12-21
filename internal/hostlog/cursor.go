package hostlog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Page limits of one Read.
const (
	maxPage      = 1000
	maxPageBytes = 4 << 20
)

// Cursor is a reader's place in one session: the last record it applied, and
// the host run that told it so. It is durable, unlike the live event cursor,
// which only says that something changed. The two are never interchangeable.
type Cursor struct {
	Session   string
	HostEpoch string
	Seq       uint64
}

// Reset says why a reader must drop what it has and start again.
type Reset string

const (
	// ResetNone: the records follow the cursor directly.
	ResetNone Reset = ""
	// ResetEpoch: the cursor is new or comes from another host run.
	ResetEpoch Reset = "epoch"
	// ResetCut: records after the cursor were already removed.
	ResetCut Reset = "cut"
	// ResetAhead: the cursor names a record that does not exist yet.
	ResetAhead Reset = "ahead"
)

// Replay is what a reader needs to catch up, in this order: on a reset, drop
// everything and apply Snapshot; then apply Records; then keep Next.
type Replay struct {
	Reset Reset
	// CutThrough is the last removed record, 0 when the log is whole.
	CutThrough uint64
	// Snapshot stands for records 1 to CutThrough. It is set only on a reset
	// of a session that was cut; otherwise the records start at 1.
	Snapshot Payload
	Records  []Record
	// Head is the newest record of the session. Read again from Next while
	// Next.Seq is below it.
	Head uint64
	Next Cursor
}

// Read returns what follows the cursor, at most limit records and a bounded
// number of bytes. A cursor with only a session starts from the beginning.
func (s *Store) Read(ctx context.Context, cursor Cursor, limit int) (Replay, error) {
	if err := checkText("session", cursor.Session, maxID, false); err != nil {
		return Replay{}, err
	}
	if limit < 1 || limit > maxPage {
		return Replay{}, fmt.Errorf("%w: a read takes 1 to %d records, not %d", ErrInvalid, maxPage, limit)
	}
	replay, err := s.read(ctx, cursor, limit)
	if err != nil {
		return Replay{}, fmt.Errorf("read the host journal: %w", describe(err))
	}
	return replay, nil
}

func (s *Store) read(ctx context.Context, cursor Cursor, limit int) (Replay, error) {
	// One transaction, so a cut cannot fall between the snapshot and the tail.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Replay{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var replay Replay
	err = tx.QueryRowContext(ctx, "SELECT head, cut FROM sessions WHERE session = ?", cursor.Session).Scan(&replay.Head, &replay.CutThrough)
	if errors.Is(err, sql.ErrNoRows) {
		return Replay{}, ErrNoSession
	}
	if err != nil {
		return Replay{}, err
	}
	switch {
	case cursor.HostEpoch != s.epoch:
		replay.Reset = ResetEpoch
	case cursor.Seq < replay.CutThrough:
		replay.Reset = ResetCut
	case cursor.Seq > replay.Head:
		replay.Reset = ResetAhead
	}
	after := cursor.Seq
	if replay.Reset != ResetNone {
		after = replay.CutThrough
		if after > 0 {
			var snapshot []byte
			if err := tx.QueryRowContext(ctx, "SELECT snapshot FROM sessions WHERE session = ?", cursor.Session).Scan(&snapshot); err != nil {
				return Replay{}, err
			}
			replay.Snapshot = blob(snapshot)
		}
	}
	if replay.Records, err = s.tail(ctx, tx, cursor.Session, after, limit); err != nil {
		return Replay{}, err
	}
	next := after + uint64(len(replay.Records))
	if len(replay.Records) == 0 && next != replay.Head {
		return Replay{}, fmt.Errorf("%w: record %d is missing", ErrDamaged, next+1)
	}
	replay.Next = Cursor{Session: cursor.Session, HostEpoch: s.epoch, Seq: next}
	return replay, nil
}

func (s *Store) tail(ctx context.Context, tx *sql.Tx, session string, after uint64, limit int) ([]Record, error) {
	rows, err := tx.QueryContext(ctx, `
SELECT seq, schema, host_epoch, generation, run, task, turn, call, kind, at, payload
FROM records WHERE session = ? AND seq > ? ORDER BY seq LIMIT ?`, session, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []Record
	size := 0
	for size < maxPageBytes && rows.Next() {
		r := Record{Project: s.project, Session: session}
		var at int64
		var payload []byte
		if err := rows.Scan(&r.Seq, &r.Schema, &r.HostEpoch, &r.Generation, &r.Run, &r.Task, &r.Turn, &r.Call, &r.Kind, &at, &payload); err != nil {
			return nil, err
		}
		after++
		if r.Seq != after {
			return nil, fmt.Errorf("%w: record %d is missing", ErrDamaged, after)
		}
		r.At, r.Payload = time.Unix(0, at).UTC(), blob(payload)
		size += len(payload)
		records = append(records, r)
	}
	return records, rows.Err()
}
