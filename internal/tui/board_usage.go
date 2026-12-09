package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/usage"
)

// usageRefreshEvery is how often the vitals row's provider quota is read
// again while a TUI screen is on screen.
const usageRefreshEvery = 30 * time.Second

// usageState is the last provider quota read for the vitals row. It holds
// only what the providers wrote locally; nothing here is estimated.
type usageState struct {
	mu     sync.Mutex
	read   bool
	quotas []usage.Quota
	// readFn and every replace the reader and the refresh interval in
	// tests; nil and zero mean readUsage and usageRefreshEvery.
	readFn func(time.Time) []usage.Quota
	every  time.Duration
	// warned is each low window already noted in its reset period, and
	// planNoted each plan whose limit check is in Activity (board_limits.go).
	warned    map[string]limitWarned
	planNoted map[string]bool
}

// startUsage reads the providers' quota every usageRefreshEvery while a TUI
// screen is up, until ctx is done. A read never runs on the render path.
func (w *Workspace) startUsage(ctx context.Context) {
	if w.polling != nil {
		return
	}
	w.usage.mu.Lock()
	read, every := w.usage.readFn, w.usage.every
	w.usage.mu.Unlock()
	if read == nil {
		root := ""
		if w.runtime != nil {
			root = w.runtime.ProjectRoot()
		}
		w.startQuotaPolling(ctx, app.NewQuotaPollingService(root))
		return
	}
	if every <= 0 {
		every = usageRefreshEvery
	}
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			if w.screenShown() {
				w.storeUsage(read(time.Now()))
				// The chat's title carries its provider's limit; a reading, or
				// a reset countdown that moved, reaches it within one read.
				if w.dock.docked.Load() {
					w.kickDock()
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (w *Workspace) startQuotaPolling(ctx context.Context, service *app.PollingService) {
	w.SetPollingService(service)
	w.startBackground(ctx, func(ctx context.Context) {
		service.Start(ctx)
		defer service.Stop()
		w.observePolling(ctx)
	})
}

// readUsage is the launch check's direct reading if the poller has no snapshot.
func (w *Workspace) readUsage(now time.Time) []usage.Quota {
	if qs, ok := w.usageQuotas(); ok {
		return qs
	}
	root := ""
	if w.runtime != nil {
		root = w.runtime.ProjectRoot()
	}
	return providers.ReadQuotas(now, providers.QuotaInput{Root: root, MarshalRecords: true})
}

// usageQuotas is the last reading, copied; ok is false before the first.
func (w *Workspace) usageQuotas() (qs []usage.Quota, ok bool) {
	if w.polling != nil {
		if qs := w.polling.Quotas(); qs != nil {
			return qs, true
		}
	}
	w.usage.mu.Lock()
	defer w.usage.mu.Unlock()
	if !w.usage.read {
		return nil, false
	}
	return slices.Clone(w.usage.quotas), true
}

// storeUsage caches a reading, notes any window that ran low and the limit
// check of a plan about to run, and repaints the screen when the figure the
// vitals row shows changed.
func (w *Workspace) storeUsage(qs []usage.Quota) {
	now := time.Now()
	after := usageKey(qs, now)
	w.usage.mu.Lock()
	before := ""
	if w.usage.read {
		before = usageKey(w.usage.quotas, now)
	}
	w.usage.quotas, w.usage.read = qs, true
	w.usage.mu.Unlock()
	// A move to another Codex home that MARSHAL made by itself is said once.
	for _, note := range w.polling.CodexHomeNotes() {
		w.RecordActivity(note)
	}
	w.warnLowLimits(qs, now)
	w.notePlanLimits(w.marshalPanel())
	if after != before {
		w.requestRepaint()
	}
}

// usageKey is each quota's provider, the figure the vitals row would show
// (or its reason when unknown) and whether it is stale, so a reading that
// changes nothing the row shows does not repaint.
func usageKey(qs []usage.Quota, now time.Time) string {
	var b strings.Builder
	for _, q := range qs {
		fig, _, ok := limitFigure(q, now)
		if !ok {
			fig = q.Reason
		}
		fmt.Fprintf(&b, "%s|%s|%s|%v|%s|%s|%s|%s|%s;", q.Provider, q.Account, fig, quotaStale(q, now), q.AsOf, q.Err, q.Label, q.Plan, q.Email)
	}
	return b.String()
}

// usageLeft is the percent a window has left: the one quantity every limit
// figure shows (picker, quota card, launch scan, vitals row, chat title,
// Providers view), labelled "left".
func usageLeft(win usage.Window) int {
	return app.QuotaLeft(win)
}
