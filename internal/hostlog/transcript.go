package hostlog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// The transcript is the part of a session's journal that is displayed. The
// journal also holds records nobody displays, so its numbers have holes for a
// reader of the conversation. The transcript therefore has numbers of its own:
// from 1 in each session, without holes, never restarted, each pointing at one
// journal record.
//
// When to Cut. A cut removes displayed records too, and a reader of the
// conversation cannot rebuild them from a snapshot yet. So an open session is
// never cut. A closed session may be cut only as a whole, through its head, and
// only when none of its messages or decisions is still unsettled; the oldest
// closed session goes first, and only when the journal is short of space. This
// package cannot know which sessions are closed, so the host makes that choice.
//
// A row is written in the transaction of its record. Rows outlive a cut, so
// the numbering goes on after it.
const createTranscript = `
CREATE TABLE IF NOT EXISTS transcript (
	session        TEXT NOT NULL,
	transcript_seq INTEGER NOT NULL,
	seq            INTEGER NOT NULL,
	PRIMARY KEY (session, transcript_seq),
	UNIQUE (session, seq)
) STRICT, WITHOUT ROWID`

// TranscriptEntry is an entry that says whether its record is displayed.
type TranscriptEntry struct {
	Entry
	Shown bool
}

// TranscriptRecord is a journal record with its place in the transcript.
type TranscriptRecord struct {
	Record
	// TranscriptSeq is 0 for a record that is not displayed.
	TranscriptSeq uint64
}

// TranscriptCursor is a reader's place in the transcript of one session. Its
// Seq counts displayed records only: it is not a Cursor and never becomes one.
type TranscriptCursor struct {
	Session   string
	HostEpoch string
	Seq       uint64
}

// TranscriptReplay is what a transcript reader needs to catch up. Its fields
// mean the same as in Replay, but every number counts displayed records.
type TranscriptReplay struct {
	Reset      Reset
	CutThrough uint64
	Snapshot   Payload
	Records    []TranscriptRecord
	Head       uint64
	Next       TranscriptCursor
}

// AppendTranscript is Append for a mix of displayed and other records. The
// records and their places in the transcript become durable together.
func (s *Store) AppendTranscript(ctx context.Context, session string, entries ...TranscriptEntry) ([]TranscriptRecord, error) {
	plain := make([]Entry, len(entries))
	for i, e := range entries {
		plain[i] = e.Entry
	}
	out := make([]TranscriptRecord, len(entries))
	err := s.write(ctx, func(tx *sql.Tx) error {
		records, err := s.appendTx(ctx, tx, session, plain)
		if err != nil {
			return err
		}
		for i, r := range records {
			out[i].Record = r
			if entries[i].Shown {
				if out[i].TranscriptSeq, err = s.showTx(ctx, tx, session, r.Seq); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("append to the host journal: %w", err)
	}
	return out, nil
}

// showTx gives a record the next place in the transcript, inside the
// transaction that appended it.
func (s *Store) showTx(ctx context.Context, tx *sql.Tx, session string, seq uint64) (uint64, error) {
	if _, err := tx.ExecContext(ctx, createTranscript); err != nil {
		return 0, err
	}
	var next uint64
	if err := tx.QueryRowContext(ctx, `
INSERT INTO transcript (session, transcript_seq, seq)
SELECT ?1, COALESCE(MAX(transcript_seq), 0) + 1, ?2 FROM transcript WHERE session = ?1
RETURNING transcript_seq`, session, seq).Scan(&next); err != nil {
		return 0, err
	}
	s.step("show record")
	return next, nil
}

// ReadTranscript returns the displayed records after the cursor, at most limit
// and a bounded number of bytes. A cursor with only a session starts from the
// beginning. A session without displayed records has an empty transcript.
func (s *Store) ReadTranscript(ctx context.Context, cursor TranscriptCursor, limit int) (TranscriptReplay, error) {
	if err := checkText("session", cursor.Session, maxID, false); err != nil {
		return TranscriptReplay{}, err
	}
	if limit < 1 || limit > maxPage {
		return TranscriptReplay{}, fmt.Errorf("%w: a read takes 1 to %d records, not %d", ErrInvalid, maxPage, limit)
	}
	replay, err := s.readTranscript(ctx, cursor, limit)
	if err != nil {
		return TranscriptReplay{}, fmt.Errorf("read the transcript in the host journal: %w", describe(err))
	}
	return replay, nil
}

func (s *Store) readTranscript(ctx context.Context, cursor TranscriptCursor, limit int) (TranscriptReplay, error) {
	// One transaction, so a cut cannot fall between the snapshot and the tail.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return TranscriptReplay{}, err
	}
	defer func() { _ = tx.Rollback() }()
	return s.transcriptAfter(ctx, tx, cursor, limit)
}

func (s *Store) transcriptAfter(ctx context.Context, tx *sql.Tx, cursor TranscriptCursor, limit int) (TranscriptReplay, error) {
	replay, snapshot, indexed, err := transcriptBounds(ctx, tx, cursor.Session)
	if err != nil {
		return TranscriptReplay{}, err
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
		if after = replay.CutThrough; after > 0 {
			replay.Snapshot = blob(snapshot)
		}
	}
	if indexed {
		if replay.Records, err = s.transcriptTail(ctx, tx, cursor.Session, after, limit); err != nil {
			return TranscriptReplay{}, err
		}
	}
	next := after + uint64(len(replay.Records))
	if len(replay.Records) == 0 && next != replay.Head {
		return TranscriptReplay{}, fmt.Errorf("%w: displayed record %d is missing", ErrDamaged, next+1)
	}
	replay.Next = TranscriptCursor{Session: cursor.Session, HostEpoch: s.epoch, Seq: next}
	return replay, nil
}

// transcriptBounds reads the first and last number that a session's transcript
// has, and the snapshot of its last cut.
func transcriptBounds(ctx context.Context, tx *sql.Tx, session string) (replay TranscriptReplay, snapshot []byte, indexed bool, err error) {
	var cut uint64
	err = tx.QueryRowContext(ctx, "SELECT cut, snapshot FROM sessions WHERE session = ?", session).Scan(&cut, &snapshot)
	if errors.Is(err, sql.ErrNoRows) {
		return replay, nil, false, ErrNoSession
	}
	if err != nil {
		return replay, nil, false, err
	}
	// The first displayed record makes the table; a read never writes.
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM sqlite_schema WHERE type = 'table' AND name = 'transcript')").Scan(&indexed); err != nil {
		return replay, nil, false, err
	}
	if indexed {
		if err := tx.QueryRowContext(ctx, `
SELECT COALESCE(MAX(transcript_seq), 0), COALESCE(MAX(transcript_seq) FILTER (WHERE seq <= ?2), 0)
FROM transcript WHERE session = ?1`, session, cut).Scan(&replay.Head, &replay.CutThrough); err != nil {
			return replay, nil, false, err
		}
	}
	return replay, snapshot, indexed, nil
}

func (s *Store) transcriptTail(ctx context.Context, tx *sql.Tx, session string, after uint64, limit int) ([]TranscriptRecord, error) {
	// The outer join keeps a row whose record is gone, so that it is reported
	// and not skipped.
	rows, err := tx.QueryContext(ctx, `
SELECT t.transcript_seq, r.seq IS NOT NULL, t.seq, COALESCE(r.schema, 0), COALESCE(r.host_epoch, ''), COALESCE(r.generation, 0),
       COALESCE(r.run, ''), COALESCE(r.task, ''), COALESCE(r.turn, ''), COALESCE(r.call, ''), COALESCE(r.kind, ''), COALESCE(r.at, 0), r.payload
FROM transcript t LEFT JOIN records r ON r.session = t.session AND r.seq = t.seq
WHERE t.session = ? AND t.transcript_seq > ? ORDER BY t.transcript_seq LIMIT ?`, session, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []TranscriptRecord
	size := 0
	for size < maxPageBytes && rows.Next() {
		r := TranscriptRecord{Record: Record{Project: s.project, Session: session}}
		var there bool
		var at int64
		var payload []byte
		if err := rows.Scan(&r.TranscriptSeq, &there, &r.Seq, &r.Schema, &r.HostEpoch, &r.Generation, &r.Run, &r.Task, &r.Turn, &r.Call, &r.Kind, &at, &payload); err != nil {
			return nil, err
		}
		after++
		if !there || r.TranscriptSeq != after {
			return nil, fmt.Errorf("%w: displayed record %d is missing", ErrDamaged, after)
		}
		r.At, r.Payload = time.Unix(0, at).UTC(), blob(payload)
		size += len(payload)
		records = append(records, r)
	}
	return records, rows.Err()
}
