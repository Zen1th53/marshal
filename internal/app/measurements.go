package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/measure"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/worker"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

// Marshal keeps a few measurements of its own work on this computer: how long
// checks run, how long workers print nothing and how much memory they hold, and
// how long provider limits last. They are a record only. Nothing reads them to
// decide anything, and no failure to measure or to save reaches the work.

// measurementSaveTimeout bounds how long saving one measurement may hold up the
// work it belongs to.
const measurementSaveTimeout = 2 * time.Second

func saveMeasurement(ctx context.Context, state *store.Store, projectID string, m store.Measurement) {
	if state == nil || projectID == "" {
		return
	}
	// A stopped run's measurement is still a measurement.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), measurementSaveTimeout)
	defer cancel()
	m.At = time.Now()
	if err := state.RecordMeasurement(ctx, projectID, m); err != nil {
		slog.Debug("measurement not saved", "kind", string(m.Kind), "cause", err)
	}
}

// checkSubject names a check without its command, which may hold private text.
// It is the same for the same command of the same project only.
func checkSubject(projectID, command string) string {
	sum := sha256.Sum256([]byte(projectID + "\x00" + strings.TrimSpace(command)))
	return hex.EncodeToString(sum[:12])
}

// timeChecks makes the checks that run under the returned context be timed.
func (s *MarshalService) timeChecks(ctx context.Context, purpose string) context.Context {
	if s.Store == nil {
		return ctx
	}
	return driver.WithCheckTiming(ctx, func(t driver.CheckTiming) {
		saveMeasurement(ctx, s.Store, s.ProjectID, store.Measurement{
			Kind: store.MeasuredCheck, Subject: checkSubject(s.ProjectID, t.Command),
			Check: &store.CheckMeasurement{Purpose: purpose, Ran: t.Ran, ExitZero: t.ExitZero, Cut: t.Cut},
		})
	})
}

// hostSlept is worker.HostSleepTime, asked again when a busy computer made the
// sample unreliable.
func hostSlept() time.Duration {
	slept := worker.HostSleepTime()
	for try := 0; slept < 0 && try < 2; try++ {
		slept = worker.HostSleepTime()
	}
	return slept
}

func momentNow() measure.Moment {
	return measure.Moment{At: time.Now(), Slept: hostSlept()}
}

// workerMeasure measures one worker attempt. An attempt that this Marshal did
// not launch itself, such as one found after a restart, has none.
type workerMeasure struct {
	*measure.Worker
	ended chan struct{}
}

type workerMeasureKey struct{}

// measureWorker measures the worker that is launched with the returned context.
func (s *MarshalService) measureWorker(ctx context.Context, mode marshal.WorkerMode) (context.Context, *workerMeasure) {
	m := &workerMeasure{Worker: measure.NewWorker(hostSlept), ended: make(chan struct{})}
	if mode == marshal.Governed {
		// A governed attempt also runs commands of Marshal's own, such as model
		// discovery. Only its worker process is measured: meterTaskWorker.
		return context.WithValue(ctx, workerMeasureKey{}, m), m
	}
	return workerterminal.WithMeter(ctx, m), m
}

// meterTaskWorker makes the governed worker process that runs under the
// returned context be measured. The caller calls exited when it has ended.
func meterTaskWorker(ctx context.Context) (metered context.Context, exited func()) {
	if m, _ := ctx.Value(workerMeasureKey{}).(*workerMeasure); m != nil {
		return workerterminal.WithMeter(ctx, m), m.Exited
	}
	return ctx, func() {}
}

// follow ends the measurement with the worker, not with whatever Marshal does
// with its result afterwards. A nil handle means there is no worker to follow.
func (m *workerMeasure) follow(h *driver.Handle) {
	if h == nil {
		m.End()
		close(m.ended)
		return
	}
	go func() {
		<-h.Done()
		m.End()
		close(m.ended)
	}()
}

// measuredModel is the model an attempt was launched with, else the one its
// result names; empty when neither does.
func measuredModel(dispatch MarshalDispatch, handin marshal.HandIn) string {
	if name := dispatch.Handle.Request().Model; name != "" {
		return name
	}
	return handin.Model
}

// recordWorkerMeasured saves what was measured of an attempt that has ended.
func (s *MarshalService) recordWorkerMeasured(ctx context.Context, dispatch MarshalDispatch, handin marshal.HandIn) {
	if dispatch.measured == nil {
		return
	}
	observed, runErr, done := dispatch.Handle.Outcome()
	if !done {
		return // Still being stopped.
	}
	<-dispatch.measured.ended
	result, ok := dispatch.measured.Result()
	if !ok {
		return
	}
	request := dispatch.Handle.Request()
	saveMeasurement(ctx, s.Store, s.ProjectID, store.Measurement{
		Kind: store.MeasuredWorker, Subject: providerHealthKey(request.Task.Worker),
		Worker: &store.WorkerMeasurement{
			Model: measuredModel(dispatch, handin), Mode: string(dispatch.Driver.Mode()),
			Finished: runErr == nil && observed.ExitCode == 0, Printed: result.Printed,
			LongestSilence: result.Longest, EndSilence: result.Trailing,
			PeakMemory: result.PeakBytes, MemoryLooks: result.Looks,
		},
	})
}

func (s *MarshalService) limitKey(dispatch MarshalDispatch, handin marshal.HandIn) measure.LimitKey {
	return measure.LimitKey{Provider: providerHealthKey(dispatch.Handle.Request().Task.Worker),
		Model: measuredModel(dispatch, handin), Home: dispatch.codexHomeID}
}

// measureLimitHit starts measuring the limit a worker stopped at.
func (s *MarshalService) measureLimitHit(dispatch MarshalDispatch, handin marshal.HandIn, reason string) {
	// A worker that hung is handled like a limit, but it is not one.
	if s.runtime == nil || dispatch.measured == nil || strings.Contains(strings.ToLower(reason), "worker stalled:") {
		return
	}
	s.runtime.limitWaits.Hit(s.limitKey(dispatch, handin), dispatch.measured.Launched(), momentNow())
}

// measureLimitOver ends the measurement of a limit that a finished worker shows
// to be over.
func (s *MarshalService) measureLimitOver(ctx context.Context, dispatch MarshalDispatch, handin marshal.HandIn) {
	if s.runtime == nil || dispatch.measured == nil {
		return
	}
	if _, ran := dispatch.measured.Result(); !ran {
		return // No worker ran, as for an imported result.
	}
	if r, ok := s.runtime.limitWaits.Worked(s.limitKey(dispatch, handin), dispatch.measured.Launched()); ok {
		saveMeasurement(ctx, s.Store, s.ProjectID, limitMeasurement(r))
	}
}

func limitMeasurement(r measure.Recovery) store.Measurement {
	return store.Measurement{Kind: store.MeasuredLimit, Subject: r.Key.Provider,
		Limit: &store.LimitMeasurement{Model: r.Key.Model, Waited: r.Waited, Within: r.Within, By: r.By}}
}

// measureLimitReading ends the measurement of a limit that a provider's own
// report shows to be over. Only a report's figures count, never what a passed
// reset time would make of them.
func (s *PollingService) measureLimitReading(job QuotaJob, q usage.Quota) {
	if s.runtime == nil || !q.Known || q.Stale || q.Err != "" || q.AsOf.IsZero() {
		return
	}
	home := ""
	if job.Provider == "codex" {
		if home = usage.CodexHomeID(job.Home); home == "" {
			home = activeCodexHomeID()
		}
	}
	// One report can hold figures of different ages: it is as old as the oldest.
	reported := q.AsOf
	for _, w := range q.Windows {
		if w.Known() && !w.ObservedAt.IsZero() && w.ObservedAt.Before(reported) {
			reported = w.ObservedAt
		}
	}
	for _, r := range s.runtime.limitWaits.Read(job.Provider, home, reported, momentNow(),
		func(model string) (int, bool) { return q.UsedLeft(model, time.Time{}) },
		func(left int) bool { return HasDispatchRoom(job.Provider, left) }) {
		// The caller holds the limit readings' lock.
		go saveMeasurement(context.Background(), s.runtime.store, s.runtime.ProjectID(), limitMeasurement(r))
	}
}
