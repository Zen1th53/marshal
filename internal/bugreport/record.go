package bugreport

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Failure sources: where a record came from.
const (
	SourceError     = "error"      // a reportable error reached the CLI
	SourceRecover   = "recover"    // a panic recovered at the CLI entry
	SourceCrashFile = "crash_file" // a crash the Go runtime wrote to the crash file
	SourceTUIChild  = "tui_child"  // the Board's stderr and status, as versions before 1.1.0 recorded them
)

// Failure is what a caller knows about a failure when it happens.
type Failure struct {
	Kind       string
	ErrorClass string
	// Command is the top-level subcommand; anything not in the known list
	// is stored as "other". Arguments are never recorded.
	Command  string
	ExitCode int
	Source   string
	// Stack holds function names; entries outside the Marshal module are
	// dropped.
	Stack []string
	// ProjectRoot lets a report started from another folder (~) find this
	// project's logs. It stays on this machine: no report or payload
	// carries it.
	ProjectRoot string
	// TUIInstance identifies one supervised launch and stays local with ProjectRoot.
	TUIInstance string
	// At is when it happened; zero means now.
	At time.Time
	// AutoReportBlocked keeps an opted-out or unverified failure local.
	AutoReportBlocked bool
	// before bounds the time of a crash imported from an older shared log.
	before time.Time
}

// FailureRecord is one stored failure. It holds only structured fields; the
// error text, stderr and panic message are never stored.
type FailureRecord struct {
	ID                string      `json:"id"`
	Sig               string      `json:"sig"`
	Kind              string      `json:"kind"`
	ErrorClass        string      `json:"error_class"`
	Command           string      `json:"command"`
	ExitCode          int         `json:"exit_code"`
	Source            string      `json:"source"`
	Stack             []string    `json:"stack"`
	OccurredAt        time.Time   `json:"occurred_at"`
	Env               Environment `json:"env"`
	ProjectRoot       string      `json:"project_root,omitempty"`
	TUIInstance       string      `json:"tui_instance,omitempty"`
	Noticed           bool        `json:"noticed,omitempty"`
	AutoReportBlocked bool        `json:"auto_report_blocked"`
}

// UnmarshalJSON keeps old records local when they lack opt-out provenance.
func (r *FailureRecord) UnmarshalJSON(data []byte) error {
	type record FailureRecord
	decoded := record{AutoReportBlocked: true}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*r = FailureRecord(decoded)
	return nil
}

// knownCommands are the top-level commands a record may name.
var knownCommands = map[string]bool{
	"telemetry": true, "version": true, "update": true, "init": true, "doctor": true,
	"serve": true, "daemon": true, "board": true, "status": true, "agent": true,
	"agents": true, "tasks": true, "task": true, "run": true, "logs": true,
	"cancel": true, "events": true, "artifacts": true, "verify": true,
	"reconcile": true, "adapter": true, "mcp": true, "auth": true, "legal": true,
	"state": true, "architecture": true, "egm": true, "memory": true,
	"setup": true, "help": true, "tui": true, "codex": true, "claude": true,
	"opencode": true, "agy": true, "report": true,
}

// CommandName maps a top-level argument to a stored command name: the bare
// `marshal` is "tui", an unknown word is "other".
func CommandName(arg string) string {
	if arg == "" {
		return "tui"
	}
	if knownCommands[arg] {
		return arg
	}
	return "other"
}

// Error marks a failure worth a report. The CLI records it and prints the
// "Error MR-… To report it: marshal report" hint; everything else is an
// ordinary error and gets no id.
type Error struct {
	Kind       string
	ErrorClass string
	// ExitCode, when non-zero, is the failed child's status.
	ExitCode int
	// Source is where the failure was seen; empty means SourceError.
	Source            string
	Stack             []string
	At                time.Time
	AutoReportBlocked bool
	ProjectRoot       string
	TUIInstance       string
	Err               error
}

func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// Reportable wraps err as a reportable failure of kind and class. A nil err
// stays nil.
func Reportable(kind, class string, err error) error {
	if err == nil {
		return nil
	}
	return &Error{Kind: kind, ErrorClass: class, Err: err}
}

// AsReportable finds a reportable failure in err's chain.
func AsReportable(err error) (*Error, bool) {
	var target *Error
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

// Ring is the machine-level store of the last failures. It is safe across
// processes: writes hold a lock file and replace the file atomically.
type Ring struct {
	Dir string
	// Max is how many records are kept; zero means 20.
	Max int
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// dedupeWindow joins two records of one failure seen by two paths (the
// crash file and the TUI child's stderr).
const dedupeWindow = 5 * time.Minute

func (r *Ring) path() string     { return filepath.Join(r.Dir, "failures.json") }
func (r *Ring) lockPath() string { return filepath.Join(r.Dir, "failures.lock") }

func (r *Ring) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Ring) max() int {
	if r.Max > 0 {
		return r.Max
	}
	return 20
}

// List returns the stored records, oldest first.
func (r *Ring) List() ([]FailureRecord, error) {
	data, err := os.ReadFile(r.path())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var records []FailureRecord
	if err := json.Unmarshal(data, &records); err != nil {
		// A damaged ring is replaced on the next write rather than failing
		// every report.
		return nil, nil
	}
	return records, nil
}

func (r *Ring) update(change func([]FailureRecord) []FailureRecord) error {
	if err := ensureDir(r.Dir); err != nil {
		return err
	}
	unlock, err := lockFile(r.lockPath())
	if err != nil {
		return err
	}
	defer unlock()
	records, err := r.List()
	if err != nil {
		return err
	}
	records = change(records)
	if len(records) > r.max() {
		records = records[len(records)-r.max():]
	}
	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(r.path(), append(data, '\n'))
}

// normalise turns what a caller knows into a stored record: fixed enums,
// allow-listed command, Marshal frames only, and the environment snapshot.
func (r *Ring) normalise(f Failure) FailureRecord {
	kind := f.Kind
	if !ValidKind(kind) {
		kind = KindPanic
	}
	class := f.ErrorClass
	if !ValidErrorClass(class) {
		class = "unknown"
	}
	at := f.At
	if at.IsZero() {
		at = r.now()
	}
	stack := FilterStack(f.Stack)
	source := f.Source
	if !oneOf(source, SourceError, SourceRecover, SourceCrashFile, SourceTUIChild) {
		source = SourceError
	}
	root := CanonicalProjectRoot(f.ProjectRoot)
	instance := ""
	if id, err := uuid.Parse(f.TUIInstance); err == nil {
		instance = id.String()
	}
	return FailureRecord{
		ID:                NewReportID(),
		Sig:               Sig(kind, class, stack),
		Kind:              kind,
		ErrorClass:        class,
		Command:           CommandName(f.Command),
		ExitCode:          f.ExitCode,
		Source:            source,
		Stack:             stack,
		OccurredAt:        at.UTC().Truncate(time.Second),
		Env:               environmentFor(root),
		ProjectRoot:       root,
		TUIInstance:       instance,
		AutoReportBlocked: f.AutoReportBlocked,
	}
}

// Record stores f and returns its record. A failure with the same signature
// as one stored in the last five minutes is the same failure seen twice; the
// earlier record is returned and nothing is added.
func (r *Ring) Record(f Failure) (FailureRecord, error) {
	record, _, err := r.RecordWithStatus(f)
	return record, err
}

// RecordWithStatus also reports whether a new record was added.
func (r *Ring) RecordWithStatus(f Failure) (FailureRecord, bool, error) {
	record := r.normalise(f)
	added := false
	err := r.update(func(records []FailureRecord) []FailureRecord {
		for _, existing := range records {
			if existing.Sig != record.Sig || CanonicalProjectRoot(existing.ProjectRoot) != record.ProjectRoot ||
				existing.TUIInstance != record.TUIInstance {
				continue
			}
			if absDuration(existing.OccurredAt.Sub(record.OccurredAt)) <= dedupeWindow || sameLegacyCrash(existing, record, f.before) {
				record = existing
				return records
			}
		}
		added = true
		return append(records, record)
	})
	if err != nil {
		return record, false, err
	}
	if added {
		notifyRecorded(record)
	}
	return record, added, nil
}

// sameLegacyCrash matches a panic already observed by the launcher or
// recovery path during the shared log section's lifetime.
func sameLegacyCrash(existing, imported FailureRecord, before time.Time) bool {
	return !before.IsZero() && existing.Command == imported.Command && existing.ProjectRoot == imported.ProjectRoot &&
		(existing.Source == SourceTUIChild || existing.Source == SourceRecover) &&
		!existing.OccurredAt.Before(imported.OccurredAt) && existing.OccurredAt.Before(before)
}

// TakeNotices returns the crashes found by the runtime's crash file that no
// start has mentioned yet, and marks them mentioned: the next-start line is
// shown once per id.
func (r *Ring) TakeNotices() ([]FailureRecord, error) {
	return r.takeNotices(func(FailureRecord) bool { return true })
}

// TakeProjectNotices takes only the notices belonging to root.
func (r *Ring) TakeProjectNotices(root string) ([]FailureRecord, error) {
	root = CanonicalProjectRoot(root)
	return r.takeNotices(func(rec FailureRecord) bool { return root != "" && CanonicalProjectRoot(rec.ProjectRoot) == root })
}

func (r *Ring) takeNotices(match func(FailureRecord) bool) ([]FailureRecord, error) {
	var notices []FailureRecord
	err := r.update(func(records []FailureRecord) []FailureRecord {
		for i := range records {
			if records[i].Source == SourceCrashFile && !records[i].Noticed && match(records[i]) {
				records[i].Noticed = true
				notices = append(notices, records[i])
			}
		}
		return records
	})
	return notices, err
}

// CanonicalProjectRoot makes equivalent absolute paths match older records.
func CanonicalProjectRoot(root string) string {
	if !filepath.IsAbs(root) {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		return resolved
	}
	return filepath.Clean(root)
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

var (
	hooksMu sync.Mutex
	hooks   = map[int]func(FailureRecord){}
	hookSeq int
)

// OnRecord registers fn to run after each new failure record is stored (not
// for a duplicate). It is how the automatic crash reporter learns of a
// failure. fn runs synchronously and must return quickly; a panic in fn is
// contained. The returned func removes the hook.
func OnRecord(fn func(FailureRecord)) (remove func()) {
	hooksMu.Lock()
	defer hooksMu.Unlock()
	hookSeq++
	id := hookSeq
	hooks[id] = fn
	return func() {
		hooksMu.Lock()
		defer hooksMu.Unlock()
		delete(hooks, id)
	}
}

func notifyRecorded(record FailureRecord) {
	hooksMu.Lock()
	fns := make([]func(FailureRecord), 0, len(hooks))
	for _, fn := range hooks {
		fns = append(fns, fn)
	}
	hooksMu.Unlock()
	for _, fn := range fns {
		func() {
			defer func() { _ = recover() }()
			fn(record)
		}()
	}
}
