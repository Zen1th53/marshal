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
	fileQuotaTimeout  = 5 * time.Second
	codexQuotaTimeout = 10 * time.Second // app-server plus local log fallback
	agyQuotaTimeout   = 55 * time.Second // 20 seconds for models, 30 for /usage, plus cleanup
)

// QuotaJob reads one provider account. Each account has its own schedule and
// deadline. The zero account is the provider's default.
type QuotaJob struct {
	Provider string
	Account  string
	Every    time.Duration
	Timeout  time.Duration
	Read     func(context.Context, time.Time) usage.Quota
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
			home, homeErr := provider.Spec().StateDirIn(nil, root)
			job.Timeout = codexQuotaTimeout
			job.Read = func(ctx context.Context, _ time.Time) usage.Quota {
				if homeErr != nil {
					return usage.Quota{Reason: usage.ReasonNoFile, Err: "Could not find the configured Codex home."}
				}
				return usage.ReadCodexAppServer(ctx, home)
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
	for ctx.Err() == nil {
		next := time.NewTimer(job.Every)
		s.readQuota(ctx, index, job)
		select {
		case <-ctx.Done():
			next.Stop()
			return
		case <-next.C:
		}
	}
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
	if !next.Known && next.Err == "" && next.Reason != usage.NotExposed {
		next.Err = next.Reason
		if next.Err == "" {
			next.Err = "The provider did not report limits."
		}
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	previous := s.quotas[index]
	if next.Known && previous.Known && !next.AsOf.IsZero() && next.AsOf.Before(previous.AsOf) && next.Err == "" {
		next.Err = "The provider returned an older limit report."
	}
	if next.Err != "" && previous.Known && (!next.Known || next.AsOf.Before(previous.AsOf)) {
		at, err := next.ReadAt, next.Err
		next = previous
		next.ReadAt, next.Err, next.Stale = at, err, true
	}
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
