// Package crashsend sends automatic crash reports to the Marshal Community
// Cloud, with the owner's consent.
//
// What is sent is bugreport.AutoPayload: structured fields and the names of
// Marshal functions on the stack, never a path, a message, code, a prompt or
// the telemetry identity. The consent is a user preference
// (settingscatalog.CrashReportsKey), separate from the telemetry choice:
//
//	ask     nothing is sent; Marshal asks once, at the next start after a crash
//	always  every new failure record is queued and sent
//	never   nothing is queued, and anything still queued is dropped
//
// "This time" at the prompt queues the failures it was asked about without
// changing the preference. A queue entry is itself the authorisation to send
// it; Flush drops the whole queue once the preference is never.
//
// Nothing here blocks a caller on the network: the failure hook only writes
// the queue, and Flush is one bounded pass meant for a background goroutine.
// An endpoint switched off (MARSHAL_CLOUD_ENDPOINT=off) or a development
// build that would reach the production Cloud neither asks, queues nor sends.
package crashsend

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// AutoReports is whether this build offers automatic crash reports at all.
// Both editions do: the payload names its edition, and the owner is asked
// before anything is sent.
const AutoReports = true

// Choice is an answer to the crash report prompt.
type Choice string

const (
	// ChoiceAlways sends this report and every later one; it is saved.
	ChoiceAlways Choice = "always"
	// ChoiceOnce sends the reports it was asked about; nothing is saved, so
	// the next crash asks again.
	ChoiceOnce Choice = "once"
	// ChoiceNever sends nothing and is saved; nothing is asked again.
	ChoiceNever Choice = "never"
	// ChoiceNotNow sends nothing and saves nothing: the failures asked about
	// are not offered again, the next crash asks again.
	ChoiceNotNow Choice = "not_now"
)

// Limits. The queue is small on purpose: crash reports are a signal, not a
// log, and a machine that cannot reach the Cloud for a week has no use for a
// hundred of them.
const (
	maxQueue       = 20
	maxRemembered  = 200
	maxAttempts    = 8
	maxEntryAge    = 14 * 24 * time.Hour
	maxPendingAge  = 14 * 24 * time.Hour
	maxPerFlush    = 4
	attemptTimeout = 5 * time.Second
	flushTimeout   = 15 * time.Second
)

// backoff is the wait after the n-th failed attempt (1-based).
var backoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour, 24 * time.Hour}

func backoffAfter(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	if attempts > len(backoff) {
		return backoff[len(backoff)-1]
	}
	return backoff[attempts-1]
}

// Client is the part of cloud.Client the sender needs.
type Client interface {
	SendCrashReport(ctx context.Context, body []byte) (cloud.CrashResult, error)
}

// Sender owns the crash report queue in Dir.
type Sender struct {
	// Dir is the machine-level problem-report folder (bugreport.Dir).
	Dir string
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Config resolves the Cloud endpoint; nil means cloud.LoadConfig.
	Config func() cloud.Config
	// PreferencesPath is the user preferences file; nil means
	// settingscatalog.PreferencesPath.
	PreferencesPath func() (string, error)
	// NewClient builds the HTTP client; nil means cloud.NewClient.
	NewClient func(endpoint string) (Client, error)
	// Version is the client version cloud.NewClient is given.
	Version string

	flushMu sync.Mutex
	wg      sync.WaitGroup
}

// New is a Sender for dir with the production defaults.
func New(dir, version string) *Sender {
	return &Sender{Dir: dir, Version: version}
}

func (s *Sender) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Sender) config() cloud.Config {
	if s.Config != nil {
		return s.Config()
	}
	return cloud.LoadConfig()
}

// Enabled reports whether crash reports can go anywhere: the build offers
// them and the Cloud endpoint is on (and allowed for this build).
func (s *Sender) Enabled() bool {
	return AutoReports && s.config().Enabled()
}

func (s *Sender) preferencesPath() (string, error) {
	if s.PreferencesPath != nil {
		return s.PreferencesPath()
	}
	return settingscatalog.PreferencesPath()
}

// Consent is the saved preference: ask, always or never. An unreadable
// preference reads as ask, which sends nothing.
func (s *Sender) Consent() string {
	path, err := s.preferencesPath()
	if err != nil {
		return settingscatalog.CrashReportsAsk
	}
	p, err := settingscatalog.ReadPreferences(path)
	if err != nil {
		return settingscatalog.CrashReportsAsk
	}
	switch v := settingscatalog.Preference(p, settingscatalog.CrashReportsKey); v {
	case settingscatalog.CrashReportsAlways, settingscatalog.CrashReportsNever:
		return v
	}
	return settingscatalog.CrashReportsAsk
}

// SetConsent saves the preference with its audit record.
func (s *Sender) SetConsent(value, actor string) error {
	path, err := s.preferencesPath()
	if err != nil {
		return err
	}
	p, err := settingscatalog.ReadPreferences(path)
	if err != nil {
		return err
	}
	if settingscatalog.Preference(p, settingscatalog.CrashReportsKey) == value {
		return nil
	}
	_, err = settingscatalog.ApplyPreference(path, settingscatalog.CrashReportsKey, value, actor, p.Revision)
	return err
}

// Sendable reports whether a failure record is one an automatic report is
// for. Versions before 1.1.0 recorded a missing tmux: that was the person's
// setup, not a fault in Marshal.
func Sendable(rec bugreport.FailureRecord) bool {
	if rec.AutoReportBlocked || !bugreport.ValidKind(rec.Kind) || !bugreport.ValidReportID(rec.ID) {
		return false
	}
	return !(rec.Kind == bugreport.KindStartFailed && rec.ErrorClass == "start.tmux_missing")
}

// entry is one queued report. The payload is kept as a string so the bytes
// sent are exactly the bytes bugreport validated and encoded.
type entry struct {
	ID       string    `json:"id"`
	Payload  string    `json:"payload"`
	Attempts int       `json:"attempts"`
	AddedAt  time.Time `json:"added_at"`
	NextAt   time.Time `json:"next_at"`
}

// state is the whole queue file.
type state struct {
	// The Web Board acknowledges IDs when the row becomes visible.
	// Saved reports consume a separate list after a successful write.
	WebDrops    []string `json:"web_drops,omitempty"`
	ReportDrops []string `json:"report_drops,omitempty"`
	Queue       []entry  `json:"queue"`
	// Sent are report ids the Cloud accepted, newest last.
	Sent []string `json:"sent"`
	// Handled are failure ids already asked about, queued or declined, so
	// none is asked about or queued twice.
	Handled []string `json:"handled"`
}

func (s *Sender) statePath() string { return filepath.Join(s.Dir, "crash-send.json") }
func (s *Sender) lockPath() string  { return filepath.Join(s.Dir, "crash-send.lock") }
func (s *Sender) flushPath() string { return filepath.Join(s.Dir, "crash-send.flush.lock") }

func (s *Sender) load() (state, error) {
	var st state
	data, err := os.ReadFile(s.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if json.Unmarshal(data, &st) != nil {
		// A damaged queue is started again rather than blocking every crash.
		return state{}, nil
	}
	return st, nil
}

// Undelivered reads only bounded, valid report IDs for display.
func (s *Sender) Undelivered(web bool) []string {
	st, err := s.load()
	if err != nil {
		return nil
	}
	ids := st.ReportDrops
	if web {
		ids = st.WebDrops
	}
	return slices.DeleteFunc(remember(ids), func(id string) bool { return !bugreport.ValidReportID(id) })
}

// AcknowledgeWeb removes only notices displayed by Settings. A concurrent
// drop and the separate list for saved reports survive the acknowledgement.
func (s *Sender) AcknowledgeWeb(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return s.update(func(st *state) {
		st.WebDrops = slices.DeleteFunc(st.WebDrops, func(id string) bool { return slices.Contains(ids, id) })
	})
}

// AcknowledgeReport leaves any newer drops pending.
func (s *Sender) AcknowledgeReport(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return s.update(func(st *state) {
		st.ReportDrops = slices.DeleteFunc(st.ReportDrops, func(id string) bool { return slices.Contains(ids, id) })
	})
}

// update changes the queue file under its lock. The lock is never held
// across a network call.
func (s *Sender) update(change func(*state)) error {
	if s.Dir == "" {
		return errors.New("crashsend: no folder")
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	unlock, err := lockFile(s.lockPath(), true)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := s.load()
	if err != nil {
		return err
	}
	change(&st)
	st.Queue = trimQueue(st.Queue)
	st.Sent = remember(st.Sent)
	st.Handled = remember(st.Handled)
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(s.statePath(), append(data, '\n'))
}

func trimQueue(q []entry) []entry {
	if len(q) > maxQueue {
		q = q[len(q)-maxQueue:]
	}
	return q
}

func remember(ids []string) []string {
	if len(ids) > maxRemembered {
		ids = ids[len(ids)-maxRemembered:]
	}
	return ids
}

// writeAtomic replaces path (mode 0600) through a temporary file in its
// folder, so a reader never sees half a queue.
func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// Enqueue queues the sendable records not queued, sent or handled before,
// and marks them handled. It returns how many were queued. A record whose
// payload does not validate is marked handled and skipped.
func (s *Sender) Enqueue(records ...bugreport.FailureRecord) (int, error) {
	if !s.Enabled() || s.Consent() == settingscatalog.CrashReportsNever {
		return 0, nil
	}
	now := s.now()
	type built struct {
		id   string
		body []byte
	}
	var ready []built
	var skipped []string
	for _, rec := range records {
		if !s.sendable(rec) {
			continue
		}
		p, err := bugreport.AutoPayload(rec)
		if err != nil {
			skipped = append(skipped, rec.ID)
			continue
		}
		body, err := p.Marshal()
		if err != nil {
			skipped = append(skipped, rec.ID)
			continue
		}
		ready = append(ready, built{id: rec.ID, body: body})
	}
	added := 0
	err := s.update(func(st *state) {
		for _, b := range ready {
			if slices.Contains(st.Handled, b.id) || slices.Contains(st.Sent, b.id) || slices.ContainsFunc(st.Queue, func(e entry) bool { return e.ID == b.id }) {
				continue
			}
			st.Queue = append(st.Queue, entry{ID: b.id, Payload: string(b.body), AddedAt: now, NextAt: now})
			st.Handled = append(st.Handled, b.id)
			added++
		}
		for _, id := range skipped {
			if !slices.Contains(st.Handled, id) {
				st.Handled = append(st.Handled, id)
			}
		}
	})
	return added, err
}

// markHandled records ids as asked about without queuing them.
func (s *Sender) markHandled(ids []string) error {
	return s.update(func(st *state) {
		for _, id := range ids {
			if !slices.Contains(st.Handled, id) {
				st.Handled = append(st.Handled, id)
			}
		}
	})
}

// Purge drops every queued report (the preference became never). An empty
// queue is left as it is.
func (s *Sender) Purge() error {
	if st, err := s.load(); err == nil && len(st.Queue) == 0 {
		return nil
	}
	return s.update(func(st *state) { st.Queue = nil })
}

// Pending returns the recent sendable failure records nobody has been asked
// about, oldest first: what the next-start prompt is about. It is empty
// unless the preference is ask and crash reports can be sent.
func (s *Sender) Pending() ([]bugreport.FailureRecord, error) {
	if !s.Enabled() || s.Consent() != settingscatalog.CrashReportsAsk {
		return nil, nil
	}
	return s.unhandled()
}

// PendingForProject restricts questions to failures recorded in this project.
func (s *Sender) PendingForProject(root string) ([]bugreport.FailureRecord, error) {
	root = bugreport.CanonicalProjectRoot(root)
	records, err := s.Pending()
	return slices.DeleteFunc(records, func(rec bugreport.FailureRecord) bool {
		return root == "" || bugreport.CanonicalProjectRoot(rec.ProjectRoot) != root
	}), err
}

func (s *Sender) unhandled() ([]bugreport.FailureRecord, error) {
	ring := &bugreport.Ring{Dir: s.Dir, Now: s.Now}
	records, err := ring.List()
	if err != nil {
		return nil, err
	}
	st, err := s.load()
	if err != nil {
		return nil, err
	}
	now := s.now()
	var out []bugreport.FailureRecord
	for _, rec := range records {
		if !s.sendable(rec) || slices.Contains(st.Handled, rec.ID) || slices.Contains(st.Sent, rec.ID) {
			continue
		}
		if now.Sub(rec.OccurredAt) > maxPendingAge {
			continue
		}
		out = append(out, rec)
	}
	return out, nil
}

// Decide applies the owner's answer to the prompt about records.
func (s *Sender) Decide(choice Choice, records []bugreport.FailureRecord, actor string) error {
	ids := make([]string, 0, len(records))
	for _, rec := range records {
		ids = append(ids, rec.ID)
	}
	switch choice {
	case ChoiceAlways:
		if err := s.SetConsent(settingscatalog.CrashReportsAlways, actor); err != nil {
			return err
		}
		_, err := s.Enqueue(records...)
		return err
	case ChoiceOnce:
		_, err := s.Enqueue(records...)
		return err
	case ChoiceNever:
		if err := s.SetConsent(settingscatalog.CrashReportsNever, actor); err != nil {
			return err
		}
		if err := s.markHandled(ids); err != nil {
			return err
		}
		return s.Purge()
	default:
		return s.markHandled(ids)
	}
}

// Catchup queues, under always, the failures recorded while no hook could
// queue them (a crash the runtime wrote, a record from an older run). It
// does nothing under ask or never, or with the endpoint off.
func (s *Sender) Catchup() (int, error) {
	if !s.Enabled() || s.Consent() != settingscatalog.CrashReportsAlways {
		return 0, nil
	}
	records, err := s.unhandled()
	if err != nil || len(records) == 0 {
		return 0, err
	}
	return s.Enqueue(records...)
}

// sendable also checks the saved consent at the time of delayed failures.
func (s *Sender) sendable(rec bugreport.FailureRecord) bool {
	if !Sendable(rec) {
		return false
	}
	if rec.Source != bugreport.SourceCrashFile && rec.Source != bugreport.SourceTUIChild {
		return true
	}
	path, err := s.preferencesPath()
	if err != nil {
		return false
	}
	prefs, err := settingscatalog.ReadPreferences(path)
	if err != nil {
		return false
	}
	value := settingscatalog.Preference(prefs, settingscatalog.CrashReportsKey)
	// OccurredAt is stored to the second. If the setting changed within
	// that second, treat either side of a change to/from never as a veto.
	for _, change := range slices.Backward(prefs.Changes) {
		if change.At.Before(rec.OccurredAt) {
			break
		}
		if change.Key != settingscatalog.CrashReportsKey {
			continue
		}
		if change.At.Before(rec.OccurredAt.Add(time.Second)) &&
			(change.Old == settingscatalog.CrashReportsNever || change.New == settingscatalog.CrashReportsNever) {
			return false
		}
		value = change.Old
	}
	// An older consent change may have fallen off the bounded audit.
	if len(prefs.Changes) > 0 && prefs.Changes[0].Revision > 1 && rec.OccurredAt.Before(prefs.Changes[0].At) {
		return false
	}
	return value != settingscatalog.CrashReportsNever
}

// OnRecord handles a failure once. Opted-out failures stay out of catchup
// and pending consent prompts. Sending is left to Flush.
func (s *Sender) OnRecord(rec bugreport.FailureRecord) {
	if !Sendable(rec) {
		return
	}
	consent := s.Consent()
	if consent == settingscatalog.CrashReportsNever || !s.Enabled() || !s.sendable(rec) {
		_ = s.markHandled([]string{rec.ID})
		return
	}
	if consent == settingscatalog.CrashReportsAlways {
		_, _ = s.Enqueue(rec)
	}
}

// Install registers s as the bugreport failure hook. The returned func
// removes it.
func (s *Sender) Install() (remove func()) {
	return bugreport.OnRecord(s.OnRecord)
}

// FlushResult counts what one Flush did.
type FlushResult struct {
	Sent, Dropped, Retry int
	// Skipped is true when nothing was attempted: the endpoint is off,
	// another process is flushing, or nothing was due.
	Skipped bool
}

func (s *Sender) client(endpoint string) (Client, error) {
	if s.NewClient != nil {
		return s.NewClient(endpoint)
	}
	c, err := cloud.NewClient(endpoint, cloud.ClientVersion(s.Version))
	if err != nil {
		return nil, err
	}
	return c, nil
}

// Flush makes one bounded pass over the due queue entries: at most
// maxPerFlush attempts of attemptTimeout each. It never sleeps, and only one
// process flushes at a time (the others skip).
func (s *Sender) Flush(ctx context.Context) FlushResult {
	if st, err := s.load(); err != nil || len(st.Queue) == 0 {
		// Nothing queued: nothing is read further or written.
		return FlushResult{Skipped: true}
	}
	if s.Consent() == settingscatalog.CrashReportsNever {
		_ = s.Purge()
		return FlushResult{Skipped: true}
	}
	cfg := s.config()
	if !AutoReports || !cfg.Enabled() {
		return FlushResult{Skipped: true}
	}
	if !s.flushMu.TryLock() {
		return FlushResult{Skipped: true}
	}
	defer s.flushMu.Unlock()
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return FlushResult{Skipped: true}
	}
	unlock, err := lockFile(s.flushPath(), false)
	if err != nil {
		return FlushResult{Skipped: true}
	}
	defer unlock()

	now := s.now()
	var due []entry
	if err := s.update(func(st *state) {
		kept := st.Queue[:0]
		for _, e := range st.Queue {
			if now.Sub(e.AddedAt) > maxEntryAge || slices.Contains(st.Sent, e.ID) {
				continue
			}
			kept = append(kept, e)
			if !e.NextAt.After(now) && len(due) < maxPerFlush {
				due = append(due, e)
			}
		}
		st.Queue = kept
	}); err != nil || len(due) == 0 {
		return FlushResult{Skipped: true}
	}
	client, err := s.client(cfg.Endpoint)
	if err != nil {
		return FlushResult{Skipped: true}
	}
	ctx, cancel := context.WithTimeout(ctx, flushTimeout)
	defer cancel()

	type outcome struct {
		id     string
		result cloud.CrashResult
	}
	var outcomes []outcome
	for _, e := range due {
		if ctx.Err() != nil {
			break
		}
		attempt, cancelAttempt := context.WithTimeout(ctx, attemptTimeout)
		result, _ := client.SendCrashReport(attempt, []byte(e.Payload))
		cancelAttempt()
		outcomes = append(outcomes, outcome{id: e.ID, result: result})
		if result.Outcome == cloud.CrashRateLimited {
			// The server asked for less: the rest wait for the next pass.
			break
		}
	}
	var res FlushResult
	after := s.now()
	_ = s.update(func(st *state) {
		for _, o := range outcomes {
			i := slices.IndexFunc(st.Queue, func(e entry) bool { return e.ID == o.id })
			if i < 0 {
				continue
			}
			switch o.result.Outcome {
			case cloud.CrashAccepted:
				st.Queue = slices.Delete(st.Queue, i, i+1)
				if !slices.Contains(st.Sent, o.id) {
					st.Sent = append(st.Sent, o.id)
				}
				res.Sent++
			case cloud.CrashRejected:
				st.Queue = slices.Delete(st.Queue, i, i+1)
				res.Dropped++
			default:
				e := &st.Queue[i]
				e.Attempts++
				if e.Attempts >= maxAttempts {
					st.WebDrops = remember(append(st.WebDrops, o.id))
					st.ReportDrops = remember(append(st.ReportDrops, o.id))
					st.Queue = slices.Delete(st.Queue, i, i+1)
					res.Dropped++
					continue
				}
				wait := backoffAfter(e.Attempts)
				if o.result.RetryAfter > wait {
					wait = o.result.RetryAfter
				}
				e.NextAt = after.Add(wait)
				res.Retry++
			}
		}
	})
	return res
}

// FlushAsync runs Flush in the background. Wait bounds how long a caller
// that is about to exit lets it finish.
func (s *Sender) FlushAsync(ctx context.Context) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() { _ = recover() }()
		s.Flush(context.WithoutCancel(ctx))
	}()
}

// Wait waits up to limit for background flushes this Sender started.
func (s *Sender) Wait(limit time.Duration) {
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(limit):
	}
}
