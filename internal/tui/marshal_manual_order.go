package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// manualOrderStage is the Marshal's chat order. It answers once the build's
// worker has started, or with the reason it did not; the build's outcome
// goes to the Activity and the Board.
const manualOrderStage = "order"

// manualChatStagePrefix marks a Manual stage the owner asked for in the
// Marshal chat. Such a stage stands alone (see runManualPlanning).
const manualChatStagePrefix = "chat:"

// manualOrderCommand serves the Marshal's chat order. It needs the owner's
// local authority, like every Manual stage.
func (w *Workspace) manualOrderCommand(ctx context.Context, order app.ManualOrder) (string, error) {
	if err := order.Validate(); err != nil {
		return "", err
	}
	raw, err := json.Marshal(order)
	if err != nil {
		return "", err
	}
	return w.manualPlanningCommand(ctx, manualOrderStage, string(raw), nil)
}

// runManualOrder adds the order's task to a run of the active goal (or a new
// goal), records the owner's approval of that one task and starts its build.
// A follow-up order joins the open run after its current stage settles.
func (w *Workspace) runManualOrder(ctx context.Context, text, sessionID, goalID string, hosted *control.ManualPlanningResult) (string, error) {
	var order app.ManualOrder
	if err := json.Unmarshal([]byte(text), &order); err != nil {
		return "", model.ErrInvalid
	}
	if goalID == "" {
		goalID = "GOAL-" + uuid.NewString()
	}
	activeID := ""
	if _, _, id, _, err := w.marshalActive(ctx); err == nil {
		activeID = id
	}
	if bound := app.DeferredOwnerRun(ctx); bound != "" && app.DeferredOwnerApply(ctx) {
		// A saved order is applied to the run it was given for, whatever run
		// is active now.
		activeID = bound
	}
	m := w.marshalSession()
	var runCtx context.Context
	var finish func()
	var cancel context.CancelFunc
	if marshal.ManualSafeguardsOptional {
		// The application serializes saves with stages of the goal's run.
		// The default edition needs no project-wide operation reservation.
		var err error
		if runCtx, cancel, err = w.manualOrderContext(ctx); err != nil {
			return "", err
		}
		m.orders.Lock()
		finish = func() { m.orders.Unlock(); cancel() }
	} else {
		var holderID string
		var err error
		runCtx, holderID, cancel, err = w.reserveMarshalOperationAs(ctx, marshal.OperationHolder{RunID: activeID, Kind: "order", Title: "Manual order"})
		if err != nil {
			return "", err
		}
		finish = func() { m.finishHolder(holderID, cancel, false) }
	}
	result, err := func() (app.ManualOrderResult, error) {
		defer finish()
		stop := context.AfterFunc(ctx, cancel)
		defer stop()
		newRunID := fmt.Sprintf("RUN-%d", time.Now().UTC().UnixNano())
		target := activeID
		if target == "" {
			target = newRunID
		}
		service, provider, _, err := w.marshalService(runCtx, target)
		if err != nil {
			return app.ManualOrderResult{}, err
		}
		envelope := app.CommandEnvelope{ProjectID: w.runtime.ProjectIdentity(), SessionID: sessionID, TargetID: goalID, IdempotencyKey: goalID}
		result, err := w.runtime.ManualOrder(runCtx, service, envelope, activeID, newRunID, order)
		if err != nil {
			return result, err
		}
		if hosted != nil {
			if err := w.executionHost.BindMarshal(result.RunID, service); err != nil {
				return result, err
			}
			hosted.RunID = result.RunID
		}
		m.mu.Lock()
		m.runID, m.service, m.provider, m.amended, m.pending = result.RunID, service, provider, false, nil
		m.approvals = nil
		m.mu.Unlock()
		if run, err := service.Snapshot(context.WithoutCancel(runCtx), result.RunID); err == nil {
			w.marshalPublish(m, result.RunID, newMarshalPanel(result.RunID, provider, run, "owner order "+result.TaskID+" saved"))
		}
		return result, nil
	}()
	if err != nil {
		return "", err
	}
	w.mu.Lock()
	if goal, err := w.runtime.ManualGoal(ctx); err == nil {
		w.state.Goal = goal
	}
	w.mu.Unlock()
	w.requestRepaint()
	where := "a new run"
	if result.FollowUp {
		where = "the current run"
	}
	added := fmt.Sprintf("Order task %s (%s) added to %s", result.TaskID, result.Title, where)
	build := "build"
	if result.SkipChecks {
		// No check was given: none is run, and none is invented.
		build = "build.skip-tests"
	}
	started, err := w.startManualBuild(ctx, result.RunID, result.TaskID, func(bg context.Context) (string, error) {
		bg = app.WithManualBuildQueue(app.WithMarshalChatOrder(bg), result.TaskDigest, nil)
		return w.runManualRunStage(bg, result.RunID, result.Revision, build, result.TaskID)
	}, chatCallWait(ctx, manualBuildStartWait))
	if err != nil {
		// The task is saved, so the order itself is done: answer with
		// success, saying why its build did not start and what starts it.
		// A refusal here would invite the Marshal to order it again under a
		// new submission and add the same task twice.
		return fmt.Sprintf("%s, but its build did not start: %s Do not order it again: once that is fixed, build this task: %s", added, strings.TrimSuffix(strings.TrimSpace(manualPlainError(err).Error()), ".")+".", manualStageCall("build", result.TaskID)), nil
	}
	next := "When the build finishes, review it (" + manualStageCall("review", result.TaskID) + "), then merge it (" + manualStageCall("merge", result.TaskID) + ")."
	if marshal.ManualSafeguardsOptional {
		// Nothing more is required: the owner merges when he wants the work
		// on his branch, reviews first only if he asks, and may give more
		// orders meanwhile.
		next = "When the build finishes, " + app.ManualMergeAction + " (" + manualStageCall("merge", result.TaskID) + "). A review first is optional (" + manualStageCall("review", result.TaskID) + ")."
	}
	if !started {
		if marshal.ManualSafeguardsOptional {
			return added + ". Its build is pending and will start when admitted. Its result appears in the Activity and on the Board. " + next + manualChatOnlyNote + manualCheckFormNote, nil
		}
		return added + "; its build is still starting. Its result appears in the Activity and on the Board. " + next + manualChatOnlyNote + manualCheckFormNote, nil
	}
	return added + " and a worker is building it now. " + next + manualChatOnlyNote + manualCheckFormNote, nil
}

// manualCheckFormNote tells the planner, in every order reply, how a task's
// check is written: Marshal runs it as given, so prose cannot run.
const manualCheckFormNote = " A task's check is one runnable shell command line (run with sh -c in the task's worktree); Marshal runs it when the task is handed in and again at merge. If the owner gave the check as prose, write the command form for it (for example `python3 -B app.py | grep -qx 5`) and keep the owner's own words as the task's goal text. Prefer forms without |, ; and &&, which a worker cannot run (a ; inside a quoted -c string counts too): `python3 -B -m unittest` or `python3 -B -c \"assert __import__('calc').add(2, 3) == 5\"`."

// manualStageCall names one Manual step for the Marshal and the owner: the
// Marshal runs it with marshal_proposal_submit, the owner can also type it
// on the Board.
func manualStageCall(stage, task string) string {
	call := fmt.Sprintf(`{"action":"stage","stage":%s`, manualJSONString(stage))
	cmd := "/marshal " + stage
	if task != "" {
		call += fmt.Sprintf(`,"task_id":%s`, manualJSONString(task))
		cmd += " " + task
	}
	if marshal.ManualSafeguardsOptional {
		// A /marshal line typed in the chat runs as the Board command.
		return call + "}, or the owner types " + cmd + " in this chat or on the Board"
	}
	return call + "}, or the owner types " + cmd + " on the Board"
}

func manualJSONString(s string) string {
	encoded, _ := json.Marshal(s) // Marshaling a string cannot fail.
	return string(encoded)
}

// manualStageCallRE matches manualStageCall's text.
var manualStageCallRE = regexp.MustCompile(`\{"action":"stage","stage":"(?:[^"\\]|\\.)*"(?:,"task_id":"(?:[^"\\]|\\.)*")?\}, or the owner types (/marshal [^ ]+(?: [^ ]+)?)(?: in this chat or)? on the Board`)

// manualChatOnlyNote is the part of a chat stage reply written for the
// Marshal alone; Activity never shows it. For a task the owner ordered in the
// chat, MARSHAL posts one short line itself when it is built, fails or is
// merged (chat_result_line.go).
var manualChatOnlyNote = func() string {
	if marshal.ManualSafeguardsOptional {
		return " MARSHAL posts one short result line by itself when this task is built, fails or is merged (the docked chat shows it as a note, the terminal chat shows it in the MARSHAL CHAT strip above the chat until the owner types, and the Board shows it in Activity; nothing is typed into the chat): do not repeat it. When the owner asks how it went, look it up and tell him the worker's own words."
	}
	return " It will not appear in this chat by itself: tell the owner that, and when he asks how it went, look it up and tell him the worker's own words."
}()

// manualChatNoLineNote is the Marshal-only part of a chat reply for a step
// that posts no result line: the Marshal looks the result up when asked.
const manualChatNoLineNote = " When the owner asks how it ended, look it up with marshal_status and tell him in plain words."

// manualChatDeferNote is the part of the "saved; applies when <command>
// finishes" reply written for the Marshal alone; Activity never shows it.
const manualChatDeferNote = " MARSHAL applies it by itself, in the order given, as soon as that command finishes, and keeps it through a restart: do not send it again and do not retry. A saved order never merges, delivers or accepts anything."

// manualOwnerWords is a chat stage reply as the owner reads it in Activity:
// the note for the Marshal is dropped and the tool call written for it is
// replaced by the command the owner can type.
func manualOwnerWords(text string) string {
	text = strings.ReplaceAll(text, manualChatOnlyNote, "")
	text = strings.ReplaceAll(text, manualChatNoLineNote, "")
	text = strings.ReplaceAll(text, manualChatDeferNote, "")
	text = strings.ReplaceAll(text, manualCheckFormNote, "")
	text = strings.ReplaceAll(text, webOfferNote, "")
	return manualStageCallRE.ReplaceAllString(text, "tell the Marshal, or type $1")
}

// manualOrderContext is the owner context a default-edition order runs in
// without taking the session's reservation: the same authority
// reserveMarshalOperationAs grants, with a cancel of its own. A cancel that
// comes from Marshal closing says so, so the step it cuts off is not recorded
// as a failure of its own.
func (w *Workspace) manualOrderContext(ctx context.Context) (context.Context, context.CancelFunc, error) {
	base := context.WithoutCancel(ctx)
	if !app.IsWaitedStep(ctx) && (w.executionClient == nil || w.executionHost != nil) {
		owner, err := w.marshalOperationOwnerContext(base)
		if err != nil {
			return nil, nil, err
		}
		base = owner
	}
	runCtx, cancel := context.WithCancelCause(base)
	return runCtx, func() {
		if w.workers.stopped() {
			cancel(app.ErrMarshalClosing)
			return
		}
		cancel(nil)
	}, nil
}
