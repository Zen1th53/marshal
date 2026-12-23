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
	// display holds the last visible windows by provider account while a
	// refresh temporarily leaves them out.
	display map[[2]string][]usage.Window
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
				changed := w.storeUsage(read(time.Now()))
				// The chat's title carries its provider's limit; a reading, or
				// a reset countdown that moved, reaches it within one read.
				if changed && w.dock.docked.Load() {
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

// displayUsageQuotas keeps incomplete refreshes from clearing the top bar.
// Usage other than the display continues to read the current snapshot.
func (w *Workspace) displayUsageQuotas(now time.Time) ([]usage.Quota, bool) {
	w.usage.mu.Lock()
	defer w.usage.mu.Unlock()
	var quotas []usage.Quota
	if w.polling != nil {
		// Keep the reader's home label while its first reading is pending.
		quotas = w.polling.Quotas()
		if len(quotas) == 0 {
			quotas = nil
		}
	}
	if quotas == nil {
		if !w.usage.read {
			return nil, false
		}
		quotas = slices.Clone(w.usage.quotas)
	}
	previous := w.usage.display
	w.usage.display = make(map[[2]string][]usage.Window, len(quotas))
	for i := range quotas {
		q := &quotas[i]
		if q.Reason == usage.CheckingLimits {
			continue
		}
		account := q.Account
		if q.Provider == "codex" {
			account = q.Label
		}
		key := [2]string{q.Provider, account}
		switch q.Reason {
		case "", usage.ReasonReset, usage.ReasonNoFile, usage.ReasonNotReported, usage.ReasonStale, usage.ReasonQuotaFailed:
			q.Windows = slices.Clone(q.Windows)
			for _, last := range previous[key] {
				if !reportedLimitWindow(last) || now.Sub(last.ResetsAt) >= usage.FreshFor ||
					(last.LeftPercent == 0 && !last.ResetsAt.After(now)) {
					continue
				}
				at := slices.IndexFunc(q.Windows, func(win usage.Window) bool {
					return win.Label == last.Label && win.LimitID == last.LimitID
				})
				switch {
				case at < 0:
					q.Windows = append(q.Windows, last)
				case !q.Windows[at].Known() && !q.Windows[at].Disabled:
					q.Windows[at] = last
				default:
					continue
				}
				q.Known, q.Stale = true, true
			}
			w.usage.display[key] = q.Windows
		}
	}
	return quotas, true
}

// storeUsage caches a reading, notes any window that ran low and the limit
// check of a plan about to run, and repaints the screen when the figure the
// vitals row shows changed.
func (w *Workspace) storeUsage(qs []usage.Quota) bool {
	now := time.Now()
	after := usageKey(qs, now)
	w.usage.mu.Lock()
	before := ""
	if w.usage.read {
		before = usageKey(w.usage.quotas, now)
	}
	w.usage.quotas, w.usage.read = qs, true
	w.usage.mu.Unlock()
	// The question about a spent Codex home, and the owner's answer, are said once.
	for _, note := range w.polling.CodexHomeNotes() {
		w.RecordActivity(note)
	}
	w.warnLowLimits(qs, now)
	w.notePlanLimits(w.marshalPanel())
	if after != before {
		w.requestRepaint()
	}
	return after != before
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
		if q.ResetCredits != nil {
			fmt.Fprintf(&b, "credits=%d;", *q.ResetCredits)
		}
		if q.UsageAllowed != nil {
			fmt.Fprintf(&b, "allowed=%t;", *q.UsageAllowed)
		}
		for _, win := range q.Windows {
			fmt.Fprintf(&b, "%s|%s|%g|%v|%v;", win.Label, win.LimitID, win.LeftPercent, win.ResetsAt, win.Disabled)
		}
	}
	return b.String()
}

// usageLeft is the percent a window has left: the one quantity every limit
// figure shows (picker, quota card, launch scan, vitals row, chat title,
// Providers view), labelled "left".
func usageLeft(win usage.Window) int {
	return app.QuotaLeft(win)
}
