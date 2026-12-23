package hostlog

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Options configure Open.
type Options struct {
	// Project is the opaque id of the project the journal belongs to.
	Project string
	// HostEpoch identifies this host run. Empty means a new random id.
	HostEpoch string
	// MaxBytes limits the space the journal uses. Zero means DefaultMaxBytes.
	// Nothing is removed to stay below it: an append over the limit is refused
	// with ErrFull until Cut frees space. New messages are refused a little
	// earlier, and what closes something open a little later; see Settling.
	MaxBytes int64

	// step is called between write steps, so tests can stop the process there.
	step func(string)
}

// Store is the only writer of one journal. It is safe for concurrent use.
type Store struct {
	db       *sql.DB
	lock     *os.File
	project  string
	epoch    string
	maxBytes int64
	step     func(string)
	// cleared: a message's text left the tables and is still in the write-ahead log.
	cleared  atomic.Bool
	close    sync.Once
	closeErr error
}

// Open opens the journal at path, or creates it in an existing folder. The
// caller chooses a path inside the project's private state folder. A kernel
// lock beside the file admits one Store at a time; it ends with the process.
func Open(ctx context.Context, path string, options Options) (*Store, error) {
	if err := checkText("project", options.Project, maxID, false); err != nil {
		return nil, err
	}
	if options.HostEpoch == "" {
		var id [16]byte
		_, _ = rand.Read(id[:]) // never fails; it stops the program instead
		options.HostEpoch = hex.EncodeToString(id[:])
	}
	if err := checkText("host epoch", options.HostEpoch, maxID, false); err != nil {
		return nil, err
	}
	if options.MaxBytes < 0 {
		return nil, fmt.Errorf("%w: the size limit is negative", ErrInvalid)
	}
	if options.MaxBytes == 0 {
		options.MaxBytes = DefaultMaxBytes
	}
	if options.step == nil {
		options.step = func(string) {}
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("find the host journal: %w", err)
	}
	// The lock comes first: opening and closing the database file a second
	// time in one process would drop SQLite's own locks on it.
	lock, err := acquireLock(path + ".lock")
	if err != nil {
		return nil, err
	}
	s := &Store{lock: lock, project: options.Project, epoch: options.HostEpoch, maxBytes: options.MaxBytes, step: options.step}
	if err := s.open(ctx, path); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// HostEpoch returns the id of this host run.
func (s *Store) HostEpoch() string { return s.epoch }

// Close closes the journal and lets another host open it. Closing twice is safe.
func (s *Store) Close() error {
	s.close.Do(func() {
		if s.db != nil {
			s.closeErr = s.db.Close()
		}
		s.closeErr = errors.Join(s.closeErr, s.lock.Close())
	})
	return s.closeErr
}

// acquireLock never removes the lock file: a new inode would let two hosts
// hold different locks.
func acquireLock(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the host journal lock: %w", err)
	}
	if err := secureFile(path); err != nil {
		_ = file.Close()
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrInUse
		}
		return nil, fmt.Errorf("lock the host journal: %w", err)
	}
	return file, nil
}

// secureFile refuses anything but the user's own plain file and closes it to
// everyone else. It works on the name: see Open about descriptors.
func secureFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || stat.Nlink != 1 || int(stat.Uid) != os.Geteuid() {
		return fmt.Errorf("%w: %s is not a plain file of this user", ErrNotJournal, filepath.Base(path))
	}
	if info.Mode().Perm() == 0o600 {
		return nil
	}
	return os.Chmod(path, 0o600)
}

func (s *Store) open(ctx context.Context, path string) error {
	_, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		err = s.create(ctx, path)
	}
	if err != nil {
		return err
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := secureFile(path + suffix); err != nil && (suffix == "" || !errors.Is(err, os.ErrNotExist)) {
			return err
		}
	}
	if err := s.probe(ctx, path); err != nil {
		return err
	}
	if s.db, err = openDB(path, "rw"); err != nil {
		return err
	}
	return s.verify(ctx)
}

func openDB(path, mode string) (*sql.DB, error) {
	uri := url.URL{Scheme: "file", Path: path}
	uri.RawQuery = url.Values{
		"mode":    {mode},
		"_txlock": {"immediate"},
		// secure_delete overwrites removed records instead of leaving them in
		// free pages.
		"_pragma": {"busy_timeout(5000)", "synchronous(FULL)", "secure_delete(1)"},
	}.Encode()
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, fmt.Errorf("open the host journal: %w", err)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// create prepares a complete empty journal under another name and then renames
// it, so a file at path is never half made.
func (s *Store) create(ctx context.Context, path string) error {
	// An empty log is harmless; a read-only look at a journal can leave one.
	if info, err := os.Lstat(path + "-wal"); err == nil && info.Size() > 0 {
		return fmt.Errorf("%w: its main file is missing, but its write-ahead log is there", ErrDamaged)
	}
	draft := path + ".new"
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		if err := os.Remove(draft + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("clear an unfinished host journal: %w", err)
		}
	}
	// SQLite gives its side files the mode of this file.
	file, err := os.OpenFile(draft, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("create the host journal: %w", err)
	}
	if err := file.Close(); err != nil {
		return err
	}
	s.step("create file")
	if err := s.fill(ctx, draft); err != nil {
		return fmt.Errorf("create the host journal: %w", describe(err))
	}
	if _, err := os.Lstat(draft + "-wal"); !errors.Is(err, os.ErrNotExist) {
		return errors.New("create the host journal: its write-ahead log was not merged")
	}
	s.step("create tables")
	if err := syncPath(draft); err != nil {
		return err
	}
	if err := os.Rename(draft, path); err != nil {
		return fmt.Errorf("create the host journal: %w", err)
	}
	s.step("create rename")
	return syncPath(filepath.Dir(path))
}

func (s *Store) fill(ctx context.Context, path string) (err error) {
	db, err := openDB(path, "rw")
	if err != nil {
		return err
	}
	// The last close moves the write-ahead log into the file, so it matters.
	defer func() { err = errors.Join(err, db.Close()) }()
	if _, err := db.ExecContext(ctx, "PRAGMA journal_mode = WAL"); err != nil {
		return err
	}
	s.step("create mode")
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, createTables); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO journal (only, project) VALUES (1, ?)", s.project); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA application_id = %d; PRAGMA user_version = %d", applicationID, SchemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

func syncPath(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

// probe decides, without write access, whether this build may use the file. A
// writable connection could already change a journal that must stay as it is.
func (s *Store) probe(ctx context.Context, path string) error {
	db, err := openDB(path, "ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var application, version int64
	if err := db.QueryRowContext(ctx, "SELECT application_id, user_version FROM pragma_application_id, pragma_user_version").Scan(&application, &version); err != nil {
		return fmt.Errorf("read the host journal: %w", describe(err))
	}
	if application != applicationID || version < 1 {
		return ErrNotJournal
	}
	if version > SchemaVersion {
		return fmt.Errorf("%w: it has format %d and this version reads up to %d; update Marshal to open it", ErrNewerSchema, version, SchemaVersion)
	}
	var project string
	if err := db.QueryRowContext(ctx, "SELECT project FROM journal").Scan(&project); err != nil {
		return fmt.Errorf("read the host journal: %w", describe(err))
	}
	if project != s.project {
		return fmt.Errorf("%w: it belongs to another project", ErrNotJournal)
	}
	return nil
}

// verify refuses a journal whose pages or numbering do not add up.
func (s *Store) verify(ctx context.Context) error {
	var result string
	if err := s.db.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&result); err != nil {
		return fmt.Errorf("check the host journal: %w", describe(err))
	}
	if result != "ok" {
		return fmt.Errorf("%w: its pages do not pass the integrity check", ErrDamaged)
	}
	// (session, seq) is unique, so the right first, last and count mean no gap.
	var broken, newest int64
	if err := s.db.QueryRowContext(ctx, `
WITH kept AS (SELECT session, MIN(seq) AS first, MAX(seq) AS last, COUNT(*) AS n FROM records GROUP BY session)
SELECT (SELECT COUNT(*) FROM sessions LEFT JOIN kept USING (session)
        WHERE head - cut != COALESCE(n, 0) OR (n > 0 AND (first != cut + 1 OR last != head)))
     + (SELECT COUNT(*) FROM kept WHERE session NOT IN (SELECT session FROM sessions)),
       (SELECT COALESCE(MAX(schema), 0) FROM records)`).Scan(&broken, &newest); err != nil {
		return fmt.Errorf("check the host journal: %w", describe(err))
	}
	if newest > SchemaVersion {
		return ErrNewerSchema
	}
	if broken != 0 {
		return fmt.Errorf("%w: the numbering of %d sessions has gaps", ErrDamaged, broken)
	}
	return nil
}

// Append adds entries to a session as its next records, all or none, and
// returns them once they are durable. Publish only what it returned.
//
// After an error nothing was numbered or can be read. One case stays open: if
// the disk fails during the final write and the machine then stops, the whole
// batch may still be there after the next Open. Part of it never is.
func (s *Store) Append(ctx context.Context, session string, entries ...Entry) ([]Record, error) {
	var records []Record
	err := s.write(ctx, func(tx *sql.Tx) (err error) {
		records, err = s.appendTx(ctx, tx, session, entries)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("append to the host journal: %w", err)
	}
	return records, nil
}

// appendTx numbers and inserts entries inside a caller's transaction.
func (s *Store) appendTx(ctx context.Context, tx *sql.Tx, session string, entries []Entry) ([]Record, error) {
	if err := errors.Join(checkText("session", session, maxID, false), checkEntries(entries)); err != nil {
		return nil, err
	}
	var head uint64
	if err := tx.QueryRowContext(ctx, "SELECT head FROM sessions WHERE session = ?", session).Scan(&head); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	at := time.Unix(0, time.Now().UnixNano()).UTC()
	records := make([]Record, len(entries))
	for i, e := range entries {
		head++
		if _, err := tx.ExecContext(ctx, `
INSERT INTO records (session, seq, schema, host_epoch, generation, run, task, turn, call, kind, at, payload)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			session, head, SchemaVersion, s.epoch, e.Generation, e.Run, e.Task, e.Turn, e.Call, e.Kind, at.UnixNano(), blob(e.Payload)); err != nil {
			return nil, err
		}
		records[i] = Record{
			Schema: SchemaVersion, Project: s.project, Session: session, Seq: head,
			HostEpoch: s.epoch, Generation: e.Generation,
			Run: e.Run, Task: e.Task, Turn: e.Turn, Call: e.Call,
			Kind: e.Kind, At: at, Payload: append(Payload{}, e.Payload...),
		}
		s.step("insert record")
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO sessions (session, head) VALUES (?, ?)
ON CONFLICT (session) DO UPDATE SET head = excluded.head`, session, head); err != nil {
		return nil, err
	}
	s.step("move head")
	return records, nil
}

// Cut removes a session's records up to and including through and keeps
// snapshot in their place, in one step. The snapshot is the caller's opaque
// summary of everything up to through. Numbering goes on unchanged.
//
// Nothing else removes records. Keep the history of a session whole for as long
// as its readers cannot start from a snapshot.
func (s *Store) Cut(ctx context.Context, session string, through uint64, snapshot Payload) error {
	return s.cut(ctx, session, through, snapshot, nil)
}

// cut asks may, if there is one, inside the transaction that removes.
func (s *Store) cut(ctx context.Context, session string, through uint64, snapshot Payload, may func(tx *sql.Tx, head uint64) error) error {
	if err := checkText("session", session, maxID, false); err != nil {
		return err
	}
	if len(snapshot) > MaxSnapshot {
		return fmt.Errorf("%w: a snapshot of %d bytes is over the limit of %d", ErrInvalid, len(snapshot), MaxSnapshot)
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		var head, cut uint64
		err := tx.QueryRowContext(ctx, "SELECT head, cut FROM sessions WHERE session = ?", session).Scan(&head, &cut)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoSession
		}
		if err != nil {
			return err
		}
		if through <= cut || through > head {
			return fmt.Errorf("%w: cannot cut through %d, the session holds records %d to %d", ErrInvalid, through, cut+1, head)
		}
		if may != nil {
			if err := may(tx, head); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM records WHERE session = ? AND seq <= ?", session, through); err != nil {
			return err
		}
		if err := dropCut(ctx, tx, session, through); err != nil {
			return err
		}
		s.step("remove records")
		if _, err := tx.ExecContext(ctx, "UPDATE sessions SET cut = ?, snapshot = ? WHERE session = ?", through, blob(snapshot), session); err != nil {
			return err
		}
		s.step("save snapshot")
		return nil
	})
	if err != nil {
		return fmt.Errorf("cut the host journal: %w", err)
	}
	// Removed payloads also sit in the write-ahead log. The cut is already
	// durable, so a failure here only leaves them until the next checkpoint.
	_, _ = s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	return nil
}

// write runs change in one durable transaction within the size limit.
func (s *Store) write(ctx context.Context, change func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return describe(err)
	}
	defer func() { _ = tx.Rollback() }()
	s.step("begin")
	before, err := usedBytes(ctx, tx)
	if err != nil {
		return describe(err)
	}
	if err := change(tx); err != nil {
		return describe(err)
	}
	after, err := usedBytes(ctx, tx)
	if err != nil {
		return describe(err)
	}
	// A change that frees space must pass even when the journal is over a
	// limit that was lowered.
	if after > s.allowed(ctx) && after > before {
		return fmt.Errorf("%w of %d bytes", ErrFull, s.maxBytes)
	}
	s.step("before commit")
	if err := tx.Commit(); err != nil {
		return describe(err)
	}
	s.step("after commit")
	return nil
}

// usedBytes counts the pages in use. The file keeps freed pages and fills them
// again before it grows.
func usedBytes(ctx context.Context, tx *sql.Tx) (int64, error) {
	var used int64
	err := tx.QueryRowContext(ctx, "SELECT (page_count - freelist_count) * page_size FROM pragma_page_count, pragma_freelist_count, pragma_page_size").Scan(&used)
	return used, err
}

// describe adds the journal's own error to the SQLite results a caller has to
// tell apart.
func describe(err error) error {
	var failure *sqlite.Error
	if !errors.As(err, &failure) {
		return err
	}
	switch failure.Code() & 0xff {
	case sqlite3.SQLITE_FULL:
		return fmt.Errorf("%w: %w", ErrNoSpace, err)
	case sqlite3.SQLITE_CORRUPT, sqlite3.SQLITE_NOTADB:
		return fmt.Errorf("%w: %w", ErrDamaged, err)
	}
	return err
}
