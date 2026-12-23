package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/usage"
)

// The paused card: a stop that needs one choice from the owner.
// It reads the run's own pause (the
// code, action and task the runtime recorded) or the Board's stall check
// (runStall), names the cause in plain words, lists the paused tasks and
// what of their work is kept, and says exactly what y does. The main action runs
// the same commands the inbox's stop entry and the owner's own /marshal
// commands run (boardv2_cards_keys.go).

// Pause causes, the card's Kind.
const (
	pauseSafety        = "safety"
	pauseQuota         = "quota"
	pauseAuth          = "auth"
	pauseCheck         = "provider_check"
	pauseOrphan        = "orphan"
	pauseTimeout       = "timeout"
	pauseLease         = "lease"
	pauseInterrupted   = "interrupted"
	pauseStalled       = "stalled"
	pauseStopped       = "stopped"
	pauseNewPlan       = "new_plan"
	pausePlanCheckFix  = "plan_check_fix"
	pauseFinalCheck    = "final_check"
	pauseHandIn        = "hand_in_not_recorded"
	pauseLaneAdmission = "lane_admission"
	pauseOther         = "other"
)

// v2Pause is the paused card and what its keys act on.
type v2Pause struct {
	runID    string
	noticeID string
	cause    string
	card     vm.Paused
	// enter is the action y runs, through actOnStop; wait is set instead
	// when y waits for the reset (no provider has room to move to).
	enter runStop
	wait  bool
	until time.Time
	// detail is the raw error d shows.
	detail   string
	checkers map[string]string
	// target is the provider paused tasks move to, "" for none.
	target        string
	deliverAnyway bool
	dropTask      string
	draft         *vm.PlanPreview
	tasks         []marshal.Task
}

func finalCheckPauseBinding(runID string, pause *marshal.Pause) string {
	return firstSet(pause.ArchitectureNAReview, pause.NoticeID, runID)
}

// pauseCause names what stopped the run from its pause code and its raw
// detail, in the card's causes.
func pauseCause(pause *marshal.Pause) string {
	if pause == nil {
		return pauseOther
	}
	if pause.SafetyDecision() {
		return pauseSafety
	}
	text := strings.ToLower(pause.Detail + " " + pause.Reason)
	switch {
	case pause.Code == marshal.CodePlanCheckFix:
		return pausePlanCheckFix
	case pause.Code == marshal.CodeHandInNotRecorded:
		return pauseHandIn
	case pause.Code == marshal.CodeLaneAdmission:
		if strings.Contains(text, "orphan task lane") || strings.Contains(text, "earlier attempt was interrupted") {
			return pauseOrphan
		}
		return pauseLaneAdmission
	case pause.Code == marshal.CodeVerificationFailed,
		pause.Code == marshal.CodeVerificationStopped && (pause.ResumeState == marshal.Verifying || strings.HasPrefix(pause.Reason, marshal.VerificationChangePrefix)):
		return pauseFinalCheck
	case pause.Kind == "quota" || pause.Code == marshal.CodeProviderQuota || pause.Code == marshal.CodeProviderLimit:
		return pauseQuota
	case pause.Code == marshal.CodeProviderCheck:
		// The automatic first-use check of a provider failed: only the task
		// that needs it waits (a failed check can also read "not signed in").
		return pauseCheck
	case pause.Code == marshal.CodeWorkerAuth || strings.Contains(text, "not signed in"):
		return pauseAuth
	case pause.Code == marshal.CodeGovernedRework || pause.Code == marshal.CodeReworkLimit:
		// A stop after returns names the task and what returned it (a file,
		// a part): those words are not a cause to guess from.
		return pauseOther
	case strings.Contains(text, "orphan task lane") || strings.Contains(text, "earlier attempt was interrupted"):
		return pauseOrphan
	case strings.Contains(text, "task time ran out") || strings.Contains(text, "lease expired") || strings.Contains(text, "lease lost") || strings.Contains(text, "lease was lost"):
		return pauseLease
	case strings.Contains(text, "timed out") || strings.Contains(text, "timeout") || strings.Contains(text, "deadline exceeded"):
		return pauseTimeout
	case pause.Code == marshal.CodeInterruptedOperation || pause.Code == marshal.CodeOperationRecovery || pause.Code == marshal.CodeInterruptedWorktree || pause.Code == marshal.CodeFailoverInterrupted:
		return pauseInterrupted
	}
	return pauseOther
}

// pauseTitles is each cause's title after "Paused · "; a quota title names
// the provider and its window instead.
var pauseTitles = map[string]string{
	pauseSafety:        "safety limit",
	pauseAuth:          "not signed in",
	pauseCheck:         "provider could not be checked",
	pauseOrphan:        "interrupted lane",
	pauseTimeout:       "operation timed out",
	pauseLease:         "task lease lost",
	pauseInterrupted:   "operation interrupted",
	pauseStalled:       "run stalled",
	pauseStopped:       "run stopped",
	pauseNewPlan:       "needs a new plan",
	pausePlanCheckFix:  "plan check fix",
	pauseFinalCheck:    "final check needs attention",
	pauseHandIn:        "work could not be recorded",
	pauseLaneAdmission: "task could not start",
	pauseOther:         "needs your choice",
}

// v2PauseNow is the stop waiting for the owner's one choice now, or false.
func (w *Workspace) v2PauseNow(now time.Time) (v2Pause, bool) {
	p := w.workFlowPanel(w.GetUIState())
	return w.v2PauseFrom(now, p, w.stopVisual(p))
}

func amendedPlanAwaitsResume(p *MarshalPanel) bool {
	return p != nil && p.run.State == marshal.Drafting && p.run.Pause != nil &&
		p.run.Pause.Code == marshal.CodePlanCheckFix && p.amendedPlan.PlanID != ""
}

func (w *Workspace) v2PauseFrom(now time.Time, p *MarshalPanel, v boardVisual) (v2Pause, bool) {
	if p == nil {
		return v2Pause{}, false
	}
	run := p.run
	if amendedPlanAwaitsResume(p) || reworkDraft(run) {
		// A paused run still needs an answer while its amendment is being reviewed.
		v.board.Run.State = marshal.AwaitingUser
	}
	stop, ok := v.stopNotice()
	if !ok {
		return v2Pause{}, false
	}
	z := v2Pause{runID: p.RunID, dropTask: run.ReworkDropTask()}
	z.enter = stop
	switch {
	case v.board.Run.State == marshal.AwaitingUser:
		z.cause = pauseCause(run.Pause)
		if run.Pause != nil {
			z.noticeID = run.Pause.NoticeID
			// Only a recorded technical cause is a raw error: the reason is
			// the card's own cause line, and d repeating it showed nothing.
			z.detail = strings.TrimSpace(run.Pause.Detail)
			z.until = run.Pause.Until
		}
		for _, t := range run.Tasks {
			if t.State == marshal.Escalated || run.Pause != nil && run.Pause.Code == marshal.CodeWallTime && t.State == marshal.Dispatched {
				z.tasks = append(z.tasks, t)
			}
		}
		if len(z.tasks) == 0 && run.Pause != nil && run.Pause.TaskID != "" {
			if t, ok := runTask(run, run.Pause.TaskID); ok {
				z.tasks = append(z.tasks, t)
			}
		}
	case p.Board.Run.UserPaused:
		z.cause = pauseStopped
	case p.Stopped:
		z.cause = pauseStopped
		z.detail = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(p.Note), "stopped: "))
		if z.detail == "" || z.detail == "The run stopped unexpectedly." {
			// Execute's summary may be generic; Activity retains the run-scoped
			// technical cause sent to the Marshal. Never use another run's error.
			for _, n := range w.noteList() {
				message, scope, ok := strings.Cut(n.Text, "\nRun: ")
				if !ok || firstLine(scope) != p.RunID {
					continue
				}
				if _, cause, ok := strings.Cut(message, "Marshal run stopped: "); ok {
					z.detail = strings.TrimSpace(cause)
					break
				}
			}
		}
	default:
		z.cause = pauseStalled
		for _, c := range stop.commands {
			if id, ok := strings.CutPrefix(c, "/marshal retry "); ok {
				id, _, _ = strings.Cut(id, " ")
				if t, ok := runTask(run, id); ok {
					z.tasks = append(z.tasks, t)
				}
			}
		}
		z.detail = stop.reason
	}
	if z.detail == stop.reason || z.detail == firstLine(stop.reason) {
		// The cause line is already on the card: no separate raw error.
		z.detail = ""
	}
	if p.amendedPlan.PlanID != "" {
		z.enter.amendment = p.amendedPlan
		z.enter.action = marshal.PauseUsePlan
		z.enter.commands = pauseCommands(marshal.PauseUsePlan, "")
		z.enter.verb = "Resume with amended plan"
	}
	if z.cause != pausePlanCheckFix && (stop.action == marshal.PauseUsePlan || z.enter.amendment.PlanID != "") {
		z.cause = pauseNewPlan
	}
	c := vm.Paused{Kind: z.cause, Title: "Paused · " + pauseTitles[z.cause], Cause: stop.reason, Binding: p.RunID + "/" + z.noticeID}
	qs, _ := w.usageQuotas()
	switch z.cause {
	case pauseSafety:
		c.Binding = run.Pause.NoticeID
		c.Cause = run.Pause.DisplayReason()
		z.enter.verb = "continue"
		if run.Pause.Action == marshal.PauseRetryTask {
			z.enter.commands = []string{"/marshal retry " + run.Pause.TaskID + " fresh-session", "continue"}
		}
		switch run.Pause.Code {
		case marshal.CodeWallTime, marshal.CodeBudget:
			// Saved by an older version; those limits no longer exist.
			c.Will = "continue this run."
		case marshal.CodeRetriesUsed, marshal.CodeEscalated:
			c.Will = "allow one fresh attempt for " + cleanBoard(run.Pause.TaskID) + "."
		case marshal.CodeVerificationTimeout:
			c.Will = "rerun verification with the current timeout in Settings."
		case marshal.CodeSafetyProviderLimit:
			c.Will = "retry once a provider has capacity."
		}
	case pauseFinalCheck:
		c.Binding = finalCheckPauseBinding(p.RunID, run.Pause)
		c.Cause = cleanBoard(app.RedactApprovalText(run.Pause.DisplayReason()))
		if strings.HasPrefix(run.Pause.Reason, marshal.VerificationChangePrefix) {
			c.Will = "rerun the final check on the approved plan."
		}
		if z.enter.action == marshal.PauseResume {
			z.enter.verb = "rerun the final check"
			if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
				z.enter.commands = []string{"/marshal check"}
			}
		}
		if run.Pause.UnidentifiedChecker != "" && z.enter.action == marshal.PauseResume {
			z.enter.verb = "Run again after fixing the checker"
			c.Will = "Choose a different checker for this run, or fix the missing information before trying again."
			z.checkers = map[string]string{}
			if w.runtime != nil {
				for _, provider := range w.runtime.Marshal().ReadyCheckers(w.workers.context(), run) {
					key := map[string]string{"claude": "1", "codex": "2", "opencode": "3", "agy": "4"}[provider]
					if key != "" {
						z.checkers[key] = provider
						c.Actions = append(c.Actions, vm.Key{Key: key, Label: "Check with " + app.ProviderDisplayName(provider)})
					}
				}
			}
			if len(z.checkers) == 0 {
				c.Will = "No other checker is ready. Enable and check another engine in Settings, or fix the current checker first."
			}
		}
		if run.CanFixFinalCheck() {
			c.Will = "In chat, say “" + marshal.FinalFixOrder + "” to add a Final check fix task. Press y to check the same result again."
		}
		if run.FinalCheckRefused() && !run.CanFixFinalCheck() && run.Settings.EffectiveWorkMode() == marshal.WorkModeAuto {
			z.deliverAnyway = true
			z.enter.verb = "Deliver anyway"
			c.Will = "Rerun integrated checks and ask you to confirm delivery despite the refusal."
		}
		if run.FinalCheckOverride() != nil {
			c.Will = strings.TrimSpace(c.Will + " " + marshal.FinalCheckDeliverNext)
		}
		if strings.HasPrefix(p.Note, resumeFailedPrefix) && !strings.Contains(p.Note, c.Cause) {
			c.Cause += " " + firstLine(p.Note)
		}
	case pauseLaneAdmission:
		if stop.action == marshal.PauseRetryTask && run.Pause.TaskID != "" {
			z.enter.commands = []string{"/marshal retry " + run.Pause.TaskID + " fresh-session", "continue"}
			z.enter.verb = "retry " + cleanBoard(run.Pause.TaskID) + " in a fresh session"
		}
		if z.detail != "" {
			c.Cause += "\n" + z.detail
		}
	case pauseHandIn:
		if stop.action == marshal.PauseRetryTask && run.Pause.TaskID != "" && run.StandaloneManual() {
			// Retrying the kept checkout moves it to review and clears this
			// pause. Keep the retry result as the answer to the card.
			z.enter.commands = []string{"/marshal retry " + run.Pause.TaskID}
			c.Will = "retry recording the kept work for " + cleanBoard(run.Pause.TaskID) + "."
			z.enter.next = c.Will
		}
	case pauseQuota:
		w.quotaPause(&z, &c, qs, now)
	case pauseAuth:
		provider := pausedProvider(z.tasks)
		if provider != "" {
			c.Title = "Paused · " + provider + " not signed in"
			c.Cause = provider + " is not signed in for workers. To sign in, " + app.WorkerSigninInstruction(provider) + "."
		}
		z.enter = w.retryFresh(z, "retry "+taskList(z.tasks)+" in a fresh session, keeping its branch and commits, and resume the run")
	case pauseCheck:
		// Only the tasks that need the provider wait; y retries them
		// and the provider is checked again first. The cause stops before the
		// error's own "then retry the task": the card says what y does.
		if i := strings.Index(c.Cause, ", then retry the task."); i > 0 {
			c.Cause = c.Cause[:i] + "."
		}
		z.enter = w.retryFresh(z, "retry "+taskList(z.tasks)+" (its provider is checked again first) and resume the run")
	case pauseOrphan, pauseTimeout, pauseLease:
		if len(z.tasks) > 0 {
			z.enter = w.retryFresh(z, "start "+taskList(z.tasks)+" again in a fresh session, keeping its branch and commits, and resume the run")
		}
	case pausePlanCheckFix:
		c.Cause = run.Pause.DisplayReason()
		c.Will = "Send the review finding and the check-only amendment instructions to the planner."
		if amendment := z.enter.amendment; amendment.PlanID != "" {
			c.AmendedPlanReady = true
			c.Binding += fmt.Sprintf("/%s/%d", amendment.PlanID, amendment.PlanVersion)
			c.Will = "Resume with the approved check and re-check the kept hand-in."
		} else {
			z.enter.verb = "Tell the planner about this check"
		}
	case pauseNewPlan:
		if amendment := z.enter.amendment; amendment.PlanID != "" {
			c.Title = "Paused · amended plan ready"
			c.Will = "Resume this run with the approved amendment. Merged work stays on the integration branch."
			c.AmendedPlanReady = true
			c.Binding += fmt.Sprintf("/%s/%d", amendment.PlanID, amendment.PlanVersion)
			break
		}
		c.Will = "Open chat to request a plan change. Approve the amended plan to resume."
		if next := strings.TrimSpace(stop.next); next != "" && !strings.HasPrefix(next, "Press y and confirm with Enter") {
			// The run's own words, wrapped to the card's left column.
			c.Will += "\n" + strings.Join(wrapWords("The run asks: "+cleanBoard(next), 68), "\n")
		}
	}
	if z.recoverable() {
		z.enter.verb = "Continue"
	}
	if stop.cutOff {
		c.Will = "Restart the interrupted build and continue the run from there."
	} else if z.cause == pauseInterrupted && z.enter.action != marshal.PauseRetryTask {
		c.Will = "Resume the interrupted run from the last saved step."
	} else if stop.retryDelivery {
		c.Will = stop.next
	} else if c.Will == "" {
		c.Will = willText(z.enter)
	}
	if run.Pause != nil && strings.HasPrefix(run.Pause.Reason, app.NoStrongModel) {
		c.Cause = run.Pause.Reason // whole, not its first line; the raw text is behind d
	}
	for _, t := range z.tasks {
		c.Tasks = append(c.Tasks, w.pausedTask(p, t))
	}
	c.Actions = append(c.Actions, vm.Key{Key: "y", Label: pauseLabel(z)})
	primary := len(c.Actions) - 1 // other checkers come before it
	if run.Settings.EffectiveWorkMode() == marshal.WorkModeAuto && ((z.cause == pauseStopped && p.Stopped && run.State == marshal.Verifying) || z.cause == pauseFinalCheck) {
		if stop.retryDelivery || strings.HasPrefix(p.Note, knownCloseStopPrefix) {
			c.Actions[primary].Label = retryDeliveryLabel
			c.Will = "Choose Retry delivery to put the checked work on your branch."
			if stop.next != "" && !strings.HasPrefix(stop.next, "Press y") {
				c.Will = stop.next + " " + c.Will
			}
		}
		c.Will += " Keep branch closes the run without delivery so you can merge the integration branch by hand."
		c.Actions = append(c.Actions, vm.Key{Key: "b", Label: "Keep branch and close run"})
	}
	if z.cause != pauseSafety && !z.until.IsZero() {
		c.Actions = append(c.Actions, vm.Key{Key: "w", Label: "wait until " + resetClock(z.until, now)})
	}
	if z.cause != pauseSafety && z.detail != "" {
		c.Actions = append(c.Actions, vm.Key{Key: "d", Label: "raw error"})
	}
	if z.cause == pauseFinalCheck && run.Pause.ArchitectureNAReview != "" {
		if run.Pause.ArchitectureNAAccepted {
			c.Will += "\n" + architectureNAAccepted
		} else {
			c.Actions = append(c.Actions, vm.Key{Key: "n", Label: "accept the N/A assessments (delivery stays paused)"})
		}
	}
	if z.dropTask != "" {
		if run.Settings.EffectiveWorkMode() == marshal.WorkModeAuto {
			w.reworkCard(p, &z, &c)
		} else {
			if !c.AmendedPlanReady {
				c.Title = "Paused · rework limit"
			}
			c.Actions = append(c.Actions, vm.Key{Key: "k", Label: "Drop task " + cleanBoard(z.dropTask) + " and revise the plan"})
		}
	}
	c.Actions = append(c.Actions, vm.Key{Key: "x", Label: "Stop"})
	z.card = c
	z.enter.runID = z.runID
	z.enter.binding = pausedRevision(z)
	z.card.Revision = z.enter.binding
	return z, true
}

// quotaPause fills a limit pause: which provider and window ran out, when it
// resets, and where the paused tasks can go now. With a provider that has
// room, y moves them there (/marshal reassign, then continue): a
// new provider starts a fresh session on the kept branch. With none, y
// waits for the reset and resumes, as the quota card's r does.
func (w *Workspace) quotaPause(z *v2Pause, c *vm.Paused, qs []usage.Quota, now time.Time) {
	limited := map[string]bool{}
	for _, t := range z.tasks {
		if p := providerOf(t.Worker); p != "" {
			limited[p] = true
		}
	}
	// Only the accounts dispatch runs with: an extra Codex home is shown,
	// never paused on or routed to.
	qs = usage.DispatchQuotas(qs)
	provider := pausedProvider(z.tasks)
	window := ""
	for _, q := range qs {
		if q.Provider != provider {
			continue
		}
		if win, ok := q.BindingAt(now); ok {
			window = windowName(win.Label)
			if z.until.IsZero() && !win.ResetPassed(now) {
				z.until = win.ResetsAt
			}
		}
	}
	title := strings.TrimSpace(provider + " " + window + " limit")
	if provider == "" {
		title = "provider limit"
	}
	c.Title = "Paused · " + title
	if !z.until.IsZero() {
		c.Resets = resetClock(z.until, now)
	}
	who := w.pausedLanes(z.tasks)
	if who != "" {
		c.Cause = who + " hit the " + title + ". " + plural(len(z.tasks), "Its", "Their") + " work is kept."
	}
	bestLeft := 0
	for _, p := range providerLeftOrder {
		if limited[p] {
			continue
		}
		if left := w.leftOf(qs, p, now); app.HasDispatchRoom(p, left) && left > bestLeft {
			z.target, bestLeft = p, left
		}
	}
	if z.target != "" && len(z.tasks) > 0 {
		var commands []string
		for _, t := range z.tasks {
			commands = append(commands, "/marshal reassign "+t.PlanTaskID+" "+z.target)
		}
		commands = append(commands, "continue")
		z.enter = runStop{reason: z.enter.reason, commands: commands, verb: "move to " + z.target, action: marshal.PauseResume}
		c.Will = "move " + taskList(z.tasks) + " to " + z.target + " in fresh sessions, keep commits, and resume the run."
		return
	}
	z.wait = true
	z.enter = runStop{reason: z.enter.reason, verb: "wait and resume"}
	if z.until.IsZero() {
		c.Will = "resume the run as soon as a provider has limit left; the work stays saved."
	} else {
		c.Will = "resume the run at " + resetClock(z.until, now) + " or as soon as a provider has limit left; the work stays saved."
	}
}

// leftOf is provider's percent left in qs at now, 0 when unknown.
func (w *Workspace) leftOf(qs []usage.Quota, provider string, now time.Time) int {
	for _, q := range qs {
		if q.Provider == provider {
			if win, ok := q.BindingAt(now); ok {
				return usageLeft(win)
			}
		}
	}
	return 0
}

// retryFresh is the action for a stop whose tasks lost their session: each task
// starts again in a fresh session (/marshal retry <task> fresh-session) on
// its kept branch, then the run resumes.
func (w *Workspace) retryFresh(z v2Pause, will string) runStop {
	if len(z.tasks) == 0 {
		return z.enter
	}
	var commands []string
	for _, t := range z.tasks {
		commands = append(commands, "/marshal retry "+t.PlanTaskID+" fresh-session")
	}
	commands = append(commands, "continue")
	return runStop{reason: z.enter.reason, next: will, commands: commands, verb: "retry " + taskList(z.tasks), action: marshal.PauseRetryTask}
}

// willText is what the recovery action does, in words, from the commands it runs.
func willText(s runStop) string {
	if s.next != "" && !strings.HasPrefix(s.next, "Press y and confirm with Enter") {
		return strings.TrimSuffix(s.next, ".") + "."
	}
	var parts []string
	for _, c := range s.commands {
		f := strings.Fields(c)
		switch {
		case len(f) >= 3 && f[1] == "retry":
			what := "retry " + cleanBoard(f[2])
			if len(f) > 3 {
				what += " in a fresh session"
			}
			parts = append(parts, what)
		case len(f) >= 4 && f[1] == "reassign":
			parts = append(parts, "move "+cleanBoard(f[2])+" to "+f[3])
		case c == "continue" || len(f) >= 2 && f[1] == "resume":
			parts = append(parts, "resume the run")
		case len(f) >= 2 && f[1] == "close":
			parts = append(parts, "close the run again")
		default:
			parts = append(parts, "run "+c)
		}
	}
	if len(parts) == 0 {
		return s.verb + "."
	}
	return strings.Join(parts, ", then ") + "."
}

func (z v2Pause) recoverable() bool {
	return z.enter.cutOff || z.cause == pauseInterrupted || z.cause == pauseOrphan
}

func (z v2Pause) canKeepBranch() bool {
	return slices.ContainsFunc(z.card.Actions, func(k vm.Key) bool { return k.Key == "b" })
}

// pauseLabel is the paused card's main action label.
func pauseLabel(z v2Pause) string {
	switch {
	case z.wait:
		return "wait and resume"
	case z.target != "":
		return "move to " + z.target
	}
	return z.enter.verb
}

// pausedTask is one paused task's row: its title, how far it got and what
// of its work is kept.
func (w *Workspace) pausedTask(p *MarshalPanel, t marshal.Task) vm.PausedTask {
	title := cleanBoard(t.PlanTaskID)
	if t.Title != "" {
		title += " " + firstLine(t.Title)
	}
	row := vm.PausedTask{Title: title, Progress: taskProgress(p, t)}
	if p.run.Pause != nil && p.run.Pause.Code == marshal.CodePlanCheckFix && t.State == marshal.HandedIn {
		row.Progress, row.Kept = "handed in", "submitted commit"
		return row
	}
	if p.run.Pause != nil && p.run.Pause.Code == marshal.CodeWallTime && t.State == marshal.Dispatched {
		row.Progress = "hand-in pending"
	}
	tip := t.FailedAttemptCommit
	if tip == "" {
		tip = t.ResultCommit
	}
	if tip == "" {
		tip = t.Branch
	}
	switch {
	case t.Branch == "" && tip == "":
		row.Kept = "nothing yet"
	case t.BaseCommit != "" && tip != "":
		if n, ok := w.cachedCommits(t.BaseCommit, tip); ok {
			if n == 0 {
				row.Kept = "branch, no commits"
			} else {
				row.Kept = "branch + " + count(n, "commit", "commits")
			}
			break
		}
		row.Kept = "branch"
	default:
		row.Kept = "branch"
	}
	return row
}

// taskProgress is how far a paused task got: its lane's last action when
// the Board saw one, else what its commits say.
func taskProgress(p *MarshalPanel, t marshal.Task) string {
	for _, l := range p.Board.Lanes {
		if l.TaskID == t.PlanTaskID && strings.TrimSpace(l.Last) != "" {
			return firstLine(l.Last)
		}
	}
	switch {
	case t.ResultCommit != "":
		return "handed in"
	case t.FailedAttemptCommit != "":
		return "edits committed"
	case t.State == marshal.Returned:
		return "returned"
	}
	return "stopped mid-task"
}

// runTask is the run's task id.
func runTask(run marshal.Run, id string) (marshal.Task, bool) {
	for _, t := range run.Tasks {
		if t.PlanTaskID == id {
			return t, true
		}
	}
	return marshal.Task{}, false
}

// pausedProvider is the provider the paused tasks ran on, "" when they ran
// on several or none.
func pausedProvider(tasks []marshal.Task) string {
	provider := ""
	for _, t := range tasks {
		p := providerOf(t.Worker)
		if p == "" {
			p = t.Worker
		}
		if provider != "" && p != provider {
			return ""
		}
		provider = p
	}
	return provider
}

// pausedLanes names who stopped: the lanes the Board saw run the tasks
// ("agy-2 and agy-4"), else the tasks themselves.
func (w *Workspace) pausedLanes(tasks []marshal.Task) string {
	p := w.marshalPanel()
	var names []string
	for _, t := range tasks {
		name := ""
		if p != nil {
			for _, l := range p.Board.Lanes {
				if l.TaskID == t.PlanTaskID && l.Worker != "" {
					name = l.Worker
				}
			}
		}
		if name == "" {
			name = cleanBoard(t.PlanTaskID)
		}
		names = append(names, name)
	}
	return andList(names)
}

// taskList is "T06", "T06 and T09", "T01, T02 and T03".
func taskList(tasks []marshal.Task) string {
	var ids []string
	for _, t := range tasks {
		ids = append(ids, cleanBoard(t.PlanTaskID))
	}
	return andList(ids)
}

func andList(s []string) string {
	switch len(s) {
	case 0:
		return ""
	case 1:
		return s[0]
	}
	return strings.Join(s[:len(s)-1], ", ") + " and " + s[len(s)-1]
}
