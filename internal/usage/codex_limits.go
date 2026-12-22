package usage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

// CodexAppServerEvery is the shortest time between two app-server reads of
// one Codex home, across every Marshal process.
const CodexAppServerEvery = 5 * time.Minute

// ErrCodexLimitsBusy is returned when another read of the same Codex home is
// running, in this process or another; no second read is started.
var ErrCodexLimitsBusy = errors.New("Another Marshal process is reading this Codex home's limits")

// CodexLimitsCooldown reports when another read of this home is allowed.
type CodexLimitsCooldown struct {
	NextRead time.Time
}

func (*CodexLimitsCooldown) Error() string { return "Codex limits refresh throttled" }

// codexFetch and codexLimitsDir are replaced in tests, so no test runs codex
// or writes the user's cache.
var (
	codexFetch     = fetchCodexRateLimits
	codexLimitsDir = func() (string, error) {
		dir, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, "marshal", "codex-limits"), nil
	}
)

// codexLimitsRecord holds the last app-server read of a home and the digest
// identifying it across Marshal processes. The plan is kept as the raw enum.
type codexLimitsRecord struct {
	Home       string                          `json:"home"`
	AttemptAt  time.Time                       `json:"attemptAt"`
	Err        string                          `json:"err,omitempty"`
	AsOf       time.Time                       `json:"asOf"`
	Windows    []Window                        `json:"windows,omitempty"`
	BucketAsOf map[string]time.Time            `json:"bucketAsOf,omitempty"`
	WindowAsOf map[string]map[string]time.Time `json:"windowAsOf,omitempty"`
	Plan       string                          `json:"plan,omitempty"`
	PlanAsOf   time.Time                       `json:"planAsOf,omitzero"`
	// ResetCredits and UsageAllowed are from the answer dated AsOf; nil when
	// that answer did not give them.
	ResetCredits *int  `json:"resetCredits,omitempty"`
	UsageAllowed *bool `json:"usageAllowed,omitempty"`
}

// ReadCodexLimits reads the session logs and cached app-server reports for
// codexHome without starting anything. An empty home is the CLI's default.
//
// Plan is the newest dated plan from app-server, the main session-log
// report or the sign-in token. Email is masked before it leaves the reader.
// The caller supplies Account and Label.
func ReadCodexLimits(now time.Time, codexHome string) Quota {
	return (*CodexLimitWatch)(nil).Read(now, codexHome)
}

// CodexLimitWatch is owned by one account poller. Between reconciliations
// it checks metadata for the local cache and at most maxRollouts reports.
// It keeps each rollout's parsed tail, so a read parses only appended bytes.
type CodexLimitWatch struct {
	files map[string]time.Time
	tails rolloutTails
}

func limitModified(path string) time.Time {
	if info, err := os.Lstat(path); err == nil {
		return info.ModTime()
	}
	return time.Time{}
}

func (w *CodexLimitWatch) Changed() bool {
	for path, mod := range w.files {
		if limitModified(path) != mod {
			return true
		}
	}
	return false
}

func (w *CodexLimitWatch) Read(now time.Time, codexHome string) Quota {
	home, err := codexHomeDir(codexHome)
	if err != nil {
		return Quota{Provider: "codex", ReadAt: now, Reason: ReasonNoFile, Err: err.Error()}
	}
	dir := filepath.Join(home, "sessions")
	if w != nil {
		w.files = make(map[string]time.Time)
		for _, day := range []time.Time{now, now.UTC()} {
			path := filepath.Join(dir, day.Format("2006/01/02"))
			w.files[path] = limitModified(path)
		}
		if path, err := codexLimitsFile(home); err == nil {
			w.files[path] = limitModified(path)
		}
	}
	files := rollouts(dir)
	var tails *rolloutTails
	if w != nil {
		for _, f := range files {
			w.files[f.path] = f.mod
		}
		tails = &w.tails
	}
	q, logs := rolloutReportsFrom(now, files, tails)
	rollout := planCand{q.Plan, q.PlanAsOf}
	rec := readCodexLimitsRecord(home)
	var server planCand
	if rec.Plan != "" {
		at := rec.PlanAsOf
		if at.IsZero() {
			at = rec.AsOf // Older records dated the plan and figures together.
		}
		server = planCand{rec.Plan, at}
	}
	q = mergeCodexLimits(q, logs, rec, now)
	acct := readCodexAccount(home)
	token := planCand{acct.Plan, acct.PlanAt}
	if !acct.ActiveUntil.IsZero() && !acct.ActiveUntil.After(now) {
		// The subscription the token names has ended: its plan is no
		// longer current, and no older source's is either.
		token.plan = ""
	}
	raw, at := pickPlan(server, rollout, token)
	q.Plan, q.PlanAsOf, q.Email = PlanLabel("codex", raw), at, acct.Email
	if q.Plan == "" {
		q.PlanAsOf = time.Time{}
	}
	// Only app-server reports these. A newer session log can keep the
	// windows current, so they are dated by their own answer.
	if now.Sub(rec.AsOf) < FreshFor {
		q.ResetCredits, q.UsageAllowed = rec.ResetCredits, rec.UsageAllowed
	}
	return q
}

func readCodexLimitsRecord(home string) codexLimitsRecord {
	path, err := codexLimitsFile(home)
	if err != nil {
		return codexLimitsRecord{}
	}
	dir, err := openProviderCache(filepath.Dir(path), false)
	if err != nil {
		return codexLimitsRecord{}
	}
	defer dir.Close()
	return loadCodexLimits(dir, filepath.Base(path), home)
}

func mergeCodexLimits(q Quota, logs map[string]Quota, rec codexLimitsRecord, now time.Time) Quota {
	cached := rec.buckets()
	for id, report := range logs {
		cached[id] = mergeCodexReports(cached[id], report)
	}
	if len(cached) > 0 {
		q.Windows, q.Known, q.Stale = nil, false, false
		if main, found := cached[""]; found {
			q.AsOf, q.From, q.Reason = main.AsOf, main.From, main.Reason
		}
		for _, id := range slices.Sorted(maps.Keys(cached)) {
			report := cached[id]
			if report.AsOf.After(q.AsOf) {
				q.AsOf, q.From = report.AsOf, report.From
			}
			for _, w := range report.Windows {
				q.Windows = append(q.Windows, w.At(now))
				q.Known = q.Known || w.Known()
			}
		}
		q.Stale = codexWindowsStale(q.Windows, now)
		if q.Known {
			q.Reason = ""
		} else if q.Reason == "" || q.Reason == ReasonNoFile {
			q.Reason = ReasonReset
		}
	}
	if rec.Err != "" && !rec.AttemptAt.Before(q.AsOf) {
		q.Err = rec.Err
		q.Stale = q.Stale || q.Known
	}
	return q
}

func (r codexLimitsRecord) buckets() map[string]Quota {
	buckets := make(map[string]Quota)
	for _, w := range r.Windows {
		q := buckets[w.LimitID]
		q.From = "codex app-server"
		q.AsOf = r.BucketAsOf[w.LimitID]
		if q.AsOf.IsZero() {
			q.AsOf = r.AsOf
		}
		w.ObservedAt = r.WindowAsOf[w.LimitID][codexWindowKey(w)]
		if w.ObservedAt.IsZero() {
			w.ObservedAt = q.AsOf // Records written before per-window dates.
		}
		w.From = q.From
		q.Windows = append(q.Windows, w)
		buckets[w.LimitID] = q
	}
	return buckets
}

func (r *codexLimitsRecord) update(windows []Window, now time.Time) {
	buckets := r.buckets()
	incoming := make(map[string]Quota)
	for _, w := range windows {
		bucket := incoming[w.LimitID]
		w.ObservedAt, w.From = now, "codex app-server"
		bucket.AsOf = now
		bucket.Windows = append(bucket.Windows, w)
		incoming[w.LimitID] = bucket
	}
	for id, bucket := range incoming {
		buckets[id] = mergeCodexReports(buckets[id], bucket)
	}
	r.AsOf, r.Windows, r.BucketAsOf = now, nil, make(map[string]time.Time)
	r.WindowAsOf = make(map[string]map[string]time.Time)
	for _, id := range slices.Sorted(maps.Keys(buckets)) {
		bucket := buckets[id]
		r.Windows = append(r.Windows, bucket.Windows...)
		r.BucketAsOf[id] = bucket.AsOf
		r.WindowAsOf[id] = make(map[string]time.Time)
		for _, w := range bucket.Windows {
			r.WindowAsOf[id][codexWindowKey(w)] = w.ObservedAt
		}
	}
}

// RefreshCodexLimits reads codexHome's limits from `codex app-server` only
// on request. The return flag indicates a changed cache, including a failed
// read that was recorded. Recording the attempt first throttles failures too.
func RefreshCodexLimits(ctx context.Context, codexHome string, now time.Time) (bool, error) {
	changed, err := RefreshCodexLimitsWithStatus(ctx, codexHome, now)
	if _, throttled := errors.AsType[*CodexLimitsCooldown](err); throttled {
		return false, nil
	}
	return changed, err
}

// RefreshCodexLimitsWithStatus also returns a CodexLimitsCooldown when the
// attempt stamp prevents a read of this home.
func RefreshCodexLimitsWithStatus(ctx context.Context, codexHome string, now time.Time) (bool, error) {
	if os.Getenv("MARSHAL_NO_USAGE_PROBES") != "" {
		return false, nil
	}
	type preparation struct {
		refresh *codexRefresh
		err     error
	}
	prepared := make(chan preparation)
	go func() {
		refresh, err := prepareCodexRefresh(ctx, codexHome, now)
		select {
		case prepared <- preparation{refresh, err}:
		case <-ctx.Done():
			if refresh != nil {
				refresh.close()
			}
		}
	}()
	var ready preparation
	select {
	case ready = <-prepared:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	refresh := ready.refresh
	if refresh == nil {
		return false, ready.err
	}
	// Join the CLI and its process-group cleanup before returning. Only
	// filesystem operations can be left to finish after cancellation.
	result, err := codexRateLimitsResponse{}, ctx.Err()
	if err == nil {
		result, err = codexFetch(ctx, refresh.home)
	}
	if err != nil {
		refresh.record.Err = err.Error()
	} else {
		windows, _, _ := result.windows(now)
		plan := result.plan()
		if plan != "" {
			refresh.record.Plan, refresh.record.PlanAsOf = plan, now
		}
		if len(windows) == 0 {
			err = errors.New("Codex app-server did not report valid quota windows")
			refresh.record.Err = err.Error()
		} else {
			refresh.record.Err = ""
			refresh.record.update(windows, now)
			refresh.record.ResetCredits, refresh.record.UsageAllowed = result.resetCredits(), result.usageAllowed()
			if plan == "" {
				refresh.record.Plan, refresh.record.PlanAsOf = "", time.Time{}
			}
		}
	}
	saved := make(chan error, 1)
	go func() {
		saveErr := refresh.save()
		refresh.close()
		saved <- saveErr
	}()
	select {
	case saveErr := <-saved:
		return saveErr == nil, errors.Join(err, saveErr)
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

type codexRefresh struct {
	dir, lock  *os.File
	name, home string
	record     codexLimitsRecord
}

func prepareCodexRefresh(ctx context.Context, codexHome string, now time.Time) (*codexRefresh, error) {
	home, err := codexHomeDir(codexHome)
	if err != nil {
		return nil, err
	}
	path, err := codexLimitsFile(home)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := openProviderCache(filepath.Dir(path), true)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(path)
	lock, err := openProviderCacheEntry(dir, name+".lock", unix.O_CREAT|unix.O_RDWR)
	if err != nil {
		dir.Close()
		return nil, err
	}
	refresh := &codexRefresh{dir: dir, lock: lock, name: name, home: home}
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		refresh.close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, ErrCodexLimitsBusy
		}
		return nil, err
	}
	rec := loadCodexLimits(dir, name, home)
	refresh.record = rec
	refresh.record.Home = codexDigest(home)
	if since := now.Sub(rec.AttemptAt); !rec.AttemptAt.IsZero() && since < CodexAppServerEvery {
		// Rewrite legacy records containing unsanitized identifiers.
		var err error
		if rec.Home != refresh.record.Home {
			err = refresh.save()
		}
		refresh.close()
		if err != nil {
			return nil, err
		}
		return nil, &CodexLimitsCooldown{NextRead: rec.AttemptAt.Add(CodexAppServerEvery)}
	}
	if err := ctx.Err(); err != nil {
		refresh.close()
		return nil, err
	}
	refresh.record.AttemptAt = now
	if err := refresh.save(); err != nil {
		refresh.close()
		return nil, err
	}
	return refresh, nil
}

func (r *codexRefresh) close() {
	_ = r.lock.Close() // Closing the descriptor releases the flock.
	_ = r.dir.Close()
}

func (r *codexRefresh) save() error {
	data, err := json.Marshal(r.record)
	if err != nil {
		return err
	}
	return writeProviderCacheEntry(r.dir, r.name, data)
}

func codexDigest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:16])
}

func codexLimitsFile(home string) (string, error) {
	dir, err := codexLimitsDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, codexDigest(home)+".json"), nil
}

func loadCodexLimits(dir *os.File, name, home string) codexLimitsRecord {
	data, err := readProviderCacheEntry(dir, name)
	if err != nil {
		return codexLimitsRecord{}
	}
	var rec codexLimitsRecord
	if json.Unmarshal(data, &rec) != nil || rec.Home != codexDigest(home) && rec.Home != home {
		return codexLimitsRecord{}
	}
	if rec.Home == home {
		for i, w := range rec.Windows {
			if w.LimitID != "" {
				_, kind := SplitLabel(w.Label)
				switch {
				case w.Duration > 0:
					w.Label = windowLabel(int64(w.Duration / time.Minute))
				case kind == "primary" || kind == "secondary":
					w.Label = kind
				default:
					w.Label = "window"
				}
				rec.Windows[i] = codexNamedWindow(w, w.LimitID, w.LimitModel)
			}
		}
	}
	return rec
}
