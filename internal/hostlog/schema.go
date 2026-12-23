// Package hostlog keeps the durable, private journal of a project's host: one
// numbered sequence of records per session, stored beside the project's state
// database and separate from it.
//
// Payloads are opaque. The package never reads, changes or masks them, so a
// caller must mask secrets before it appends. Errors and formatted records
// never contain payload bytes.
package hostlog

import (
	"errors"
	"fmt"
	"io"
	"math"
	"time"
)

// SchemaVersion is the newest journal format this build reads and writes.
const SchemaVersion = 1

// FileName is the journal's name inside a project's state folder.
const FileName = "host-journal.db"

// Size limits. Everything over a limit is refused, never shortened.
const (
	MaxPayload      = 1 << 20   // one record's payload
	MaxSnapshot     = 8 << 20   // one session's snapshot
	MaxBatch        = 256       // records in one Append
	MaxBatchBytes   = 8 << 20   // payload bytes in one Append
	DefaultMaxBytes = 256 << 20 // the whole journal, see Options.MaxBytes

	maxID   = 128
	maxLink = 256
	maxKind = 64
)

// applicationID marks the SQLite file as a host journal ("MHJ1").
const applicationID = 0x4d484a31

var (
	// ErrInUse means another process, or another Store, writes this journal.
	ErrInUse = errors.New("the host journal is in use by another Marshal host")
	// ErrNewerSchema means a newer Marshal wrote the journal. It is left as it is.
	ErrNewerSchema = errors.New("the host journal was written by a newer Marshal")
	// ErrNotJournal means the file is not this project's host journal.
	ErrNotJournal = errors.New("the file is not this project's host journal")
	// ErrDamaged means the journal's content is incomplete or contradictory.
	ErrDamaged = errors.New("the host journal is damaged")
	// ErrFull means the journal reached its size limit. Cut a session to go on.
	ErrFull = errors.New("the host journal reached its size limit")
	// ErrNoSpace means the disk has no room for the write.
	ErrNoSpace = errors.New("no space left for the host journal")
	// ErrInvalid means the caller passed a value the journal does not accept.
	ErrInvalid = errors.New("invalid host journal value")
	// ErrNoSession means nothing was ever recorded for the session.
	ErrNoSession = errors.New("the host journal has no such session")
)

// Payload is opaque record content. Package fmt prints only its size.
// encoding/json does write the content, so never log a record as JSON.
type Payload []byte

// Format implements fmt.Formatter for every verb.
func (p Payload) Format(w fmt.State, _ rune) {
	_, _ = io.WriteString(w, fmt.Sprintf("[%d bytes]", len(p)))
}

// Entry is what a caller appends. The journal adds the rest of the Record.
type Entry struct {
	// Generation numbers the provider process of this session. An entry of an
	// older generation is recorded like any other; its reader must not apply it.
	Generation uint64
	// Optional links.
	Run, Task, Turn, Call string
	Kind                  string
	Payload               Payload
}

// Record is one stored journal entry with its full envelope.
type Record struct {
	Schema  int
	Project string
	Session string
	// Seq starts at 1 in each session, has no gaps and never restarts.
	Seq uint64
	// HostEpoch identifies the host run that wrote the record.
	HostEpoch             string
	Generation            uint64
	Run, Task, Turn, Call string
	Kind                  string
	At                    time.Time // UTC
	Payload               Payload
}

// createTables is the complete first format. A table that is added after the
// first release needs a new SchemaVersion and a migration instead. The parts
// stand beside the code that uses them; the queue's trigger needs the receipts.
const createTables = createRecords + createReceipts + createQueue + createDecisions + createCheckpoints + createTranscript

const createRecords = `
CREATE TABLE journal (
	only    INTEGER PRIMARY KEY CHECK (only = 1),
	project TEXT NOT NULL
) STRICT;
-- head and cut outlive the records, so numbering never restarts. The snapshot
-- stands for records 1 to cut, which are gone.
CREATE TABLE sessions (
	session  TEXT PRIMARY KEY,
	head     INTEGER NOT NULL,
	cut      INTEGER NOT NULL DEFAULT 0,
	snapshot BLOB,
	CHECK (cut >= 0 AND head >= cut AND (cut = 0) = (snapshot IS NULL))
) STRICT;
CREATE TABLE records (
	session    TEXT NOT NULL,
	seq        INTEGER NOT NULL,
	schema     INTEGER NOT NULL,
	host_epoch TEXT NOT NULL,
	generation INTEGER NOT NULL,
	run        TEXT NOT NULL,
	task       TEXT NOT NULL,
	turn       TEXT NOT NULL,
	call       TEXT NOT NULL,
	kind       TEXT NOT NULL,
	at         INTEGER NOT NULL,
	payload    BLOB NOT NULL,
	PRIMARY KEY (session, seq)
) STRICT;`

// checkText accepts printable ASCII without spaces. The error names the field
// and not the value.
func checkText(field, value string, limit int, optional bool) error {
	if value == "" && !optional {
		return fmt.Errorf("%w: %s is empty", ErrInvalid, field)
	}
	if len(value) > limit {
		return fmt.Errorf("%w: %s is longer than %d bytes", ErrInvalid, field, limit)
	}
	for i := 0; i < len(value); i++ {
		if value[i] <= ' ' || value[i] > '~' {
			return fmt.Errorf("%w: %s has a character that is not printable ASCII", ErrInvalid, field)
		}
	}
	return nil
}

func checkEntries(entries []Entry) error {
	if len(entries) == 0 || len(entries) > MaxBatch {
		return fmt.Errorf("%w: an append takes 1 to %d records, not %d", ErrInvalid, MaxBatch, len(entries))
	}
	total := 0
	for i := range entries {
		e := &entries[i]
		if err := errors.Join(
			checkText("kind", e.Kind, maxKind, false),
			checkText("run", e.Run, maxLink, true),
			checkText("task", e.Task, maxLink, true),
			checkText("turn", e.Turn, maxLink, true),
			checkText("call", e.Call, maxLink, true),
		); err != nil {
			return err
		}
		if e.Generation > math.MaxInt64 {
			return fmt.Errorf("%w: generation is too large", ErrInvalid)
		}
		if len(e.Payload) > MaxPayload {
			return fmt.Errorf("%w: a payload of %d bytes is over the limit of %d", ErrInvalid, len(e.Payload), MaxPayload)
		}
		total += len(e.Payload)
	}
	if total > MaxBatchBytes {
		return fmt.Errorf("%w: %d payload bytes in one append are over the limit of %d", ErrInvalid, total, MaxBatchBytes)
	}
	return nil
}

// blob keeps an empty payload an empty value; the driver stores nil as NULL.
func blob(p Payload) []byte {
	if p == nil {
		return []byte{}
	}
	return p
}
