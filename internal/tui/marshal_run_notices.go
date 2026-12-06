package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// Run notices to the Marshal chat. The Marshal plans a run and then hears
// nothing while the runtime carries it out: its last message stays on screen
// ("no worker has started ... a plan decision is holding the start") while the
// Board already shows workers running, and a pause passes in silence. In Auto
// the chat is therefore told, through the runtime notice channel, when the run
// it planned starts and when it pauses and why. The close has its own notice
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

// runStartedNotice tells the Marshal that the plan it submitted was approved
// and workers are on it, so it stops saying an approval is still waiting.
func runStartedNotice(total int) string {
	return fmt.Sprintf(marshalNotePrefix+"The run started: the plan is approved and %s for workers. No plan decision is waiting for the person. Tell the person in one line that work has begun. MARSHAL tells you here when the run pauses or closes; task results arrive in %s.", countQueued(total), marshalInboxFile)
}

func countQueued(total int) string {
	if total == 1 {
		return "1 task is queued"
	}
	return fmt.Sprintf("%d tasks are queued", total)
}

// runPausedNotice tells the Marshal that the run paused, why, and what moves
// it on, in the notice itself: a bare "read your inbox" would leave the
// reason one tool call away. A stop the person asked for is said as that.
func runPausedNotice(p marshal.Pause) string {
	if ownerStopped(p) {
		return marshalNotePrefix + "The person stopped the run. Do not resume it on your own; tell them in one line that it is stopped and wait for what they say next."
	}
	text := marshalNotePrefix + "The run paused"
	if reason := runNoticePart(p.Reason); reason != "" {
		text += ": " + reason
	}
	text += "."
	if p.TaskID != "" {
		text += " Task: " + runNoticePart(p.TaskID) + "."
	}
	if next := runNoticePart(strings.Join(p.Resolutions, "; ")); next != "" {
		text += " What moves it on: " + next + "."
	}
	return text + " Tell the person now why the run paused and what happens next; the full note is in " + marshalInboxFile + "."
}

// ownerStopped reports a pause the person asked for with the stop command.
func ownerStopped(p marshal.Pause) bool {
	return strings.HasPrefix(p.Reason, "operator requested stop")
}

// pauseToldToMarshal reports whether a pause is one the chat is told about.
// A wait for the Marshal's own go-ahead is not: the question it waits on
// already reached the Marshal, and the run goes on once it is answered.
func pauseToldToMarshal(p marshal.Pause) bool {
	return p.Code != marshal.CodeApprovalWait
}

// pauseKey identifies one pause of a run, so a re-published pause is told
// once: its notice ID, or what it says when it has none yet.
func pauseKey(p marshal.Pause) string {
	if p.NoticeID != "" {
		return p.NoticeID
	}
	return p.Code + "\x00" + p.TaskID + "\x00" + p.Reason
}

// noteRunMoved compares the previously published panel with the new one and
// tells the Marshal chat when the run starts and when it pauses. Like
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
	run := cur.run
	started, paused := "", ""
	w.runTold.mu.Lock()
	if runCarriedOut(run.State) && w.runTold.started != cur.RunID {
		w.runTold.started = cur.RunID
		// A run this TUI saw before it executed, or saw appear beside an
		// earlier run, has just started.
		if prev != nil && (prev.RunID != cur.RunID || prev.run.State == marshal.Drafting || prev.run.State == marshal.Approved || prev.run.State == "") {
			started = runStartedNotice(len(run.Tasks))
		}
	}
	if run.State == marshal.AwaitingUser && run.Pause != nil && pauseToldToMarshal(*run.Pause) {
		if key := cur.RunID + "\x00" + pauseKey(*run.Pause); w.runTold.paused != key {
			w.runTold.paused = key
			// Told only when this TUI saw the run before this pause: a panel
			// restored at start already shows it (host_board.go).
			if prev != nil && prev.RunID == cur.RunID && !(prev.run.Pause != nil && pauseKey(*prev.run.Pause) == pauseKey(*run.Pause)) {
				paused = runPausedNotice(*run.Pause)
			}
		}
	}
	w.runTold.mu.Unlock()
	// In Manual the owner drives every step himself and nothing is typed
	// into his chat; tellMarshal also refuses by the project's own mode.
	if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return
	}
	for _, text := range []string{started, paused} {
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
