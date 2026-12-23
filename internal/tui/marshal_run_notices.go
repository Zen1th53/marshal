package tui

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// Run notices to the Marshal chat. The Marshal plans a run and then hears
// nothing while the runtime carries it out: its last message stays on screen
// ("no worker has started ... a plan decision is holding the start") while the
// Board already shows workers running, and a pause passes in silence. In Auto
// the chat is therefore told, through the runtime notice channel, when the run
// pauses and why; that it started is in Activity and the inbox, because the
// Marshal has nothing to do about it (marshal_note_turns.go). The close has its own notice
// (board_next.go). In Manual nothing is typed into the chat.

// runNoticeTextLimit bounds each quoted part of a run notice: the notice is
// typed into the chat, and the full text is in the Marshal's inbox.
const runNoticeTextLimit = 400

// runCarriedOut reports whether the runtime is carrying the run out.
func runCarriedOut(state marshal.RunState) bool {
	switch state {
	case marshal.Dispatching, marshal.Reviewing, marshal.Merging, marshal.Verifying:
		return true
	}
	return false
}

// runNoticePart is s redacted, on one line and cut to the notice limit.
func runNoticePart(s string) string {
	s = strings.Join(strings.Fields(app.RedactApprovalText(s)), " ")
	if len(s) > runNoticeTextLimit {
		s = strings.ToValidUTF8(s[:runNoticeTextLimit], "") + "…"
	}
	return strings.TrimRight(s, ". ")
}

// runStartedNotice is the inbox note that the plan the Marshal submitted was
// approved and workers are on it, so it stops saying an approval still waits.
func runStartedNotice(total int) string {
	return fmt.Sprintf(marshalNotePrefix+"The run started: the plan is approved and %s for workers. No plan decision is waiting for the person. The person sees on the Board that work has begun. MARSHAL tells you in the chat when the run pauses or closes; task results arrive here.", countQueued(total))
}

func countQueued(total int) string {
	if total == 1 {
		return "1 task is queued"
	}
	return fmt.Sprintf("%d tasks are queued", total)
}

const ownerContinueGuidance = "Continue is the owner's action. Tell the owner to choose Ctrl+K Continue or the Web Continue button for work stopped by Stop. For a paused card with its own recovery action, tell the owner to press y and confirm with Enter after a moment."

// runPausedNotice tells the Marshal that the run paused, why, and what moves
// it on, in the notice itself: a bare "read your inbox" would leave the
// reason one tool call away. A stop the person asked for is said as that.
// times counts this run's pauses for the same reason in a row: from the
// second on, the Marshal is told to stop resuming and go to the person, so a
// resume that keeps failing the same way cannot turn into a loop of notices
// and resumes.
func runPausedNotice(p marshal.Pause, times int) string {
	if ownerStopped(p) {
		return marshalNotePrefix + "The person stopped the run. Do not resume it on your own; tell them in one line that it is stopped and wait for what they say next. " + ownerContinueGuidance
	}
	text := marshalNotePrefix + "The run paused"
	if times > 1 {
		text = fmt.Sprintf(marshalNotePrefix+"The run paused again for the same reason (%d times in a row)", times)
	}
	reason := runNoticePart(p.DisplayReason())
	if p.Code == marshal.CodeVerificationFailed {
		reason = strings.TrimRight(strings.Join(strings.Fields(app.RedactApprovalText(p.DisplayReason())), " "), ". ")
	}
	if reason != "" {
		text += ": " + reason
	}
	text += "."
	if p.TaskID != "" {
		text += " Task: " + runNoticePart(p.TaskID) + "."
	}
	if next := runNoticePart(strings.Join(p.DisplayResolutions(), "; ")); next != "" {
		text += " What moves it on: " + next + "."
	}
	if times > 1 {
		return text + " Do not resume it again on your own: resuming did not help. Tell the person now what failed and what they can do; the full note is in " + marshalInboxFile + ". " + ownerContinueGuidance
	}
	return text + " Tell the person now why the run paused and what happens next; the full note is in " + marshalInboxFile + ". " + ownerContinueGuidance
}

// ownerStopped reports a pause the person asked for with the stop command.
func ownerStopped(p marshal.Pause) bool {
	return strings.HasPrefix(p.Reason, "operator requested stop")
}

// pauseSame is what a pause says, without its own identity: two pauses of
// one run with the same cause are the same failure met again.
func pauseSame(p marshal.Pause) string {
	return p.Code + "\x00" + p.TaskID + "\x00" + p.Reason
}

// pauseCount is how a stop counts its own repeats in its reason ("returned
// task t 2 times", then "3 times", or "again" for the first).
var pauseCount = regexp.MustCompile(`\b(?:again|\d+ times)\b`)

// pauseRepeat is what a pause says with that count left out. A stop that
// counts the returns of a task says another number each time it is met, and
// is still the same failure: read with the number, the Marshal would never
// be told that resuming did not help.
//
// An approval wait names its approval only in Detail: two waits for two
// different approvals (run the task, then let its worker reach its
// provider) are new questions the Marshal answers, not a resume that did not
// help. Counted as one, the second told the Marshal not to resume, and the
// owner had to press Enter after the Marshal had approved.
func pauseRepeat(p marshal.Pause) string {
	key := p.Code + "\x00" + p.TaskID + "\x00" + pauseCount.ReplaceAllString(p.Reason, "again")
	if p.Code == marshal.CodeApprovalWait {
		key += "\x00" + p.Detail
	}
	return key
}

// samePause reports whether a and b are one pause of a run. A saved pause
// has a notice ID and is known by it. One published before it was saved, or
// by a runtime that could not give it an ID, is known by what it says.
func samePause(a, b marshal.Pause) bool {
	if a.NoticeID != "" && b.NoticeID != "" {
		return a.NoticeID == b.NoticeID
	}
	return pauseSame(a) == pauseSame(b)
}

// noteRunMoved compares the previously published panel with the new one and
// tells the Marshal when the run starts and when it pauses. Like
// noteRunClosed, it speaks only of a change this TUI watched: the first
// publish after a start of the TUI has no predecessor, so a run recovered
// already running or already paused is recorded without a notice (the
// protocol has the Marshal read the run state on the person's next message).
// marshalPublish calls it under the session lock, so the notice is handed to
// a background task.
func (w *Workspace) noteRunMoved(prev, cur *MarshalPanel) {
	if cur == nil || cur.RunID == "" {
		return
	}
	// A task the owner ordered in the chat reports its result (chat_result_line.go).
	w.noteChatResults(prev, cur)
	run := cur.run
	started, paused := false, ""
	w.runTold.mu.Lock()
	if runCarriedOut(run.State) && w.runTold.started != cur.RunID {
		w.runTold.started = cur.RunID
		// A run this TUI saw before it executed, or saw appear beside an
		// earlier run, has just started.
		if prev != nil && (prev.RunID != cur.RunID || prev.run.State == marshal.Drafting || prev.run.State == marshal.Approved || prev.run.State == "") {
			started = true
		}
	}
	if runCarriedOut(run.State) {
		w.runTold.ranSince = true
	}
	archWait := ""
	if rev, ok := architectureAcceptWait(run.ArchitectureProgress); ok && runCarriedOut(run.State) {
		if key := cur.RunID + "\x00" + rev; w.runTold.archWait != key {
			w.runTold.archWait = key
			archWait = runArchitectureWaitNotice(rev)
		}
	}
	if run.State == marshal.AwaitingUser && run.Pause != nil {
		// The pause told last is this one when it is the same pause of the
		// same run; without notice IDs to compare, when it says the same
		// and the run was not seen working in between.
		known := w.runTold.pausedRun == cur.RunID && samePause(w.runTold.paused, *run.Pause) &&
			(w.runTold.paused.NoticeID != "" && run.Pause.NoticeID != "" || !w.runTold.ranSince)
		if !known {
			if cause := cur.RunID + "\x00" + pauseRepeat(*run.Pause); w.runTold.cause == cause {
				w.runTold.times++
			} else {
				w.runTold.cause, w.runTold.times = cause, 1
			}
			// Told only when this TUI saw the run before this pause: a panel
			// restored at start already shows it (host_board.go).
			if prev != nil && prev.RunID == cur.RunID && !(prev.run.Pause != nil && samePause(*prev.run.Pause, *run.Pause)) {
				paused = runPausedNotice(*run.Pause, w.runTold.times)
			}
		}
		w.runTold.pausedRun, w.runTold.paused, w.runTold.ranSince = cur.RunID, *run.Pause, false
	}
	w.runTold.mu.Unlock()
	// In Manual the owner drives every step himself and nothing is typed
	// into his chat; tellMarshal also refuses by the project's own mode.
	if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return
	}
	if started {
		w.startBackground(w.workers.context(), func(context.Context) { w.noteRunStarted(len(run.Tasks)) })
	}
	for _, text := range []string{paused, archWait} {
		if text == "" {
			continue
		}
		w.startBackground(w.workers.context(), func(context.Context) {
			// A change the owner is applying stops, amends and resumes the
			// run itself (board_change.go); its stop is not news.
			if text == paused && w.changeSequenceRunning() {
				return
			}
			w.tellMarshal(text)
		})
	}
}

// changeSequenceRunning reports whether the busy-apply sequence of a mid-run
// change (stop, amend, resume) is running now.
func (w *Workspace) changeSequenceRunning() bool {
	w.change.mu.Lock()
	defer w.change.mu.Unlock()
	return w.change.inFlight
}

// archAcceptProgress is how the run's live progress names an architecture
// revision that delivery waits for the owner to Accept
// (architecture_delivery_wait_extreme.go).
const archAcceptProgress = "Review and Accept revision "

// architectureAcceptWait is the revision a run's progress waits for the
// owner to Accept, and whether it waits.
func architectureAcceptWait(progress string) (string, bool) {
	rev, ok := strings.CutPrefix(progress, archAcceptProgress)
	rev = strings.TrimSpace(rev)
	return rev, ok && rev != ""
}

// runArchitectureWaitNotice tells the Marshal, once per revision, that
// delivery waits for the person's Accept of a revision MARSHAL drafted, so it
// can tell the person instead of saying nothing.
func runArchitectureWaitNotice(revision string) string {
	return marshalNotePrefix + "Delivery waits for the person to Accept architecture revision " + revision + ", which MARSHAL drafted from the integrated code. Tell the person in one line. " + architectureAcceptHint
}

// tellPlannerOnce tells the Marshal chat a runtime change it did not make
// (a review or final check moved to another provider), once per text.
func (w *Workspace) tellPlannerOnce(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	w.runTold.mu.Lock()
	if w.runTold.moved == nil {
		w.runTold.moved = map[string]bool{}
	}
	told := w.runTold.moved[text]
	w.runTold.moved[text] = true
	w.runTold.mu.Unlock()
	if !told {
		w.tellMarshal(marshalNotePrefix + text)
	}
}
