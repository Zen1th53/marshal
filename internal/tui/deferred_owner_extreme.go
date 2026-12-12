//go:build !governed

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/proposalmcp"
	"github.com/Zen1th53/marshal/internal/store"
)

// manualChatProposal is one owner request the Marshal sends from the chat with
// marshal_proposal_submit: an order (a new task), a stage, a send-back or a
// reassignment.
type manualChatProposal struct {
	Action string `json:"action"`
	Stage  string `json:"stage"`
	TaskID string `json:"task_id"`
	Value  string `json:"value"`
	ID     string `json:"id"`
	Reason string `json:"reason"`
	// DependsOn, when present on stage edit, replaces the tasks the task waits for.
	DependsOn *[]string `json:"depends_on"`
	// TargetWorker is the reassign action's provider; its model and
	// effort arrive in the order's fields of the same names.
	TargetWorker string `json:"target_worker"`
	app.ManualOrder
}

// manualChatApply turns the request into what applies it, or says why it
// cannot. It is the one place a chat request is read, so the request applied
// at once and the one saved for later are the same.
func (w *Workspace) manualChatApply(payload manualChatProposal) (func(context.Context) (string, error), error) {
	if payload.Action == "return" {
		payload.Stage, payload.TaskID, payload.Value = "return", payload.ID, payload.Reason
	}
	order := payload.ManualOrder
	apply := func(ctx context.Context) (string, error) {
		return w.manualOrderCommand(app.WithMarshalChatOrder(ctx), order)
	}
	switch {
	case payload.Action == "order":
		if err := order.Validate(); err != nil {
			return nil, err
		}
	case payload.Action == "reassign":
		if payload.Effort != "" && payload.Model == "" {
			return nil, errors.New("reassign with an effort needs the model named too")
		}
		args := append([]string{payload.TaskID}, strings.Fields(marshal.WorkerWords(payload.TargetWorker, payload.Model, payload.Effort))...)
		apply = func(ctx context.Context) (string, error) {
			reply, done, err := w.runManualChatStage(ctx, "reassign", func(bg context.Context) (string, error) {
				return w.marshalReassign(bg, args)
			}, chatCallWait(ctx, manualChatStageWait))
			if err != nil {
				return "", manualPlainError(err)
			}
			if !done {
				return "Reassignment is in progress. The result will appear in Activity and on the Board." + manualChatNoLineNote, nil
			}
			return reply, nil
		}
	case payload.Stage == "edit":
		if payload.TaskID == "" {
			return nil, errors.New(textForSource(commandSourceChat, "stage edit needs task_id. On the Board use /marshal files <task> <file>..., /marshal criteria <task> <c1; c2>, /marshal note <task> <text> or /marshal edit <task> check <command>"))
		}
		edit := app.ManualTaskEdit{Instructions: payload.Instructions, Note: payload.Value, Check: payload.Check, Title: payload.Title}
		for _, f := range payload.Files {
			if name, remove := strings.CutPrefix(f, "-"); remove {
				edit.RemoveFiles = append(edit.RemoveFiles, name)
			} else {
				edit.AddFiles = append(edit.AddFiles, f)
			}
		}
		if payload.Acceptance != nil {
			edit.Criteria = payload.Acceptance
		}
		if payload.DependsOn != nil {
			edit.SetDependsOn, edit.DependsOn = true, append([]string{}, (*payload.DependsOn)...)
		}
		taskID := payload.TaskID
		apply = func(ctx context.Context) (string, error) {
			return w.manualEditTask(app.WithMarshalChatOrder(ctx), taskID, edit)
		}
	default:
		run, err := w.manualChatStage(payload.Stage, payload.TaskID, payload.Value)
		if err != nil {
			return nil, err
		}
		apply = run
	}
	return apply, nil
}

// deferrableChatOrder says whether the request is one MARSHAL saves while a
// review, merge or check runs, and for what. Only a note, a rebuild or
// send-back and a new task are: they change what the next build is told or add
// work. A merge, delivery, acceptance, drop, reassignment, stop or close never
// waits in this queue; a saved order never does any of them.
func deferrableChatOrder(p manualChatProposal) (kind, task string, ok bool) {
	switch p.Action {
	case "order":
		return "order", "", true
	case "return":
		return "return", p.ID, p.ID != ""
	case "stage":
		switch p.Stage {
		case "edit":
			return "edit", p.TaskID, p.TaskID != ""
		case "return":
			return "return", p.TaskID, p.TaskID != ""
		case "build", "build.skip-tests":
			return "build", p.TaskID, p.TaskID != ""
		}
	}
	return "", "", false
}

// bindDeferredOrderRun makes the saved request name its task inside the run it
// was saved for: an unqualified task is read in that run, never in whichever
// run is active when the order is applied. A task already qualified keeps its
// run.
func bindDeferredOrderRun(p *manualChatProposal, runID string) {
	qualify := func(task string) string {
		if runID == "" || task == "" || strings.Contains(task, "/") {
			return task
		}
		return runID + "/" + task
	}
	p.TaskID = qualify(p.TaskID)
	p.ID = qualify(p.ID)
}

// ownerOrderRun is the run the owner's chat request is for.
func (w *Workspace) ownerOrderRun(ctx context.Context, task string) string {
	m := w.marshalSession()
	m.mu.Lock()
	runID := m.runID
	m.mu.Unlock()
	if runID == "" {
		runID, _, _ = w.latestAdmittedMarshalRun(ctx)
	}
	if runID != "" && task != "" {
		runID, _ = w.manualTaskTarget(ctx, runID, task)
	}
	return runID
}

// saveDeferredOwnerOrder saves the request, durably and behind the ones
// already saved, when a review, merge or check runs on its run (or earlier
// saved ones still wait to be applied, so the order given is the order kept).
// busy says the command was seen running by the apply itself. It reports the
// reply and true when the request was saved; the caller then applies nothing.
func (w *Workspace) saveDeferredOwnerOrder(ctx context.Context, p manualChatProposal, raw []byte, busy bool) (string, bool) {
	if app.DeferredOwnerApply(ctx) || w.store == nil || w.projectID == "" || w.runtime == nil || (w.executionClient != nil && w.executionHost == nil) {
		return "", false
	}
	kind, task, ok := deferrableChatOrder(p)
	if !ok {
		return "", false
	}
	bare := w.runtime.Marshal()
	if bare == nil {
		return "", false
	}
	var runID string
	if kind == "order" {
		// A new task joins the open run of the goal, so that is the run whose
		// running command it waits for and the run it is bound to.
		var err error
		if runID, err = w.runtime.ManualGoalRunID(ctx, bare); err != nil {
			return "", false
		}
	} else {
		runID = w.ownerOrderRun(ctx, task)
	}
	if runID == "" {
		return "", false
	}
	step := bare.RunLongStep(runID)
	waits := app.ManualLongStepWords(step)
	if step == "" {
		if !busy {
			pending, err := w.store.PendingDeferredOwnerOrders(ctx, w.projectID, runID)
			if err != nil || pending == 0 {
				return "", false
			}
			waits = ""
		}
	}
	if _, err := w.store.QueueDeferredOwnerOrder(ctx, w.projectID, store.DeferredOwnerOrder{RunID: runID, Kind: kind, TaskID: task, Payload: string(raw), Command: step}); err != nil {
		w.logTUIError("save a Manual chat order for later", err)
		return "", false
	}
	w.kickDeferredOwnerOrders(runID)
	return deferredSavedText(kind, task, waits) + manualChatDeferNote, true
}

// deferredSavedText is the reply of a saved order: "saved; applies when <the
// command> finishes", and what the order then does.
func deferredSavedText(kind, task, waits string) string {
	if _, bare, qualified := strings.Cut(task, "/"); qualified {
		task = bare
	}
	what := map[string]string{
		"edit":   "Your change to " + task,
		"return": "Sending " + task + " back with your note",
		"build":  "The build of " + task,
		"order":  "Your order",
	}[kind]
	text := what + " is saved; applies when " + waits + " finishes."
	if waits == "" {
		text = what + " is saved; applies when the earlier saved orders finish."
	}
	switch kind {
	case "edit":
		text += " The next build of " + task + " gets it."
	case "return":
		text += " Then " + task + " is sent back and built again with your note."
	case "order":
		text += " Then its task is added and built."
	}
	return text
}

// saveTypedOwnerEdit is saveDeferredOwnerOrder for a note, file, criteria or
// check change given as a typed command or sentence (in the chat or on the
// Board) rather than as the Marshal's request: the same saved order.
func (w *Workspace) saveTypedOwnerEdit(ctx context.Context, task string, edit app.ManualTaskEdit, busy bool) (string, bool) {
	p := manualChatProposal{Action: "stage", Stage: "edit", TaskID: task, Value: edit.Note}
	p.Instructions, p.Check, p.Title = edit.Instructions, edit.Check, edit.Title
	p.Files = append(p.Files, edit.AddFiles...)
	for _, f := range edit.RemoveFiles {
		p.Files = append(p.Files, "-"+f)
	}
	if edit.Criteria != nil || len(edit.AddCriteria) > 0 {
		if len(edit.AddCriteria) > 0 {
			// An added criterion is the order's own wording; the saved order
			// replaces the criteria, so it applies only with the whole list.
			return "", false
		}
		p.Acceptance = edit.Criteria
	}
	if edit.SetDependsOn {
		deps := append([]string{}, edit.DependsOn...)
		p.DependsOn = &deps
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", false
	}
	return w.savedReplyFor(ctx, p, raw, busy)
}

// saveTypedOwnerBuild is the same for a build or rebuild typed or said in the
// chat while a review, merge or check runs. A typed or Web build is always the
// owner's own order to build now, so the saved order keeps value "again": the
// replay then rebuilds a task whose hand-in already exists, as the typed
// command does, instead of answering "already built" and ending as applied.
func (w *Workspace) saveTypedOwnerBuild(ctx context.Context, task, stage string, busy bool) (string, bool) {
	p := manualChatProposal{Action: "stage", Stage: stage, TaskID: task, Value: "again"}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", false
	}
	return w.savedReplyFor(ctx, p, raw, busy)
}

// savedReplyFor saves the request and words the reply for who asked: the note
// for the Marshal alone stays only when the Marshal's own order was saved.
func (w *Workspace) savedReplyFor(ctx context.Context, p manualChatProposal, raw []byte, busy bool) (string, bool) {
	reply, ok := w.saveDeferredOwnerOrder(ctx, p, raw, busy)
	if !ok {
		return "", false
	}
	if !app.IsMarshalChatOrder(ctx) {
		reply = strings.TrimSpace(manualOwnerWords(reply))
	}
	w.recordActivityFrom(ctx, manualOwnerWords(reply))
	return reply, true
}

var deferredOwnerRunLocks sync.Map

// kickDeferredOwnerOrders applies, in the background and in order, what was
// saved for the run, as soon as no review, merge or check runs on it. Every
// finishing command kicks it, so an order saved behind one is never waiting
// for a retry.
func (w *Workspace) kickDeferredOwnerOrders(runID string) {
	if w.store == nil || w.projectID == "" || w.runtime == nil || runID == "" {
		return
	}
	w.startBackground(context.Background(), func(ctx context.Context) { w.drainDeferredOwnerOrders(ctx, runID) })
}

func (w *Workspace) drainDeferredOwnerOrders(ctx context.Context, runID string) {
	// Before anything is claimed in this process, what an earlier process left
	// claimed or running is settled, so a claim made here is never mistaken
	// for a leftover.
	w.recoverDeferredOwnerOrdersOnce(ctx)
	v, _ := deferredOwnerRunLocks.LoadOrStore(w.projectID+"\x00"+runID, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	bare := w.runtime.Marshal()
	for bare != nil && ctx.Err() == nil {
		if bare.RunLongStep(runID) != "" {
			// The command that holds the run kicks this again when it ends.
			return
		}
		o, found, err := w.store.ClaimDeferredOwnerOrder(ctx, w.projectID, runID)
		if err != nil {
			w.logTUIError("apply a saved Manual chat order", err)
			return
		}
		if !found {
			return
		}
		if _, _, _, _, err := w.marshalActive(ctx); err != nil && !strings.HasPrefix(err.Error(), "No Marshal run yet") {
			// The Marshal's session cannot be read just now (start-up, a busy
			// store): the order changed nothing, so it waits in its place for
			// the next drain instead of being refused.
			w.logTUIError("apply a saved Manual chat order", err)
			if rerr := w.store.RequeueDeferredOwnerOrder(context.WithoutCancel(ctx), w.projectID, o.Seq); rerr != nil {
				w.logTUIError("keep a saved Manual chat order", rerr)
			}
			return
		}
		if w.applyDeferredOwnerOrder(ctx, o) {
			// Back in the queue: the next drain or start-up applies it.
			return
		}
	}
}

// applyDeferredOwnerOrder applies one claimed order. It reports false when the
// order is finished, true when it went back to the queue (or MARSHAL is
// stopping), so the drain does not claim it again at once.
func (w *Workspace) applyDeferredOwnerOrder(ctx context.Context, o store.DeferredOwnerOrder) (requeued bool) {
	var payload manualChatProposal
	var apply func(context.Context) (string, error)
	err := proposalmcp.DecodeStrict([]byte(o.Payload), &payload)
	if err == nil {
		// The order is applied to the run it was saved for, whatever run is
		// active now.
		bindDeferredOrderRun(&payload, o.RunID)
		apply, err = w.manualChatApply(payload)
	}
	var text string
	// started is savedWaiting until the application really starts (savedStarted)
	// or its wait to start is withdrawn (savedWithdrawn): one winner, so work
	// that has started is never withdrawn and a withdrawn order never starts.
	var started atomic.Int32
	if err == nil {
		// The order keeps the chat origin it was given with; the wait for the
		// run's writer replaces the refusal a busy run would answer. Once the
		// application holds the writer it is recorded as started: a stop or a
		// crash before that changed nothing, so the order is simply applied
		// again.
		actx := app.WithDeferredOwnerApply(app.WithMarshalChatOrder(context.WithValue(ctx, commandSourceKey{}, commandSourceChat)))
		actx = app.WithDeferredOwnerRun(actx, o.RunID)
		actx = context.WithValue(actx, savedOrderStartedKey{}, &started)
		actx = app.WithDeferredOwnerStarted(actx, func() {
			if started.CompareAndSwap(savedWaiting, savedStarted) {
				if serr := w.store.StartDeferredOwnerOrder(context.WithoutCancel(ctx), w.projectID, o.Seq); serr != nil {
					w.logTUIError("record a saved Manual chat order", serr)
				}
			}
		})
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
	if ferr := w.store.FinishDeferredOwnerOrder(context.WithoutCancel(ctx), w.projectID, o.Seq, state, text); ferr != nil {
		w.logTUIError("record a saved Manual chat order", ferr)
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
	if w.store == nil || w.projectID == "" || w.runtime == nil {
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
		w.drainDeferredOwnerOrders(ctx, runID)
	}
}

// recoverDeferredOwnerOrdersOnce settles, once per process and before any
// order is claimed, what a stopped process left behind. An order that was only
// claimed changed nothing: it is queued again and applied by itself. Only an
// order whose application had visibly started, and cannot be repeated safely,
// is told to the owner.
func (w *Workspace) recoverDeferredOwnerOrdersOnce(ctx context.Context) {
	w.deferredRecover.Do(func() {
		_, interrupted, err := w.store.RecoverDeferredOwnerOrders(context.WithoutCancel(ctx), w.projectID)
		if err != nil {
			w.logTUIError("recover saved Manual chat orders", err)
		}
		for _, o := range interrupted {
			what := "A saved " + o.Kind
			if o.TaskID != "" {
				what += " for " + o.TaskID
			}
			w.RecordActivity(what + " was being applied when MARSHAL stopped. Check the run, then give it again if it did not apply.")
		}
	})
}
