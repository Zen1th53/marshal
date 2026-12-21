//go:build !governed

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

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
		if payload.Stage == "review" && payload.Provider != "" {
			apply = func(ctx context.Context) (string, error) {
				return run(app.WithManualReviewProvider(ctx, payload.Provider))
			}
		}
	}
	return apply, nil
}

// deferrableChatOrder says whether the request is one MARSHAL saves while a
// Manual step runs, and for what. Only a note, a rebuild or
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
// already saved, when a step runs on its run or earlier saved orders wait.
// runID and busyStep carry a step seen during admission if it raced the
// initial read. In that case use the run admission already selected.
func (w *Workspace) saveDeferredOwnerOrder(ctx context.Context, p manualChatProposal, raw []byte, runID, busyStep string) (string, bool) {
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
	if runID == "" {
		if kind == "order" {
			// A new task waits on the open run of the goal it joins.
			var err error
			if runID, err = w.runtime.ManualGoalRunID(ctx, bare); err != nil {
				return "", false
			}
		} else {
			runID = w.ownerOrderRun(ctx, task)
		}
	}
	if runID == "" {
		return "", false
	}
	step := busyStep
	if step == "" {
		step = bare.RunLongStep(runID)
		if step == "review" && p.Action == "stage" && deferrableBoardStage(p.Stage) && !app.IsMarshalChatOrder(ctx) {
			return "", false
		}
	}
	waits := ""
	if step != "" {
		waits = app.ManualLongStepWords(step)
	} else if pending, err := w.store.PendingDeferredOwnerOrders(ctx, w.projectID, runID); err != nil || pending == 0 {
		return "", false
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
func (w *Workspace) saveTypedOwnerEdit(ctx context.Context, task string, edit app.ManualTaskEdit, busyStep string) (string, bool) {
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
	return w.savedReplyFor(ctx, p, raw, busyStep)
}

// saveTypedOwnerBuild preserves the typed or Web rebuild's options on replay.
func (w *Workspace) saveTypedOwnerBuild(ctx context.Context, task, stage string, busyStep string) (string, bool) {
	value := "again"
	if stage == "build.from-scratch" {
		stage, value = "build", "from scratch"
	}
	p := manualChatProposal{Action: "stage", Stage: stage, TaskID: task, Value: value}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", false
	}
	return w.savedReplyFor(ctx, p, raw, busyStep)
}

// savedReplyFor saves the request and words the reply for who asked: the note
// for the Marshal alone stays only when the Marshal's own order was saved.
func (w *Workspace) savedReplyFor(ctx context.Context, p manualChatProposal, raw []byte, busyStep string) (string, bool) {
	runID, _, qualified := strings.Cut(p.TaskID, "/")
	if !qualified {
		runID = ""
	}
	reply, ok := w.saveDeferredOwnerOrder(ctx, p, raw, runID, busyStep)
	if !ok {
		return "", false
	}
	if !app.IsMarshalChatOrder(ctx) {
		reply = strings.TrimSpace(manualOwnerWords(reply))
	}
	w.recordActivityFrom(ctx, manualOwnerWords(reply))
	return reply, true
}

func (w *Workspace) deferredChatApply(o store.DeferredOwnerOrder) (func(context.Context) (string, error), error) {
	var payload manualChatProposal
	if err := proposalmcp.DecodeStrict([]byte(o.Payload), &payload); err != nil {
		return nil, err
	}
	bindDeferredOrderRun(&payload, o.RunID)
	return w.manualChatApply(payload)
}
