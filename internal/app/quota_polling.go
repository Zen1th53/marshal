package app

import (
	"context"
	"reflect"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/usage"
)

const (
	fileQuotaTimeout    = 5 * time.Second
	codexRefreshTimeout = 15 * time.Second // one app-server read, plus cleanup
	agyQuotaTimeout     = 55 * time.Second // 20 seconds for models, 30 for /usage, plus cleanup
)

// QuotaJob reads one provider account. Each account has its own schedule and
// deadline. The zero account is the provider's default.
type QuotaJob struct {
	Provider string
	Account  string
	Every    time.Duration
	Timeout  time.Duration
	Read     func(context.Context, time.Time) usage.Quota
	// Refresh, when set, is a costlier read run only on an explicit
	// refresh (RefreshLimits), never on the schedule; Read then picks up
	// what it found.
	Refresh func(context.Context, time.Time) (changed bool, err error)
}

func providerQuotaJobs(root string) []QuotaJob {
	input := providers.QuotaInput{Root: root, MarshalRecords: true}
	var jobs []QuotaJob
	for _, provider := range providers.All() {
		job := QuotaJob{
			Provider: provider.Spec().ID,
			Read: func(_ context.Context, now time.Time) usage.Quota {
				return provider.Quota(now, input)
			},
		}
		switch job.Provider {
		case "codex":
			// Every 30 seconds: the session log Codex writes and the last
			// app-server read cached for this home, read from disk. The
			// app-server itself starts only on an explicit refresh.
			home, homeErr := provider.Spec().StateDirIn(nil, root)
			job.Read = func(_ context.Context, now time.Time) usage.Quota {
				if homeErr != nil {
					return usage.Quota{Reason: usage.ReasonNoFile, Err: "Could not find the configured Codex home."}
				}
				return usage.ReadCodexLimits(now, home)
			}
			if homeErr == nil {
				job.Refresh = func(ctx context.Context, now time.Time) (bool, error) {
					return usage.RefreshCodexLimits(ctx, home, now)
				}
			}
		case "agy":
			job.Every, job.Timeout = usage.AgyQuotaEvery, agyQuotaTimeout
			job.Read = func(ctx context.Context, now time.Time) usage.Quota {
				seen := usage.AgySeenGroupsFile()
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

// NewQuotaPollingService lets a standalone workspace use the same quota
// collector when no application polling service is attached.
func NewQuotaPollingService(root string) *PollingService {
	return NewPollingServiceWithOptions(PollingOptions{QuotaJobs: providerQuotaJobs(root)})
}

func (s *PollingService) runQuotaPoller(ctx context.Context, index int, job QuotaJob) {
	defer s.wg.Done()
	if job.Every <= 0 {
		job.Every = ProviderQuotaPollEvery
	}
	if job.Timeout <= 0 {
		job.Timeout = fileQuotaTimeout
	}
	next := time.NewTimer(job.Every)
	defer next.Stop()
	s.readQuota(ctx, index, job)
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-next.C:
			next.Reset(job.Every)
			s.readQuota(ctx, index, job)
		case <-s.kicks[index]:
			// Refresh and periodic reads share one account's poller. A
			// throttled refresh leaves the periodic schedule alone.
			if s.refreshQuota(ctx, job) {
				s.readQuota(ctx, index, job)
			}
		}
	}
}

// RefreshLimits asks every account with a refresh-only read (Codex's
// app-server) to run it now. It returns at once; a refresh already asked
// for and not yet run is not asked twice.
func (s *PollingService) RefreshLimits() {
	if s == nil {
		return
	}
	for i, job := range s.quotaJobs {
		if job.Refresh == nil {
			continue
		}
		select {
		case s.kicks[i] <- struct{}{}:
		default:
		}
	}
}

func (s *PollingService) refreshQuota(ctx context.Context, job QuotaJob) bool {
	refreshCtx, cancel := context.WithTimeout(ctx, codexRefreshTimeout)
	defer cancel()
	changed, _ := job.Refresh(refreshCtx, s.now())
	return changed
}

func (s *PollingService) readQuota(ctx context.Context, index int, job QuotaJob) {
	readAt := s.now()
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
		s.publishQuota(index, job, q, readAt)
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

func (s *PollingService) publishQuota(index int, job QuotaJob, next usage.Quota, readAt time.Time) {
	next.Provider, next.Account = job.Provider, job.Account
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
	previous := s.quotas[index]
	if next.Known && previous.Known && !next.AsOf.IsZero() && next.AsOf.Before(previous.AsOf) && next.Err == "" {
		next.Err = "The provider returned an older limit report."
	}
	if next.Err != "" && previous.Known && (!next.Known || next.AsOf.Before(previous.AsOf)) {
		// Only a failed read keeps the last good figures, marked stale.
		at, err := next.ReadAt, next.Err
		next = previous
		next.ReadAt, next.Err, next.Stale = at, err, true
	}
	expireWindows(&next, readAt)
	if next.Known && next.Err != "" {
		next.Stale = true
	}
	if !next.Known && next.Reason == "" && next.Err != "" {
		next.Reason = next.Err
	}
	if reflect.DeepEqual(s.quotas[index], next) {
		return
	}
	next.Windows, next.Offer = slices.Clone(next.Windows), slices.Clone(next.Offer)
	s.quotas[index] = next
	s.hub.PublishObservation(control.Observation{Quotas: s.quotaSnapshotLocked()})
}

// quotaState reports whether a reading with no figures and no error is the
// provider's state (signed out, reset, no report yet, too old, not exposed)
// rather than a failed read. A state replaces the old figures.
func quotaState(reason string) bool {
	switch reason {
	case usage.NotExposed, usage.ReasonNotSignedIn, usage.ReasonReset, usage.ReasonNoFile,
		usage.ReasonNotReported, usage.ReasonStale:
		return true
	}
	return false
}

// expireWindows blanks every window whose reset time is not after now, as
// the readers do, so a retained snapshot never reports a window that has
// already reset. A quota left with no known window is no longer known.
func expireWindows(q *usage.Quota, now time.Time) {
	if !q.Known || now.IsZero() {
		return
	}
	known := false
	q.Windows = slices.Clone(q.Windows)
	for i, w := range q.Windows {
		if w.Known() && !w.ResetsAt.After(now) {
			q.Windows[i].LeftPercent, q.Windows[i].ResetsAt = 0, time.Time{}
			continue
		}
		known = known || w.Known()
	}
	if !known {
		q.Known, q.Stale = false, false
		if q.Reason == "" {
			q.Reason = usage.ReasonReset
		}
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
	for _, q := range s.quotas {
		if q.Provider != "" {
			q.Windows, q.Offer = slices.Clone(q.Windows), slices.Clone(q.Offer)
			out = append(out, q)
		}
	}
	return out
}
