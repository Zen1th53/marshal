package tui

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/tui/board/model"
)

type amendedPlanKey struct{}

const retryDeliveryLabel = "retry delivery"

// runStop is why the run on the Board no longer moves on its own and what
// the operator does next: it waits for the operator (awaiting_user, the
// run's pause reason and resolutions) or its execution stopped on an error
// (the panel's "stopped: …" note). The Board shows it in the header's
// state chip, as the footer's first line and as the inbox's first entry.
type runStop struct {
	// waiting is true for awaiting_user, false for a stopped execution.
	waiting bool
	// reason is one line: why the run stopped.
	reason string
	// next is what resolves it, in the run's words; commands are the
	// exact commands it names, in order, "continue" when it names
	// none.
	next          string
	commands      []string
	code          string
	verb          string
	action        marshal.PauseAction
	retryDelivery bool
	runID         string
	binding       string
	cutOff        bool // the Marshal that drove the run ended during a build
	amendment     control.MarshalUsePlan
}

// stopNotice is the run's stop, if it stopped.
func (v boardVisual) stopNotice() (runStop, bool) {
	run := v.board.Run
	if run.State == marshal.AwaitingUser && run.PauseKind == marshal.SafetyStoppedKind {
		return runStop{}, false
	}
	if v.runtimeOwns {
		return runStop{}, false
	}
	if run.State == marshal.AwaitingUser {
		s := runStop{waiting: true, reason: firstLine(run.Paused), next: firstLine(strings.Join(run.Next, "; ")), code: run.PauseCode, action: run.PauseAction}
		if s.reason == "" {
			s.reason = "The run needs your decision."
		}
		task := run.PauseTask
		if s.action == "" {
			// Paused by an older build: its resolution named the commands.
			s.action, task = legacyPauseAction(strings.Join(run.Next, "; "))
			if run.PauseCode == marshal.CodeHandInNotRecorded && run.PauseTask != "" {
				s.action, task = marshal.PauseRetryTask, run.PauseTask
			}
		}
		s.verb = stopVerb(s.action)
		s.commands = pauseCommands(s.action, task)
		if s.next == "" {
			s.next = "Press y and confirm with Enter to " + s.verb + "."
		}
		return s, true
	}
	if run.UserPaused && run.State != marshal.Closed {
		return runStop{reason: "You stopped the run.", verb: "continue", commands: []string{"continue"}}, true
	}
	if v.stopped && run.State != marshal.Closed {
		s := runStop{reason: "The run stopped unexpectedly.", next: "Press y and confirm with Enter to try again.", commands: []string{"continue"}, verb: "try again"}
		if cause, ok := strings.CutPrefix(strings.TrimSpace(v.note), "stopped: "); ok {
			if at := approvalRequiredRE.FindStringIndex(cause); at != nil {
				s.reason = firstLine(cause[at[0]:])
			}
		}
		if reason, next, command, ok := parseKnownStopNote(v.note); ok {
			s.reason = marshal.PauseRecoveryText(reason)
			if next != "" {
				s.next = marshal.PauseRecoveryText(next)
			}
			s.commands = []string{command}
			if strings.HasSuffix(s.next, app.RetryUntrackedDelivery) {
				s.retryDelivery = true
				s.verb = retryDeliveryLabel
			}
		}
		return s, true
	}
	if v.stall != nil && run.State != marshal.Closed {
		return *v.stall, true
	}
	return runStop{}, false
}

// stopVisual is the part of the Board stopNotice reads for p: its board,
// note and stop, and the run's stall while nothing drives it.
func (w *Workspace) stopVisual(p *MarshalPanel) boardVisual {
	v := boardVisual{}
	if p == nil {
		return v
	}
	v.board, v.note, v.stopped = p.Board, p.Note, p.Stopped
	v.manualMerges = p.manualMerges
	v.cutOffs, v.failedBuilds = p.cutOffs, p.failedBuilds
	v.deliveryStop = p.deliveryStop
	// An out-of-limit pause the host recovers by itself is not a stop the
	// owner decides: it leaves the Board's stop, card and inbox.
	v.runtimeOwns = w.executionHost != nil && w.executionHost.RecoversLimitPause(p.RunID, p.run)
	if s, ok := w.runStall(p); ok {
		v.stall = &s
	}
	return v
}

// runStall is the next step of a run that waits on a returned or stuck task
// while nothing drives it: no Marshal step runs in this window and no task
// is being worked on. Without a background Marshal a dispatched task may
// belong to another window; with one, nothing else drives the run, so a
// dispatched task without a worker was cut off. A restart
// leaves a run like that ("reviewing · 0/1" with the inbox empty): Enter
// then retries the task in a fresh session and resumes the run, through the
// same /marshal retry and continue an owner would type.
func (w *Workspace) runStall(p *MarshalPanel) (runStop, bool) {
	if p == nil || p.Stopped {
		return runStop{}, false
	}
	switch p.State {
	case "", marshal.Drafting, marshal.AwaitingUser, marshal.Closed:
		return runStop{}, false
	}
	if p.run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		// A Manual run moves only on the owner's next order: a task sent
		// back or moved with nothing working on it is the owner's turn
		// (From you offers "build" it again), never a stopped or stalled
		// run that needs a resume.
		return runStop{}, false
	}
	// Only lock-free reads here: stopNotice runs on the paint path, and the
	// runtime's owner lock is held for the whole of a run-control call.
	if w.marshalStepRunning() {
		return runStop{}, false
	}
	board := map[string]model.TaskState{}
	cut := ""
	for _, t := range p.Board.Tasks {
		if t.State == model.TaskWorking {
			if w.executionClient == nil || p.run.Operation != nil || p.Board.Run.Driving || p.Board.Live(t.ID) {
				return runStop{}, false
			}
			if cut == "" {
				cut = t.ID
			}
		}
		board[t.ID] = t.State
	}
	var stuck, moved string
	for _, t := range p.Tasks {
		if t.State == marshal.Dispatched && cut == "" {
			return runStop{}, false
		}
		if st, ok := board[t.ID]; ok && st != model.TaskParked && st != model.TaskRework {
			// The Board has seen the task move on since the snapshot.
			continue
		}
		switch t.State {
		case marshal.Returned, marshal.Escalated:
			// A dependency return is waiting for a new base.
			if task, ok := runTask(p.run, t.ID); ok && t.State == marshal.Returned && task.WaitForTask != "" {
				if state := canonicalTaskState(p, task.WaitForTask); state != "" && state != marshal.Merged {
					continue
				}
			}
			if stuck == "" {
				stuck = t.ID
			}
		case marshal.Reassigned:
			if moved == "" {
				moved = t.ID
			}
		}
	}
	switch {
	case cut != "":
		return runStop{reason: vm.CutOff{}.Stop(cleanBoard(cut)), next: "Press y and confirm with Enter to continue the run.", commands: []string{"continue"}, verb: "continue", cutOff: true}, true
	case stuck != "":
		cid := cleanBoard(stuck)
		reason := cid + " was returned and nothing is working on it."
		if canonicalTaskState(p, stuck) == marshal.Escalated {
			reason = cid + " is stuck and nothing is working on it."
		}
		return runStop{reason: reason, next: "Press y and confirm with Enter to retry " + cid + " in a fresh session and resume the run.", commands: []string{"/marshal retry " + stuck + " fresh-session", "continue"}, verb: "retry " + cid}, true
	case moved != "":
		cid := cleanBoard(moved)
		return runStop{reason: cid + " moved to another model and nothing is working on it.", next: "Press y and confirm with Enter to continue the run.", commands: []string{"continue"}, verb: "continue"}, true
	}
	return runStop{}, false
}

// knownStopPrefix marks a panel note that carries a stop's own plain reason
// and, after two spaces, what to do (the note stays one line wherever it is
// shown), so the stop shows them instead of the generic sentence. Only errors
// written for people carry one; a raw error stays behind "The run stopped
// unexpectedly." and goes to the log.
const knownStopPrefix = "stopped because: "

// knownCloseStopPrefix is knownStopPrefix for a stop of the person's own
// close (/marshal close): Enter closes again rather than resuming the run.
const knownCloseStopPrefix = "delivery stopped because: "

// knownStopGap separates a known stop's reason from what to do.
const knownStopGap = "  "

// knownStopNote is the panel note for an error that says why in plain words
// (app.DeliveryStopError), or "" for any other error.
func knownStopNote(err error) string { return knownStopNoteWith(knownStopPrefix, err) }

// knownCloseStopNote is knownStopNote for a failed /marshal close.
func knownCloseStopNote(err error) string { return knownStopNoteWith(knownCloseStopPrefix, err) }

func knownStopNoteWith(prefix string, err error) string {
	var known interface{ StopReason() (string, string) }
	if !errors.As(err, &known) {
		return ""
	}
	reason, next := known.StopReason()
	reason, next = strings.TrimSpace(redaction.Diagnostic(reason)), strings.TrimSpace(redaction.Diagnostic(next))
	if reason == "" || strings.ContainsAny(reason+next, "\r\n") {
		return ""
	}
	reason = strings.ReplaceAll(reason, knownStopGap, " ")
	if next != "" {
		return prefix + reason + knownStopGap + next
	}
	return prefix + reason
}

// parseKnownStopNote reads a known stop's note back: its reason, what to do
// and the command Enter runs.
func parseKnownStopNote(note string) (string, string, string, bool) {
	note = strings.TrimSpace(note)
	command := "continue"
	rest, ok := strings.CutPrefix(note, knownStopPrefix)
	if !ok {
		if rest, ok = strings.CutPrefix(note, knownCloseStopPrefix); !ok {
			return "", "", "", false
		}
		command = "/marshal close"
	}
	reason, next, _ := strings.Cut(rest, knownStopGap)
	reason = cleanBoard(strings.TrimSpace(reason))
	if reason == "" {
		return "", "", "", false
	}
	return reason, cleanBoard(strings.TrimSpace(next)), command, true
}

// approvalRequiredRE matches the governed build's Process 05 approval
// refusal (marshal_approval_wait_default.go). It stops execution instead of
// pausing the run, and its approval id is what /marshal approve-task needs,
// so the stop shows it instead of the generic sentence.
var approvalRequiredRE = regexp.MustCompile(`process 05: approval [A-Za-z0-9-]+ required`)

// legacyRetryRE finds the task an older build's resolution told the
// operator to retry ("… then /marshal retry T-3 and continue").
var legacyRetryRE = regexp.MustCompile(`/marshal retry ([A-Za-z0-9][A-Za-z0-9._-]*)`)

// legacyPauseAction is the action a pause without one (written before
// pauses carried an action) asks for, read from its resolution text.
func legacyPauseAction(next string) (marshal.PauseAction, string) {
	if m := legacyRetryRE.FindStringSubmatch(next); m != nil {
		return marshal.PauseRetryTask, m[1]
	}
	if strings.Contains(next, "/marshal use-plan") {
		return marshal.PauseUsePlan, ""
	}
	return marshal.PauseResume, ""
}

// pauseCommands is what the paused card’s main action runs for a pause, from its action.
func pauseCommands(a marshal.PauseAction, task string) []string {
	switch a {
	case marshal.PauseRetryTask:
		return []string{"/marshal retry " + task, "continue"}
	case marshal.PauseUsePlan:
		return []string{"/marshal use-plan"}
	}
	return []string{"continue"}
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return cleanBoard(strings.TrimSpace(s))
}

func stopVerb(action marshal.PauseAction) string {
	switch action {
	case marshal.PauseRetryTask:
		return "retry the task"
	case marshal.PauseUsePlan:
		return "tell the Marshal what to change"
	default:
		return "continue"
	}
}

// stateChip is the header's run state in the owner's words.
func (v boardVisual) stateChip() string {
	_, word, color := v.runWord()
	return v.bold(v.fg(color, word))
}

// runPhase is the run's state as runWord decides it: callers switch on it
// instead of reading the header's words.
type runPhase int

const (
	phaseRunning    runPhase = iota
	phaseUserPaused          // the owner paused the run
	phaseStopped             // the run stopped and waits for a recovery
	phaseWaiting             // the run waits for the owner
	phaseReviewing
	phaseDone
	phaseMerging
	phaseFinalCheck
	phaseDeliveryReady
	phaseDelivering
	phasePlanning
	phaseStarting
	phaseNotRunning // running, but no worker for a while
)

// runWord is the run's state as the header says it: its phase, its words
// and its colour key.
func (v boardVisual) runWord() (runPhase, string, string) {
	if v.board.Run.UserPaused {
		return phaseUserPaused, "paused", "waiting"
	}
	if s, ok := v.stopNotice(); ok {
		if s.waiting {
			return phaseWaiting, "waiting for you", "needs"
		}
		return phaseStopped, "paused", "failed"
	}
	if v.ownerWaitsForRun() && !(v.board.Run.State == marshal.Closed && v.onlyNextWaits()) {
		// The Marshal waits for the owner's reply (board_gates.go), or
		// changed files wait for keep or undo (board_guard.go). The "what
		// next?" card of a closed run is no wait: the run is done.
		return phaseWaiting, "waiting for you", "needs"
	}
	switch v.board.Run.State {
	case marshal.Reviewing:
		rework := slices.ContainsFunc(v.board.Tasks, func(t model.TaskRow) bool { return t.State == model.TaskRework })
		if (v.board.ManualReviewing == nil && !rework) || v.onlyReviewing() {
			return phaseReviewing, "reviewing", "accent"
		}
		if v.liveLanes() == 0 && !v.board.Run.Driving {
			if !rework {
				// Built, with no review running: the owner reviews or merges it.
				return phaseWaiting, "waiting for you", "needs"
			}
			return phaseWaiting, "waiting for a rebuild", "needs"
		}
	case marshal.Approved, marshal.Dispatching:
		if v.onlyReviewing() {
			// Every task still moving is in the Marshal's review: no
			// worker runs, and nothing waits for the owner.
			return phaseReviewing, "reviewing", "accent"
		}
	case marshal.Closed:
		return phaseDone, "done", "merged"
	case marshal.Merging:
		return phaseMerging, "merging", "accent"
	case marshal.Verifying:
		switch v.finalization {
		case vm.DeliveryReady:
			return phaseDeliveryReady, "ready to deliver", "needs"
		case vm.Delivering:
			return phaseDelivering, "delivering", "accent"
		}
		// The runtime's final check of the merged work runs here before the
		// run closes. An independent verifier re-runs the checks, which can
		// take minutes, so the header says so, and why, instead of
		// "running"; a narrow header keeps "final check" (stateChipShort).
		return phaseFinalCheck, "final check: re-running the checks on the merged result", "accent"
	case marshal.Drafting:
		return phasePlanning, "planning", "accent"
	case "":
		return phaseStarting, "starting", "dim"
	}
	if quiet, ok := v.noWorkerFor(); ok {
		// The run says it is running, but no worker has run for a while:
		// say so rather than "running" (board_liveness.go).
		return phaseNotRunning, "not running: no worker for " + quietFor(quiet), "needs"
	}
	return phaseRunning, "running", "accent"
}

// ownerWaitsForRun is ownerWaits as the run's state reads it: a requirements
// card is settled before planning, so one still open while the run executes
// does not hold the run up, and the header says what the run is doing.
func (v boardVisual) ownerWaitsForRun() bool {
	if v.req != nil && slices.Contains(guardRunActive, v.board.Run.State) {
		u := v
		u.req = nil
		return u.ownerWaits()
	}
	return v.ownerWaits()
}

// onlyReviewing reports whether at least one task is in review and none is
// working: the run is reviewing.
func (v boardVisual) onlyReviewing() bool {
	if v.liveLanes() != 0 || boardWorkCounts(v.board).Reviewing == 0 {
		return false
	}
	return !slices.ContainsFunc(v.board.Tasks, func(t model.TaskRow) bool {
		return t.State == model.TaskWorking || t.State == "verifying"
	})
}

// onlyNextWaits reports whether the "what next?" card is the only thing open
// for the owner.
func (v boardVisual) onlyNextWaits() bool {
	rest := v
	rest.next = nil
	return v.next != nil && !rest.ownerWaits()
}

// stopLine is the footer's one-line notice and the route to the paused card. The key
// comes before the reason, which can be long: a footer cut at the edge still
// shows what to press.
func (v boardVisual) stopLine(s runStop) string {
	color, word := "failed", "stopped"
	if s.waiting {
		color, word = "waiting", "waits for you"
	}
	if v.stopArmed {
		return v.fg("waiting", "Press Enter again to "+s.verb+". Any other key cancels.")
	}
	return v.fg(color, "▮ "+word) + v.fg("dim", " · Ctrl+K decide, then y: ") + v.bold(s.verb) + v.fg("dim", " · ") + s.reason
}
