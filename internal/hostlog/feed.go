package hostlog

import (
	"context"
	"database/sql"
	"fmt"
)

// FeedPage is a part of a transcript and the open messages of the queue, both
// read at the same moment. So a message never shows as waiting beside its own
// answer, and none is missing between the two.
type FeedPage struct {
	TranscriptReplay
	Queue []QueuedMessage
}

// ReadFeed is ReadTranscript together with OpenQueued.
func (s *Store) ReadFeed(ctx context.Context, cursor TranscriptCursor, limit int) (FeedPage, error) {
	return s.feed(ctx, cursor.Session, limit, func(tx *sql.Tx) (TranscriptReplay, error) {
		return s.transcriptAfter(ctx, tx, cursor, limit)
	})
}

// ReadFeedBefore returns the last displayed records with a number below before,
// in their order: at most limit and a bounded number of bytes. A number past the
// end reads the newest records. Next is the place after them, and there is
// nothing earlier when the first record follows CutThrough.
func (s *Store) ReadFeedBefore(ctx context.Context, session string, before uint64, limit int) (FeedPage, error) {
	return s.feed(ctx, session, limit, func(tx *sql.Tx) (TranscriptReplay, error) {
		return s.transcriptBefore(ctx, tx, session, before, limit)
	})
}

func (s *Store) feed(ctx context.Context, session string, limit int, read func(*sql.Tx) (TranscriptReplay, error)) (FeedPage, error) {
	if err := checkText("session", session, maxID, false); err != nil {
		return FeedPage{}, err
	}
	if limit < 1 || limit > maxPage {
		return FeedPage{}, fmt.Errorf("%w: a read takes 1 to %d records, not %d", ErrInvalid, maxPage, limit)
	}
	fail := func(err error) (FeedPage, error) {
		return FeedPage{}, fmt.Errorf("read a conversation in the host journal: %w", describe(err))
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fail(err)
	}
	defer func() { _ = tx.Rollback() }()
	var page FeedPage
	if page.TranscriptReplay, err = read(tx); err != nil {
		return fail(err)
	}
	if page.Queue, err = readQueued(ctx, tx, openQueued, session); err != nil {
		return fail(err)
	}
	return page, nil
}

func (s *Store) transcriptBefore(ctx context.Context, tx *sql.Tx, session string, before uint64, limit int) (TranscriptReplay, error) {
	replay, _, indexed, err := transcriptBounds(ctx, tx, session)
	if err != nil {
		return TranscriptReplay{}, err
	}
	last := replay.Head
	if before <= last {
		last = max(before, 1) - 1
	}
	after := last
	if indexed && last > replay.CutThrough {
		if after, err = pageStart(ctx, tx, session, replay.CutThrough, last, limit); err != nil {
			return TranscriptReplay{}, err
		}
		if replay.Records, err = s.transcriptTail(ctx, tx, session, after, int(last-after)); err != nil {
			return TranscriptReplay{}, err
		}
		if uint64(len(replay.Records)) != last-after {
			return TranscriptReplay{}, fmt.Errorf("%w: displayed record %d is missing", ErrDamaged, after+uint64(len(replay.Records))+1)
		}
	}
	replay.Next = TranscriptCursor{Session: session, HostEpoch: s.epoch, Seq: last}
	return replay, nil
}

// pageStart returns the number before the first record of a page that ends with
// last. The page has at least one record.
func pageStart(ctx context.Context, tx *sql.Tx, session string, cut, last uint64, limit int) (uint64, error) {
	rows, err := tx.QueryContext(ctx, `
SELECT COALESCE(LENGTH(r.payload), 0)
FROM transcript t LEFT JOIN records r ON r.session = t.session AND r.seq = t.seq
WHERE t.session = ? AND t.transcript_seq > ? AND t.transcript_seq <= ? ORDER BY t.transcript_seq DESC LIMIT ?`, session, cut, last, limit)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	after, size := last, 0
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return 0, err
		}
		if size += n; size >= maxPageBytes && after != last {
			break
		}
		after--
	}
	return after, rows.Err()
}
