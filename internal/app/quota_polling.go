package app

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"reflect"
	"slices"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/usage"
)

const (
	// codexOtherHomeEvery is how often a Codex home not in use is read.
	// Its session logs change only when the owner uses it outside Marshal,
	// and its app-server runs only on request or when the home in use runs
	// low (refreshCodexCandidatesLocked).
	codexOtherHomeEvery = 12 * time.Minute
	fileQuotaTimeout    = 5 * time.Second
	liveQuotaEvery      = 5 * time.Minute
	liveQuotaTimeout    = 15 * time.Second
	codexRefreshTimeout = 15 * time.Second // one app-server read, plus cleanup
	agyQuotaTimeout     = 55 * time.Second // 20 seconds for models, 30 for /usage, plus cleanup
	// agyQuotaCheckEvery is how often the agy job looks: whether agy is on,
	// and whether a CLI read is due (usage.AgyQuotaEvery, longer while agy
	// is spent). A look that is not due starts nothing.
	agyQuotaCheckEvery = time.Minute
)

// QuotaJob reads one provider account. Each account has its own schedule and
// deadline. The zero account is the provider's default.
type QuotaJob struct {
	Provider string
	Account  string
	// Label names the account for a person ("~/.codex-2"); a reading that
	// names none (a timeout) keeps it.
	Label string
	// Home is a Codex home's resolved directory. The job of the home in use
	// publishes as the dispatch account (Account ""), whichever it was at
	// start; the others publish under their label.
	Home    string
	Every   time.Duration
	Timeout time.Duration
	// WorkerMinInterval coalesces completion-triggered live requests.
	WorkerMinInterval time.Duration
	Read              func(context.Context, time.Time) usage.Quota
	// Refresh updates sources that the regular Read picks up from disk.
	Refresh      func(context.Context, time.Time) (changed bool, err error)
	AutoRefresh  bool
	initial      usage.Quota
	localChanged func() bool
	localRead    func(context.Context, time.Time) usage.Quota
	// whenDisabled, when set, is published instead of a read while the
	// project turns the provider off, so its CLI never starts then.
	whenDisabled func(time.Time) usage.Quota
	// signInOff, when set, reports that the owner turned off reading this
	// provider's limits with their sign-in. Read then keeps to local reports,
	// and figures that came from the sign-in are dropped.
	signInOff func() bool
}

// readClaudeLive is the only read that uses the owner's Claude sign-in for
// limits. Tests replace it.
var readClaudeLive = usage.ReadClaudeLive

func providerQuotaJobs(root string) []QuotaJob {
	// The owner's saved Codex home is put in use before the homes are listed.
	applySavedCodexHome()
	return providerQuotaJobsIn(root, userHomeDir())
}

// userHomeDir is the user's home directory, "" when unknown.
func userHomeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

// providerQuotaJobsIn is one job per provider account. Codex has one per
// home: the home its workers use (CODEX_HOME, else ~/.codex) with Account
// "", then every other signed-in ~/.codex-* home under userHome (one per
// account), each keyed by its label and shown only; dispatch never reads
// them until the owner puts one in use (codex-home, or the answer to the card
// about a spent home); that one is then the dispatch account. Only a home usage.CodexHomes marks Refresh gets the app-server
// refresh. The homes are listed once, here: a home signed in later shows
// after a restart.
func providerQuotaJobsIn(root, userHome string) []QuotaJob {
	input := providers.QuotaInput{Root: root, MarshalRecords: true}
	var jobs []QuotaJob
	for _, provider := range providers.All() {
		job := QuotaJob{
			Provider: provider.Spec().ID,
			Read: func(_ context.Context, now time.Time) usage.Quota {
				return provider.Quota(now, input)
			},
		}
		if job.Provider != "codex" {
			home, _ := provider.Spec().StateDirIn(nil, root)
			if job.Provider == "claude" {
				home = usage.ClaudeLimitsHome()
			}
			job.Label = usage.ProviderHomeLabel(userHome, home)
		}
		switch job.Provider {
		case "codex":
			// Check the home in use's local reports every 30 seconds and
			// the other homes' every codexOtherHomeEvery. Only the home in
			// use refreshes from app-server on that schedule, under its
			// shared five-minute throttle per home.
			active, homeErr := provider.Spec().StateDirIn(nil, root)
			if homeErr != nil {
				job.Read = func(context.Context, time.Time) usage.Quota {
					return usage.Quota{Reason: usage.ReasonNoFile, Err: "Could not find the configured Codex home."}
				}
				break
			}
			for _, h := range usage.CodexHomes(userHome, active) {
				h := h
				account := ""
				if !h.Active {
					account = h.Label
				}
				watch := new(usage.CodexLimitWatch)
				codexJob := QuotaJob{localChanged: watch.Changed, Provider: job.Provider, Account: account, Label: h.Label, Home: h.Dir,
					Read: func(_ context.Context, now time.Time) usage.Quota {
						q := watch.Read(now, h.Dir)
						q.Label, q.Email = h.Label, ""
						return q
					}}
				// A home Marshal cannot tell apart from another (no user in
				// its sign-in) is read only: app-server never starts there.
				if h.Refresh {
					codexJob.AutoRefresh = true
					codexJob.Refresh = func(ctx context.Context, now time.Time) (bool, error) {
						return usage.RefreshCodexLimitsWithStatus(ctx, h.Dir, now)
					}
				}
				jobs = append(jobs, codexJob)
			}
			continue
		case "claude":
			job.Every, job.Timeout, job.WorkerMinInterval = liveQuotaEvery, liveQuotaTimeout, ProviderQuotaPollEvery
			// Only follow local reports when the live reader itself chose
			// those sources. Never substitute another account for a live one.
			var cached, off bool
			var stamp [2]int64
			job.signInOff = func() bool { return !settingscatalog.ClaudeLimitsReadAllowed() }
			localStamp := func() (s [2]int64) {
				for i, path := range []string{usage.ClaudeConfigFile(), usage.ClaudeRateLimitCache()} {
					if fi, err := os.Lstat(path); err == nil {
						s[i] = fi.ModTime().UnixNano()
					}
				}
				return
			}
			live := func(ctx context.Context, now time.Time) usage.Quota {
				stamp = localStamp()
				if off = job.signInOff(); off {
					return readClaudeWithoutSignIn(now)
				}
				q := readClaudeLive(ctx, now, usage.ClaudeConfigFile(), usage.ClaudeRateLimitCache())
				cached = os.Getenv("MARSHAL_NO_USAGE_PROBES") != "" || claudeReportedItself(q)
				return q
			}
			job.Read = live
			job.localChanged = func() bool {
				return job.signInOff() != off || (off || cached) && stamp != localStamp()
			}
			job.localRead = func(ctx context.Context, now time.Time) usage.Quota {
				if off || job.signInOff() {
					// Still off, or the owner just turned the switch.
					return live(ctx, now)
				}
				stamp = localStamp()
				return usage.ReadClaude(now, usage.ClaudeConfigFile(), usage.ClaudeRateLimitCache())
			}
		case "opencode":
			job.Every, job.Timeout, job.WorkerMinInterval = liveQuotaEvery, liveQuotaTimeout, ProviderQuotaPollEvery
			job.Read = func(ctx context.Context, now time.Time) usage.Quota {
				return usage.ReadOpenCodeGo(ctx, now, root)
			}
		case "agy":
			// The CLI itself runs at most every usage.AgyQuotaEvery, sooner
			// after an agy worker finished, and not while agy is spent.
			job.Every, job.Timeout, job.WorkerMinInterval = agyQuotaCheckEvery, agyQuotaTimeout, usage.AgyAfterUseEvery
			seen := usage.AgySeenGroupsFile()
			if seen != "" && os.Getenv("MARSHAL_NO_USAGE_PROBES") == "" {
				if cached, ok := usage.CachedAgy(time.Now(), seen); ok && cached.Known {
					job.initial = cached
				}
			}
			job.whenDisabled = func(now time.Time) usage.Quota {
				// The last figures any Marshal process read, without agy.
				if os.Getenv("MARSHAL_NO_USAGE_PROBES") == "" {
					if q, ok := usage.CachedAgy(now, seen); ok {
						return q
					}
				}
				return usage.Quota{Provider: "agy", ReadAt: now, Reason: usage.ReasonDisabled}
			}
			job.Read = func(ctx context.Context, now time.Time) usage.Quota {
				if seen == "" {
					return usage.Unexposed("agy")
				}
				return usage.ReadAgyContext(ctx, now, seen)
			}
		}
		jobs = append(jobs, job)
	}
	return jobs
}

// claudeReportedItself reports whether q's figures come from Claude Code's own
// reports on this computer, not from a read with the owner's sign-in.
func claudeReportedItself(q usage.Quota) bool {
	return q.From == "claude config" || q.From == "claude usage report"
}

// readClaudeWithoutSignIn is Claude's quota while the owner has the sign-in
// read turned off: what Claude Code reported on this computer, or unknown. It
// opens no credential and makes no request.
func readClaudeWithoutSignIn(now time.Time) usage.Quota {
	for _, name := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX",
		"CLAUDE_CODE_USE_FOUNDRY", "ANTHROPIC_BASE_URL", "ANTHROPIC_PROFILE"} {
		if os.Getenv(name) != "" {
			// Claude does not run on a subscription, as in the live read.
			return usage.Unexposed("claude")
		}
	}
	if os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") != "" || os.Getenv("CLAUDE_SECURESTORAGE_CONFIG_DIR") != "" {
		// The local reports may belong to another account.
		return usage.Quota{Provider: "claude", ReadAt: now, Reason: usage.ReasonNotReported}
	}
	return usage.ReadClaude(now, usage.ClaudeConfigFile(), usage.ClaudeRateLimitCache())
}

// NewQuotaPollingService lets a standalone workspace use the same quota
// collector when no application polling service is attached.
func NewQuotaPollingService(root string) *PollingService {
	service := NewPollingServiceWithOptions(PollingOptions{QuotaJobs: providerQuotaJobs(root)})
	service.bindStartCodexHome(root)
	return service
}

func (s *PollingService) runQuotaPoller(ctx context.Context, index int, job QuotaJob) {
	defer s.wg.Done()
	if job.Every <= 0 {
		job.Every = ProviderQuotaPollEvery
	}
	if job.Timeout <= 0 {
		job.Timeout = fileQuotaTimeout
	}
	next := time.NewTimer(0)
	defer next.Stop()
	var local <-chan time.Time
	if job.localChanged != nil {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		local = t.C
	}
	var lastRead time.Time
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-local:
			// A local report changed. Re-read files without waking the CLI
			// or postponing its independent refresh deadline. A Codex home
			// not in use waits for its own slower schedule.
			if s.quotaJobInUse(index) && job.localChanged() {
				localJob := job
				if job.localRead != nil {
					localJob.Read = job.localRead
				}
				s.readQuota(ctx, index, localJob, nil)
			}
		case <-next.C:
			inUse := s.quotaJobInUse(index)
			if !inUse && !lastRead.IsZero() && time.Since(lastRead) < codexOtherHomeEvery {
				// A Codex home not in use is read every codexOtherHomeEvery;
				// the shorter tick notices at once when it is put in use.
				next.Reset(job.Every)
				continue
			}
			var failure error
			if job.AutoRefresh && inUse {
				failure = quotaRefreshFailure(s.refreshQuota(ctx, job))
			}
			lastRead = time.Now()
			s.readQuota(ctx, index, job, failure)
			next.Reset(job.Every)
		case <-s.workerDone[index]:
			// Coalesce workers that finish in a burst. A pending timer
			// always runs after the last finish it consumed.
			next.Reset(max(0, job.WorkerMinInterval-time.Since(lastRead)))
		case reply := <-s.kicks[index]:
			result := s.refreshQuota(ctx, job)
			reply <- result
			if failure := quotaRefreshFailure(result); result.Changed || failure != nil {
				s.readQuota(ctx, index, job, failure)
			}
		}
	}
}

// providerEnabled reports whether the project lets provider take work.
// Without a project (a standalone workspace) every provider is on.
func (s *PollingService) providerEnabled(provider string) bool {
	if s.runtime == nil || s.runtime.store == nil {
		return true
	}
	saved, err := s.runtime.store.GetMarshalSettings(context.Background(), s.runtime.ProjectID())
	return err != nil || saved.Value.ProviderEnabled(provider)
}

// quotaJobInUse reports whether job index is read on the full schedule: every
// job except a Codex home that is not the one in use.
func (s *PollingService) quotaJobInUse(index int) bool {
	if s.quotaJobs[index].Home == "" {
		return true
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	return s.jobAccountLocked(index) == ""
}

// refreshCodexCandidatesLocked asks the other Codex homes for an app-server
// refresh, at most every CodexAppServerEvery, so the owner's card about a
// home in use that runs low has current readings to offer. Only a home a
// refresh could make a candidate is asked: one whose reading is missing,
// stale or failed. A home read as without room for model stays so until its
// window resets, and a current reading needs no refresh.
func (s *PollingService) refreshCodexCandidatesLocked(model string, now time.Time) {
	if !s.codexCandidatesAt.IsZero() && now.Sub(s.codexCandidatesAt) < usage.CodexAppServerEvery {
		return
	}
	s.codexCandidatesAt = now
	for i, job := range s.quotaJobs {
		if job.Provider != "codex" || job.Home == "" || job.Refresh == nil || s.jobAccountLocked(i) == "" {
			continue
		}
		q := s.quotas[i]
		if left, known := codexHomeLeft(q, model, now); known && !HasDispatchRoom("codex", left) {
			continue // Spent until its reset.
		}
		if q.Provider != "" && q.Known && !q.CodexStaleAt(now) && q.Err == "" {
			continue // Current already.
		}
		select {
		case s.kicks[i] <- make(chan LimitRefreshResult, 1):
		default: // A refresh is already queued.
		}
	}
}

// LimitRefresh describes a request for one provider account. Its result
// is buffered so the poller can complete even after the caller leaves.
type LimitRefresh struct {
	Label  string
	Result <-chan LimitRefreshResult
}

type LimitRefreshResult struct {
	Changed bool
	Queued  bool
	Err     error
}

// RefreshLimits asks every Codex home that supports an app-server refresh to
// run it now and returns immediately.
func (s *PollingService) RefreshLimits() []LimitRefresh {
	if s == nil {
		return nil
	}
	var requested []LimitRefresh
	for i, job := range s.quotaJobs {
		if job.Refresh == nil {
			continue
		}
		label := job.Label
		if label == "" {
			label = job.Provider
		}
		reply := make(chan LimitRefreshResult, 1)
		requested = append(requested, LimitRefresh{Label: label, Result: reply})
		select {
		case s.kicks[i] <- reply:
		default:
			reply <- LimitRefreshResult{Queued: true}
		}
	}
	return requested
}

func (s *PollingService) refreshQuota(ctx context.Context, job QuotaJob) LimitRefreshResult {
	refreshCtx, cancel := context.WithTimeout(ctx, codexRefreshTimeout)
	defer cancel()
	changed, err := job.Refresh(refreshCtx, s.now())
	return LimitRefreshResult{Changed: changed, Err: err}
}

func (r *Runtime) workerQuotaFinished(provider string) {
	if r != nil {
		r.pollingService.Load().WorkerFinished(providerspec.Canonical(provider))
	}
}

// WorkerFinished wakes the dispatch account. Other accounts keep their own schedule.
func (s *PollingService) WorkerFinished(provider string) {
	if s == nil {
		return
	}
	if provider == "agy" {
		usage.NoteAgyUsed()
	}
	s.quotaMu.Lock()
	var dispatch []int
	for i, job := range s.quotaJobs {
		if job.Provider == provider && s.jobAccountLocked(i) == "" {
			dispatch = append(dispatch, i)
		}
	}
	s.quotaMu.Unlock()
	for _, i := range dispatch {
		select {
		case s.workerDone[i] <- struct{}{}:
		default:
		}
	}
}

func quotaRefreshFailure(result LimitRefreshResult) error {
	if result.Changed || errors.Is(result.Err, usage.ErrCodexLimitsBusy) {
		return nil // A completed attempt has already stored its diagnostic.
	}
	if _, throttled := errors.AsType[*usage.CodexLimitsCooldown](result.Err); throttled {
		return nil
	}
	return result.Err
}

func (s *PollingService) readQuota(ctx context.Context, index int, job QuotaJob, refreshErr error) {
	readAt := s.now()
	if job.whenDisabled != nil && !s.providerEnabled(job.Provider) {
		s.publishQuota(index, job, job.whenDisabled(readAt), readAt)
		return
	}
	if s.dropSignInQuota(index, job, readAt) {
		return // The next look at the local reports reads them.
	}
	readCtx, cancel := context.WithTimeout(ctx, job.Timeout)
	defer cancel()
	result := make(chan usage.Quota, 1)
	go func() { result <- job.Read(readCtx, readAt) }()
	select {
	case q := <-result:
		if ctx.Err() != nil {
			return
		}
		if readCtx.Err() != nil {
			q = usage.Quota{Err: "The provider limit read timed out."}
		}
		if q.Err == "" && refreshErr != nil {
			q.Err = refreshErr.Error()
		}
		s.publishQuota(index, job, q, readAt)
		// The owner may have turned the switch off during the read.
		s.dropSignInQuota(index, job, readAt)
	case <-readCtx.Done():
		if ctx.Err() != nil {
			return
		}
		s.publishQuota(index, job, usage.Quota{Err: "The provider limit read timed out."}, readAt)
		// Some local file operations cannot honor a context. Keep at most
		// one outstanding read per account even if such an operation hangs.
		select {
		case <-result:
		case <-ctx.Done():
		}
	}
}

// dropSignInQuota forgets figures read with the owner's sign-in once they turn
// that read off, and reports whether there were any. Unknown is published on
// its own first: local reports are often older or name fewer windows, and must
// not be completed from the dropped figures.
func (s *PollingService) dropSignInQuota(index int, job QuotaJob, readAt time.Time) bool {
	if job.signInOff == nil || !job.signInOff() {
		return false
	}
	s.quotaMu.Lock()
	held := s.quotas[index]
	s.quotaMu.Unlock()
	if !held.Known || claudeReportedItself(held) {
		return false
	}
	s.publishQuota(index, job, usage.Unexposed(job.Provider), readAt)
	return true
}

func (s *PollingService) publishQuota(index int, job QuotaJob, next usage.Quota, readAt time.Time) {
	// Account comes from the job; Label, Plan, PlanAsOf and Email from the
	// read, which only the job's label backs.
	next.Provider = job.Provider
	if next.Label == "" {
		next.Label = job.Label
	}
	if next.ReadAt.IsZero() {
		next.ReadAt = readAt
	}
	if !next.Known && next.Err == "" && !quotaState(next.Reason) {
		// No figures and no state the provider reported: the read failed
		// (a parse failure, or a CLI that answered with nothing usable).
		next.Err = "The provider did not report limits."
		if next.Reason != "" {
			next.Err = "The limit report could not be read (" + next.Reason + ")."
		}
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	// The account is the job's now: a Codex home's changes with the home in use.
	next.Account = s.jobAccountLocked(index)
	previous := s.quotas[index]
	if next.Known && previous.Known && !next.AsOf.IsZero() && next.AsOf.Before(previous.AsOf) && next.Err == "" {
		next.Err = "The provider returned an older limit report."
	}
	if next.Err != "" && next.Err != previous.Err {
		slog.Warn("provider limit read failed", "provider", job.Provider, "cause", next.Err)
	}
	if next.Err != "" && next.Reason != usage.ReasonNotSignedIn && next.Reason != usage.ReasonGoKeyRejected && next.Reason != usage.NotExposed && previous.Known && (!next.Known || next.AsOf.Before(previous.AsOf)) {
		// Only a failed read keeps the last good figures, marked stale.
		at, err := next.ReadAt, next.Err
		next = previous
		next.ReadAt, next.Err, next.Stale = at, err, true
	}
	updateQuotaWindows(&next, readAt)
	if next.Known && next.Err != "" {
		next.Stale = true
	}
	if !next.Known && next.Reason == "" && next.Err != "" {
		next.Reason = usage.ReasonQuotaFailed
	}
	s.measureLimitReading(job, next)
	if reflect.DeepEqual(s.quotas[index], next) {
		return
	}
	next.Windows, next.Offer = slices.Clone(next.Windows), slices.Clone(next.Offer)
	s.quotas[index] = next
	if job.Provider == "codex" {
		// The home in use just read as spent, or another home just read
		// with limit left: ask the owner, once.
		s.askCodexSwitchLocked("", readAt)
	}
	s.hub.PublishObservation(control.Observation{Quotas: s.quotaSnapshotLocked()})
}

// quotaState reports whether a reading with no figures and no error is the
// provider's state (signed out, reset, no report yet, too old, not exposed)
// rather than a failed read. A state replaces the old figures.
func quotaState(reason string) bool {
	switch reason {
	case usage.NotExposed, usage.ReasonNotSignedIn, usage.ReasonReset, usage.ReasonNoFile,
		usage.ReasonNotReported, usage.ReasonStale, usage.ReasonDisabled:
		return true
	}
	return false
}

// updateQuotaWindows brings a retained quota's window readings up to now.
func updateQuotaWindows(q *usage.Quota, now time.Time) {
	if !q.Known {
		return
	}
	q.Windows = slices.Clone(q.Windows)
	for i, w := range q.Windows {
		q.Windows[i] = w.At(now)
	}
}

// Quotas returns the currently published account snapshots without waiting
// for the TUI's observer to finish processing an earlier event.
func (s *PollingService) Quotas() []usage.Quota {
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	return s.quotaSnapshotLocked()
}

func (s *PollingService) quotaSnapshotLocked() []usage.Quota {
	var out []usage.Quota
	for i, q := range s.quotas {
		job := s.quotaJobs[i]
		if q.Provider == "" && job.Label != "" {
			q = usage.Quota{Provider: job.Provider, Account: s.jobAccountLocked(i), Reason: usage.CheckingLimits}
		}
		if q.Provider != "" {
			if q.Label == "" {
				q.Label = job.Label
			}
			q.Windows, q.Offer = slices.Clone(q.Windows), slices.Clone(q.Offer)
			out = append(out, q)
		}
	}
	return out
}
