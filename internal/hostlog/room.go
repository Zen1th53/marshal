package hostlog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// The size limit has three steps, so that a full journal stops new work first
// and never what was already begun:
//
//   - a new message is refused a little below the limit, so that the ones that
//     were accepted can still be sent and answered;
//   - everything else is refused at the limit;
//   - what only closes something open may go a little above it: the owner's
//     answer to a question, the outcome of a message, the end of a process.
//
// Each open thing is closed once and by a small record, so the part above the
// limit does not fill up by itself.

const maxRoomMargin = 8 << 20

type roomKey struct{}

type room int

const (
	roomOrdinary room = iota
	roomNew
	roomSettling
)

// Settling marks writes that only close what is open already. They may use the
// part of the journal above its size limit.
func Settling(ctx context.Context) context.Context {
	return context.WithValue(ctx, roomKey{}, roomSettling)
}

func beginning(ctx context.Context) context.Context {
	return context.WithValue(ctx, roomKey{}, roomNew)
}

func (s *Store) allowed(ctx context.Context) int64 {
	margin := min(s.maxBytes/32, maxRoomMargin)
	switch kind, _ := ctx.Value(roomKey{}).(room); kind {
	case roomNew:
		return s.maxBytes - margin
	case roomSettling:
		return s.maxBytes + margin
	}
	return s.maxBytes
}

// Room returns the bytes the journal uses and its size limit.
func (s *Store) Room(ctx context.Context) (used, limit int64, err error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, 0, fmt.Errorf("read the host journal: %w", describe(err))
	}
	defer func() { _ = tx.Rollback() }()
	if used, err = usedBytes(ctx, tx); err != nil {
		return 0, 0, fmt.Errorf("read the host journal: %w", describe(err))
	}
	return used, s.maxBytes, nil
}

// Extent is what the journal holds of a session: records after Cut up to Head.
type Extent struct {
	Session   string
	Cut, Head uint64
	Last      time.Time // of the newest record; zero when none is left
}

// Extents returns the extent of every session.
func (s *Store) Extents(ctx context.Context) ([]Extent, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT s.session, s.cut, s.head, COALESCE(r.at, 0)
FROM sessions s LEFT JOIN records r ON r.session = s.session AND r.seq = s.head ORDER BY s.session`)
	if err != nil {
		return nil, fmt.Errorf("read the host journal: %w", describe(err))
	}
	defer rows.Close()
	var all []Extent
	for rows.Next() {
		var e Extent
		var at int64
		if err := rows.Scan(&e.Session, &e.Cut, &e.Head, &at); err != nil {
			return nil, fmt.Errorf("read the host journal: %w", describe(err))
		}
		if at != 0 {
			e.Last = time.Unix(0, at).UTC()
		}
		all = append(all, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the host journal: %w", describe(err))
	}
	return all, nil
}

// ErrUnsettled means that something in the session is still open, or that it
// changed since the caller looked, so that its history stays.
var ErrUnsettled = errors.New("something in this session is not settled")

// CutSettled is Cut for a whole session that is over: through is its head. It
// removes nothing and returns ErrUnsettled while the session's process is not
// known to have ended, a message of it is not closed, or a question of it waits
// for the owner. Whether somebody still works in the session only the caller
// knows.
func (s *Store) CutSettled(ctx context.Context, session string, through uint64, snapshot Payload) error {
	return s.cut(ctx, session, through, snapshot, func(tx *sql.Tx, head uint64) error {
		for _, create := range []string{createReceipts, createQueue, createDecisions, createCheckpoints} {
			if _, err := tx.ExecContext(ctx, create); err != nil {
				return err
			}
		}
		var settled bool
		if err := tx.QueryRowContext(ctx, `
SELECT EXISTS (SELECT 1 FROM checkpoints WHERE session = ?1 AND state IN ('ended', 'refused'))
	AND NOT EXISTS (SELECT 1 FROM receipts WHERE session = ?1 AND text IS NOT NULL)
	AND NOT EXISTS (SELECT 1 FROM queue WHERE session = ?1 AND text IS NOT NULL)
	AND NOT EXISTS (SELECT 1 FROM decisions WHERE session = ?1 AND state = 'open')`, session).Scan(&settled); err != nil {
			return err
		}
		if !settled || through != head {
			return ErrUnsettled
		}
		return nil
	})
}

// dropCut removes what only described the records that a cut removed. The last
// place in the transcript stays, because the numbering goes on from it.
func dropCut(ctx context.Context, tx *sql.Tx, session string, through uint64) error {
	for _, create := range []string{createTranscript, createDecisions} {
		if _, err := tx.ExecContext(ctx, create); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `
DELETE FROM transcript WHERE session = ?1 AND seq <= ?2
AND transcript_seq < (SELECT MAX(transcript_seq) FROM transcript WHERE session = ?1 AND seq <= ?2)`, session, through); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM decisions WHERE session = ? AND state != 'open' AND closed_seq <= ?", session, through)
	return err
}
