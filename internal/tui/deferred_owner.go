package tui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/store"
)

func (w *Workspace) ownsDeferredOrders() bool {
	return w.store != nil && w.projectID != "" && w.runtime != nil && w.runtime.IsLifecycleOwner() &&
		(w.executionClient == nil || w.executionHost != nil)
}

var deferredOwnerRunLocks sync.Map

var errBoardOrderJournal = errors.New("the saved Board command could not be marked as started")

// kickDeferredOwnerOrders applies, in the background and in order, what was
// saved for the run once its running step reaches a safe point.
func (w *Workspace) kickDeferredOwnerOrders(runID string) {
	w.kickDeferredOrders(runID, "")
}

func (w *Workspace) kickDeferredOrders(runID, task string) {
	if !w.ownsDeferredOrders() || runID == "" {
		return
	}
	w.startBackground(context.Background(), func(ctx context.Context) { w.drainDeferredOrders(ctx, runID, task) })
}

func (w *Workspace) drainDeferredOrders(ctx context.Context, runID, task string) {
	// Settle what an earlier process left claimed before this process claims
	// anything. Board commands use one queue per task, independent of chat.
	w.recoverDeferredOwnerOrdersOnce(ctx)
	v, _ := deferredOwnerRunLocks.LoadOrStore(w.projectID+"\x00"+runID+"\x00"+task, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	bare := w.runtime.Marshal()
	for bare != nil && ctx.Err() == nil {
		var o store.DeferredOwnerOrder
		var found bool
		var err error
		if task == "" {
			o, found, err = w.store.ClaimDeferredOwnerOrder(ctx, w.projectID, runID)
		} else {
			o, found, err = w.store.ClaimDeferredBoardOrder(ctx, w.projectID, runID, task)
		}
		if err != nil {
			w.logTUIError("claim a saved owner command", err)
			select {
			case <-time.After(time.Second):
				continue
			case <-ctx.Done():
				return
			}
		}
		if !found {
			return
		}
		if o.Kind == store.OwnerSequenceKind {
			if err := w.applyOwnerSequence(ctx, o); err != nil {
				if !errors.Is(err, context.Canceled) {
					w.logTUIError("apply a saved chat order", err)
				}
				if err := w.store.RequeueDeferredOwnerOrder(context.WithoutCancel(ctx), w.projectID, o.Seq); err != nil {
					w.logTUIError("keep a saved chat order", err)
					return
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
			}
			continue
		}
		if task == "" {
			err = bare.WaitManualSafePoint(ctx, runID)
		} else {
			err = bare.WaitManualTaskReview(ctx, runID, task)
		}
		if err != nil {
			if rerr := w.store.RequeueDeferredOwnerOrder(context.WithoutCancel(ctx), w.projectID, o.Seq); rerr != nil {
				w.logTUIError("keep a saved owner command", rerr)
			}
			return
		}
		if _, _, _, _, err := w.marshalActive(ctx); err != nil && !strings.HasPrefix(err.Error(), "No Marshal run yet") {
			w.logTUIError("apply a saved owner command", err)
			if rerr := w.store.RequeueDeferredOwnerOrder(context.WithoutCancel(ctx), w.projectID, o.Seq); rerr != nil {
				w.logTUIError("keep a saved owner command", rerr)
				return
			}
			if task != "" {
				select {
				case <-time.After(time.Second):
					continue
				case <-ctx.Done():
				}
			}
			return
		}
		if w.applyDeferredOwnerOrder(ctx, o) {
			if task == "" {
				return
			}
			select {
			case <-time.After(time.Second):
			case <-ctx.Done():
				return
			}
		}
	}
}

// applyDeferredOwnerOrder applies one claimed order. It reports false when the
// order is finished, true when it went back to the queue (or MARSHAL is
// stopping), so the drain does not claim it again at once.
func (w *Workspace) applyDeferredOwnerOrder(ctx context.Context, o store.DeferredOwnerOrder) (requeued bool) {
	var apply func(context.Context) (string, error)
	var err error
	src := commandSourceChat
	if isBoardOrder(o) {
		apply, src, err = w.deferredBoardApply(o)
	} else {
		apply, err = w.deferredChatApply(o)
	}
	var text string
	// started is savedWaiting until the application really starts (savedStarted)
	// or its wait to start is withdrawn (savedWithdrawn): one winner, so work
	// that has started is never withdrawn and a withdrawn order never starts.
	var started atomic.Int32
	if err == nil {
		// The order keeps its original surface and authority. The wait for the
		// run's writer replaces the refusal a busy run would answer. Once the
		// application holds the writer it is recorded as started: a stop or a
		// crash before that changed nothing, so the order is simply applied
		// again.
		actx := app.WithDeferredOwnerApply(context.WithValue(ctx, commandSourceKey{}, src))
		if !isBoardOrder(o) {
			actx = app.WithMarshalChatOrder(actx)
		}
		actx = app.WithDeferredOwnerRun(actx, o.RunID)
		actx = context.WithValue(actx, savedOrderStartedKey{}, &started)
		if isBoardOrder(o) {
			actx = app.WithDeferredBoardStart(actx, func() error {
				if started.Load() == savedStarted {
					return nil
				}
				if err := w.store.StartDeferredOwnerOrder(context.WithoutCancel(ctx), w.projectID, o.Seq); err != nil {
					return errors.Join(errBoardOrderJournal, err)
				}
				started.Store(savedStarted)
				w.requestRepaint()
				return nil
			})
		} else {
			actx = app.WithDeferredOwnerStarted(actx, func() {
				if started.CompareAndSwap(savedWaiting, savedStarted) {
					if serr := w.store.StartDeferredOwnerOrder(context.WithoutCancel(ctx), w.projectID, o.Seq); serr != nil {
						w.logTUIError("record a saved Manual chat order", serr)
					}
				}
			})
		}
		text, err = apply(actx)
	}
	if ctx.Err() != nil {
		// MARSHAL is stopping. An order still waiting for the run's writer
		// changed nothing: it goes back to the queue, in its place, and
		// applies by itself at the next start. One whose application had
		// started stays marked running: how far it got is not known, so the
		// next start tells the owner instead of applying it again.
		if started.Load() != savedStarted {
			if rerr := w.store.RequeueDeferredOwnerOrder(context.WithoutCancel(ctx), w.projectID, o.Seq); rerr != nil {
				w.logTUIError("keep a saved Manual chat order", rerr)
			}
		}
		return true
	}
	if errors.Is(err, errBoardOrderJournal) {
		w.logTUIError("start a saved Board command", err)
		if rerr := w.store.RequeueDeferredOwnerOrder(context.WithoutCancel(ctx), w.projectID, o.Seq); rerr != nil {
			w.logTUIError("keep a saved Board command", rerr)
		}
		return true
	}
	var review *app.ManualReviewWait
	if errors.As(err, &review) && started.Load() == savedWaiting {
		if rerr := w.store.RequeueDeferredOwnerOrder(context.WithoutCancel(ctx), w.projectID, o.Seq); rerr != nil {
			w.logTUIError("keep a saved Board command", rerr)
			return true
		}
		// A new review took the task between the safe point and admission.
		// The next iteration waits for that exact review.
		return false
	}
	if errors.Is(err, errSavedOrderNotStarted) && started.Load() == savedWithdrawn {
		// The wait for its start ran out. The order was never applied and never
		// refused: it goes back to the queue, in its place, and the next drain
		// or start-up applies it. What it started waiting for was withdrawn, so
		// it cannot start a second time behind this one.
		if rerr := w.store.RequeueDeferredOwnerOrder(context.WithoutCancel(ctx), w.projectID, o.Seq); rerr != nil {
			w.logTUIError("keep a saved Manual chat order", rerr)
		}
		return true
	}
	state := "applied"
	if err != nil {
		state, text = "refused", manualPlainError(err).Error()
	} else if started.Load() != savedStarted {
		// The stage answered without ever starting (an owner's stop, a hand-in
		// that is already built): nothing was applied, so it is not marked so.
		state, text = "refused", "it ended before it started: "+strings.TrimSpace(manualOwnerWords(text))
	}
	text = RedactContent(strings.TrimSpace(manualOwnerWords(text)), nil)
	for {
		err := w.store.FinishDeferredOwnerOrder(context.WithoutCancel(ctx), w.projectID, o.Seq, state, text)
		if err == nil {
			break
		}
		w.logTUIError("record a saved owner command", err)
		if !isBoardOrder(o) {
			break
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return true
		}
	}
	if isBoardOrder(o) {
		line := boardOrderLabel(o) + " ran after the review of " + o.TaskID + "."
		if state != "applied" {
			line = boardOrderLabel(o) + " could not run after the review of " + o.TaskID + "."
			w.recordBoardCommandFailure(line + " " + text)
		} else {
			w.RecordActivity(line + " " + text)
		}
		w.recordChatEvents(line + " " + text)
		w.requestRepaint()
		return false
	}
	what := "Your saved " + map[string]string{"edit": "change to " + o.TaskID, "return": "send-back of " + o.TaskID, "build": "build of " + o.TaskID, "order": "order"}[o.Kind]
	if state == "applied" {
		w.RecordActivity(what + " was applied after " + app.ManualLongStepWords(o.Command) + " finished: " + text)
		w.tellMarshal(marshalNotePrefix + what + " was applied: " + text + " Tell the owner; start nothing else unless the owner orders it.")
		return false
	}
	w.RecordActivity(what + " was not applied: " + text)
	w.tellMarshal(marshalNotePrefix + what + " was not applied: " + text + " Tell the owner this reason; nothing from it was saved.")
	return false
}

// resumeDeferredOwnerOrders runs at start: an order that was only claimed when
// MARSHAL stopped goes back to the queue, an order whose application had
// started is told to the owner, and what waits is applied now that nothing
// runs.
func (w *Workspace) resumeDeferredOwnerOrders() {
	if !w.ownsDeferredOrders() {
		return
	}
	w.deferredResume.Do(func() { w.startBackground(context.Background(), w.drainAllDeferredOwnerOrders) })
}

func (w *Workspace) drainAllDeferredOwnerOrders(ctx context.Context) {
	w.recoverDeferredOwnerOrdersOnce(ctx)
	runs, err := w.store.DeferredOwnerOrderRuns(ctx, w.projectID)
	if err != nil {
		w.logTUIError("recover saved Manual chat orders", err)
		return
	}
	for _, runID := range runs {
		w.kickDeferredOwnerOrders(runID)
	}
	waiting, err := w.store.WaitingBoardOrders(ctx, w.projectID, "", "")
	if err != nil {
		w.logTUIError("recover saved Board commands", err)
		return
	}
	targets := make(map[[2]string]bool)
	for _, o := range waiting {
		target := [2]string{o.RunID, o.TaskID}
		if !targets[target] {
			targets[target] = true
			w.kickDeferredOrders(o.RunID, o.TaskID)
		}
	}
}

// recoverDeferredOwnerOrdersOnce settles, once per process and before any
// order is claimed, what a stopped process left behind. An order that was only
// claimed changed nothing: it is queued again and applied by itself. Only an
// order whose application had visibly started, and cannot be repeated safely,
// is told to the owner.
func (w *Workspace) recoverDeferredOwnerOrdersOnce(ctx context.Context) {
	w.deferredRecover.Do(func() {
		for ctx.Err() == nil {
			_, interrupted, err := w.store.RecoverDeferredOwnerOrders(ctx, w.projectID)
			for _, o := range interrupted {
				what := "A saved " + strings.TrimPrefix(o.Kind, "board/")
				if o.TaskID != "" {
					what += " for " + o.TaskID
				}
				w.RecordActivity(what + " was being applied when MARSHAL stopped. Check the run, then give it again if it did not apply.")
			}
			if err == nil {
				return
			}
			w.logTUIError("recover saved owner commands", err)
			select {
			case <-time.After(time.Second):
			case <-ctx.Done():
			}
		}
	})
}
