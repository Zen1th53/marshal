package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"time"
)

// A Store keeps one pooled SQLite connection, and the Board repaints from
// it. A statement that waits in SQLite's busy handler for another handle's
// writer lock keeps that connection, and every repaint queued behind it,
// for up to the busy timeout. Console journal writes therefore try without
// the busy handler, hand the connection back between attempts and keep
// trying for the same time the busy handler would have waited. Their
// outcome and their atomic statements are unchanged; only the wait moved.

// sqliteBusyWait matches the busy_timeout every pooled connection gets from
// withConnectionSettings.
const (
	sqliteBusyWait          = 5 * time.Second
	restoreSQLiteBusyPragma = "PRAGMA busy_timeout = 5000"
)

// withoutHoldingReaders is the store's database for these writes.
type withoutHoldingReaders struct{ s *Store }

func (s *Store) withoutHoldingReaders() withoutHoldingReaders { return withoutHoldingReaders{s} }

// ExecContext runs one autocommit write without parking the pooled
// connection while another handle holds the writer lock.
func (w withoutHoldingReaders) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	deadline := time.Now().Add(sqliteBusyWait)
	for attempt := 0; ; attempt++ {
		result, err := w.s.execWithoutBusyWait(ctx, query, args...)
		if !isSQLiteBusy(err) || !time.Now().Before(deadline) {
			return result, err
		}
		if err := waitWithoutHoldingReaders(ctx, attempt); err != nil {
			return nil, err
		}
	}
}

func (s *Store) execWithoutBusyWait(ctx context.Context, query string, args ...any) (sql.Result, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "PRAGMA busy_timeout = 0"); err != nil {
		return nil, err
	}
	result, err := conn.ExecContext(ctx, query, args...)
	restoreSQLiteBusyWait(ctx, conn)
	return result, err
}

// BeginTx starts a write transaction (BEGIN IMMEDIATE) the same way. Once
// it holds the writer lock, its statements wait under the usual busy
// timeout. The caller closes the returned connection after the transaction.
func (w withoutHoldingReaders) BeginTx(ctx context.Context) (*sql.Conn, *sql.Tx, error) {
	deadline := time.Now().Add(sqliteBusyWait)
	for attempt := 0; ; attempt++ {
		conn, err := w.s.db.Conn(ctx)
		if err != nil {
			return nil, nil, err
		}
		tx, err := beginWithoutBusyWait(ctx, conn)
		if err == nil {
			return conn, tx, nil
		}
		_ = conn.Close()
		if !isSQLiteBusy(err) || !time.Now().Before(deadline) {
			return nil, nil, err
		}
		if err := waitWithoutHoldingReaders(ctx, attempt); err != nil {
			return nil, nil, err
		}
	}
}

func beginWithoutBusyWait(ctx context.Context, conn *sql.Conn) (*sql.Tx, error) {
	if _, err := conn.ExecContext(ctx, "PRAGMA busy_timeout = 0"); err != nil {
		return nil, err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		restoreSQLiteBusyWait(ctx, conn)
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, restoreSQLiteBusyPragma); err != nil {
		_ = tx.Rollback()
		discardSQLiteConn(conn)
		return nil, err
	}
	return tx, nil
}

// restoreSQLiteBusyWait gives the connection its busy timeout back before it
// returns to the pool. A connection that cannot be restored is discarded,
// so no later writer on the store fails at once instead of waiting.
func restoreSQLiteBusyWait(ctx context.Context, conn *sql.Conn) {
	if _, err := conn.ExecContext(context.WithoutCancel(ctx), restoreSQLiteBusyPragma); err != nil {
		discardSQLiteConn(conn)
	}
}

func discardSQLiteConn(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}

// The connection is free while this waits; the steps stay short so the
// write still gets the lock soon after it is released.
func waitWithoutHoldingReaders(ctx context.Context, attempt int) error {
	timer := time.NewTimer(time.Duration(min(attempt+1, 5)) * 5 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
