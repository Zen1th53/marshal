package tui

import (
	"context"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/usage"
)

// The quota card: the owner card for a run paused because every provider is
// at its limit. The work is saved; the owner either arms auto-resume with r
// (the run resumes as soon as a provider frees up or the reset time passes)
// or stops here with s. It is the inbox's first entry while the run waits.

// quotaResumeCheck is how often an armed quota card polls for a freed limit.
const quotaResumeCheck = app.QuotaResumeCheckEvery

// quotaCard arms auto-resume for the all-providers-at-limit pause. While
// armed a background loop resumes the run the moment a provider frees up or
// the reset time arrives, then disarms.
type quotaCard struct {
	mu     sync.Mutex
	armed  bool
	arming uint64 // counts the times it was armed
	cancel context.CancelFunc
	// Test seams; nil means the production clock, wait, resume call and
	// free-provider check.
	nowFn    func() time.Time
	waitFn   func(ctx context.Context, until time.Time) bool
	resumeFn func(ctx context.Context)
	freeFn   func() bool
}

func (qc *quotaCard) isArmed() bool {
	qc.mu.Lock()
	defer qc.mu.Unlock()
	return qc.armed
}

// providerLeftOrder is the providers a freed limit is looked for among.
var providerLeftOrder = []string{"codex", "claude", "agy", "opencode"}

// armQuotaResume arms auto-resume for the quota pause: a background loop
// resumes the run (the same path continue takes) as soon as the
// limits reader reports a candidate provider with limit left, or the reset
// time passes, then disarms. Arming twice is a no-op.
func (w *Workspace) armQuotaResume(parent context.Context, until time.Time) {
	qc := &w.quotaCard
	qc.mu.Lock()
	if qc.armed {
		qc.mu.Unlock()
		return
	}
	qc.armed = true
	qc.arming++
	arming := qc.arming
	ctx, cancel := context.WithCancel(parent)
	qc.cancel = cancel
	now, wait, resume, free := qc.nowFn, qc.waitFn, qc.resumeFn, qc.freeFn
	qc.mu.Unlock()

	if now == nil {
		now = time.Now
	}
	if wait == nil {
		wait = app.DefaultQuotaResumeWait
	}
	if resume == nil {
		// The owner chose to wait, but the resume itself comes later, without
		// a key: it must not answer whatever the run waits for by then.
		resume = func(c context.Context) {
			if _, err := w.marshalResume(withAutomaticProposalContext(c)); err != nil && c.Err() == nil {
				w.RecordActivity("The limit has reset, but the run did not go on by itself: " + err.Error())
			}
		}
	}
	if free == nil {
		free = w.anyProviderFree
	}

	w.requestRepaint()
	go func() {
		// A loop that was stopped can end after the owner armed the next one.
		// It must leave that one running.
		defer w.endQuotaResume(arming)
		app.AwaitQuotaResume(ctx, until, now, wait, free, resume)
	}()
}

// disarmQuotaResume stops the auto-resume loop and leaves the card on its
// resume key. Pressing s or a finished resume both call it.
func (w *Workspace) disarmQuotaResume() { w.endQuotaResume(0) }

// endQuotaResume disarms the arming with this number, or whichever is armed
// for 0.
func (w *Workspace) endQuotaResume(arming uint64) {
	qc := &w.quotaCard
	qc.mu.Lock()
	if arming != 0 && arming != qc.arming {
		qc.mu.Unlock()
		return
	}
	changed := qc.armed
	qc.armed = false
	if qc.cancel != nil {
		qc.cancel()
		qc.cancel = nil
	}
	qc.mu.Unlock()
	if changed {
		w.requestRepaint()
	}
}

// anyProviderFree reports whether the limits reader shows any candidate
// provider with known limit left.
func (w *Workspace) anyProviderFree() bool {
	for _, p := range providerLeftOrder {
		if left, known := w.providerLeft(p); known && app.HasDispatchRoom(p, left) {
			return true
		}
	}
	return false
}

// providerLeft reports a provider's percent limit left from the last local
// reading and whether it is known: the most-constrained known window of the
// model group Marshal would use there (usage.Quota.UsedLeft), the same
// figure the failover ranker reads. A provider with one limit per model
// family (agy) is not at 0% because a family Marshal does not run is spent.
func (w *Workspace) providerLeft(provider string) (int, bool) {
	qs, ok := w.usageQuotas()
	if !ok {
		return 0, false
	}
	q, _ := usage.DispatchQuota(qs, quotaProviderKey(provider))
	now := time.Now()
	if q.Provider == "agy" {
		win, known := q.AgyBindingAt("", now)
		if known {
			return usageLeft(win), true
		}
		return 0, false
	}
	return w.quotaAfterAuth(q).UsedLeft("", now)
}

// handleQuotaKey is the quota card's keys: r arms auto-resume, s stops here.
// It runs only while the run waits on the quota pause.
func (w *Workspace) handleQuotaKey(event KeyEvent, run boardmodel.RunHead) bool {
	if run.State != marshal.AwaitingUser || run.PauseKind != "quota" {
		return false
	}
	if event.Type != KeyRune {
		return false
	}
	switch event.Rune {
	case 'r':
		w.armQuotaResume(context.Background(), run.PauseUntil)
		return true
	case 's':
		w.disarmQuotaResume()
		w.RecordActivity("Stopped here. The work is saved; press r on the card to resume later.")
		return true
	}
	return false
}

// clickQuota is a click on a quota card button: the same path its key takes.
func (w *Workspace) clickQuota(action rune) {
	w.mu.RLock()
	p := w.state.Marshal
	w.mu.RUnlock()
	if p == nil {
		return
	}
	w.handleQuotaKey(KeyEvent{Type: KeyRune, Rune: action}, p.Board.Run)
}

// quotaCardActive reports whether the Board's run waits on the quota pause.
func (v boardVisual) quotaCardActive() bool {
	return v.board.Run.State == marshal.AwaitingUser && v.board.Run.PauseKind == "quota"
}
