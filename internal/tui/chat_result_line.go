package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// Result lines for the Marshal chat. A task the owner ordered in the chat is
// reported when it is built, fails or is merged: one short line per change of
// state. Nothing here types into, or submits in, a chat pane:
//   - the docked chat shows the line as a note in its own transcript, only
//     while its input is empty;
//   - the terminal (tmux) chat is never written to. The line is shown on the
//     Board (Activity) and goes to the Board event feed, which the planner
//     reads through marshal_status on its next turn.

// manualChatCommandsNote ends the Marshal's Manual briefing. It is the latest
// word on two points the protocol above it still words the old way: /marshal
// commands, and where results are told.
const manualChatCommandsNote = `Chat commands and results (this overrides any earlier line that says otherwise):
- A task's check is stored as one runnable shell command line (Marshal runs it with sh -c, as written, in the task's worktree, when the task is handed in and again at merge). When the owner gives a check in prose, write the command form for it (for example python3 -B app.py | grep -qx 5) and keep the owner's own words as the task's goal text. Prefer forms without |, ; and && (a worker cannot run those; a ; inside a quoted -c string counts too): python3 -B -m unittest, or python3 -B -c "assert __import__('calc').add(2, 3) == 5". The built line says whether the check ran: "your check passed", "check failed: <first line>" (never offered for merge) or "check not run: <reason>".
- The owner can type /marshal commands (/marshal merge <task>, /marshal build <task>, /marshal return <task> <reason>, /marshal review <task>, /marshal check, /marshal close and the rest) in this chat: the line runs as the Board command. Never tell him to go to the Board to type one; tell him the command to type in this chat.
- When a task the owner ordered in this chat is built, fails or is merged, MARSHAL posts one short result line itself: the docked chat shows it as a note in its transcript; the terminal chat shows it in the MARSHAL CHAT strip above the chat (the latest line, replaced by the next, gone when he types; tasks built and waiting are named together in one line, with one /marshal merge command per task since a merge takes one task), and the Board shows it in Activity. Nothing is typed into the chat. Tell him the line appears there, not in the chat's own text. Do not repeat it and do not tell him that results will not appear or that he must ask you. When he asks how a task went, call marshal_status or task_get and answer from it; marshal_status also hands you these lines.
`

// chatResultWait bounds how long a line waits for the owner to stop typing.
const chatResultWait = 10 * time.Minute

// chatResultPoll is how often a waiting line looks at the chat input again.
const chatResultPoll = 2 * time.Second

// chatResultLine is one result line waiting to be posted.
type chatResultLine struct {
	run  string
	task string
	text string
	at   time.Time
	// failed marks a failed build, which the event feed does not carry yet.
	failed bool
	// built marks the plain "built, merge it" line: in the strip it is joined
	// with the other built tasks waiting.
	built bool
	// state and commit are the task's state and hand-in the line is about; ""
	// until the poster looks the task up.
	state  marshal.TaskState
	commit string
}

// chatSeen is what was last seen of one task: its state and hand-in.
type chatSeen struct {
	state  marshal.TaskState
	commit string
}

// chatResultState is the chat-ordered tasks and the lines waiting for a free
// input. It is in memory only: a restarted Board reports nothing for tasks
// ordered before the restart.
type chatResultState struct {
	mu      sync.Mutex
	ordered map[string]bool     // run and task of an order given in the chat
	seen    map[string]chatSeen // run and task to what was last seen
	waiting []chatResultLine
	running bool
	// shown is the latest result line in the chat pane's strip; armed is set
	// once a frame showed the input clear after it was set, so a stale frame
	// does not wipe it.
	shown string
	armed bool
	// shownRun and shownTasks say which tasks, and which state of each, the
	// strip's line is true of; a task leaves the line when it moves on (a
	// rebuild, a merge, a drop) and the line is cleared when none is left or
	// the run changes. shownBuilt marks a line made of built tasks: it names
	// every built task waiting, in one line.
	shownRun   string
	shownTasks []chatShownTask
	shownBuilt bool
}

// chatShownTask is one task the strip's line is true of, and what state of it.
type chatShownTask struct {
	task   string
	state  marshal.TaskState
	commit string
}

// chatResultFormSep separates the forms of one strip line, longest first; the
// strip picks the longest that fits its width.
const chatResultFormSep = "\x1f"

// builtStripText is the strip's line for the built tasks waiting for a merge,
// as its forms joined by chatResultFormSep. /marshal merge takes one task, so
// several are merged one command after another. Every form names the tasks
// as built and keeps each command it shows whole.
func builtStripText(ids []string) string {
	if len(ids) == 1 {
		id := ids[0]
		return strings.Join([]string{
			fmt.Sprintf("Task %s is built · your check passed. Merge it with /marshal merge %s.", id, id),
			fmt.Sprintf("%s is built · your check passed: /marshal merge %s", id, id),
			fmt.Sprintf("%s is built: /marshal merge %s", id, id),
		}, chatResultFormSep)
	}
	names := strings.Join(ids[:len(ids)-1], ", ") + " and " + ids[len(ids)-1]
	cmds := make([]string, len(ids))
	for i, id := range ids {
		cmds[i] = "/marshal merge " + id
	}
	all := strings.Join(cmds, ", then ")
	// The short command shows /marshal merge once and the later tasks by id, so
	// every task is still named.
	short := cmds[0] + ", then " + strings.Join(ids[1:], ", then ")
	return strings.Join([]string{
		fmt.Sprintf("%s are built. Merge them one at a time: %s.", names, all),
		fmt.Sprintf("%s are built: %s", names, short),
		fmt.Sprintf("%s built: %s", names, short),
		"built: " + short,
	}, chatResultFormSep)
}

// clearShownLocked empties the strip's line; the caller holds s.mu.
func (s *chatResultState) clearShownLocked() {
	s.shown, s.armed = "", false
	s.shownTasks, s.shownBuilt = nil, false
}

// setChatResultFor shows line in the strip and remembers what it is true of.
// A built line joins the built tasks already shown for the same run.
func (w *Workspace) setChatResultFor(line chatResultLine) {
	state, commit := line.state, line.commit
	if line.failed {
		// A failed build's line stays until the task is built again or ends:
		// the panel shown when it posts may still be the build's own state.
		state, commit = "failed-build", ""
	} else if state == "" {
		if p := w.marshalPanel(); p != nil && p.RunID == line.run {
			for _, t := range p.run.Tasks {
				if t.PlanTaskID == line.task {
					state, commit = t.State, t.ResultCommit
				}
			}
		}
	}
	s := &w.chatResults
	entry := chatShownTask{task: line.task, state: state, commit: commit}
	// Every chat-ordered task of the run that is built and still waiting, even
	// when its own line was cleared when the owner typed.
	var pending []chatShownTask
	if line.built {
		if p := w.marshalPanel(); p != nil && p.RunID == line.run {
			for _, t := range p.run.Tasks {
				if t.State == marshal.HandedIn && t.DoesNotCompile() == "" && t.BuildNoteLine() == "" && t.CheckPassed() {
					pending = append(pending, chatShownTask{task: t.PlanTaskID, state: t.State, commit: t.ResultCommit})
				}
			}
		}
	}
	s.mu.Lock()
	add := func(e chatShownTask) {
		if i := slices.IndexFunc(s.shownTasks, func(o chatShownTask) bool { return o.task == e.task }); i >= 0 {
			s.shownTasks[i] = e
		} else {
			s.shownTasks = append(s.shownTasks, e)
		}
	}
	if line.built && s.shownBuilt && s.shown != "" && s.shownRun == line.run {
		add(entry)
	} else {
		s.shownTasks, s.shownBuilt = []chatShownTask{entry}, line.built
	}
	if line.built {
		for _, e := range pending {
			if e.task != line.task && s.ordered[chatResultKey(line.run, e.task)] {
				add(e)
			}
		}
	}
	s.shownRun, s.armed = line.run, false
	s.shown = line.text
	if s.shownBuilt {
		s.shown = s.builtTextLocked()
	}
	s.mu.Unlock()
	go w.kickDock()
}

// builtTextLocked is the line for the built tasks shown; the caller holds s.mu.
func (s *chatResultState) builtTextLocked() string {
	ids := make([]string, len(s.shownTasks))
	for i, e := range s.shownTasks {
		ids[i] = e.task
	}
	slices.Sort(ids)
	return builtStripText(ids)
}

// chatResultShown is the line the chat pane's strip shows now.
func (w *Workspace) chatResultShown() string {
	s := &w.chatResults
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shown
}

// setChatResultShown replaces the strip's line and kicks the dock.
func (w *Workspace) setChatResultShown(text string) {
	s := &w.chatResults
	s.mu.Lock()
	s.shown, s.armed = text, false
	s.shownTasks, s.shownBuilt = nil, false
	s.mu.Unlock()
	go w.kickDock()
}

// chatResultSeen is the line for a painted frame: it is dropped once the owner
// types (the input was seen clear, then not).
func (w *Workspace) chatResultSeen(inputKnown, clear bool) string {
	s := &w.chatResults
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shown == "" || !inputKnown {
		return s.shown
	}
	if clear {
		s.armed = true
	} else if s.armed {
		s.clearShownLocked()
	}
	return s.shown
}

func chatResultKey(run, task string) string { return run + "\x00" + task }

// markChatOrdered records that the owner ordered task of run in the chat.
func (w *Workspace) markChatOrdered(run, task string) {
	if run == "" || task == "" {
		return
	}
	s := &w.chatResults
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ordered == nil {
		s.ordered = map[string]bool{}
	}
	s.ordered[chatResultKey(run, task)] = true
}

// chatResultText is the line for a task that changed state, "" when that
// change is not a built or merged result. A failed build is not read from the
// task's state; it comes from the build's own failure (noteChatBuildFailed).
func chatResultText(old chatSeen, t marshal.Task, othersOpen bool) string {
	id := t.PlanTaskID
	switch t.State {
	case marshal.HandedIn:
		// A new hand-in of the same task (a rebuild) is a new result.
		if old.state == marshal.HandedIn && old.commit == t.ResultCommit {
			return ""
		}
		if t.DoesNotCompile() != "" {
			// Marshal's own compile gate refused it: never "built, merge it".
			return fmt.Sprintf("Task %s was handed in but does not compile; it is not offered for merge. Next: %s.", id, marshal.DoesNotCompileAction(id))
		}
		if note := t.BuildNoteLine(); note != "" {
			// The gate could not clear it (or the project did not build before
			// either): it is not plainly "built".
			return fmt.Sprintf("Task %s is handed in, but %s. Merge it with /marshal merge %s only if you accept that.", id, note, id)
		}
		if t.CheckFailedLine() != "" {
			// A failed check is never offered for merge.
			return t.CheckFailedLine()
		}
		if t.CheckNotPassed() {
			// No check, or one that did not run: built, but it says so.
			text := fmt.Sprintf("Task %s is built · %s. Merge it with /marshal merge %s", id, t.CheckLine(), id)
			if note := t.CheckMergeNote(); note != "" {
				text += " (" + note + ")"
			}
			return text + "."
		}
		return fmt.Sprintf("Task %s is built · your check passed. Merge it with /marshal merge %s.", id, id)
	case marshal.Merged:
		if old.state != marshal.Merged {
			if othersOpen {
				return fmt.Sprintf("Task %s is merged into the run; it reaches your branch when the run's last task is merged.", id)
			}
			return fmt.Sprintf("Task %s is merged.", id)
		}
	}
	return ""
}

// noteChatBuildFailed posts the failure of a build of a task the owner
// ordered in the chat, from the place that tells the Board of it.
func (w *Workspace) noteChatBuildFailed(run, task, reason string) {
	if !marshal.ManualSafeguardsOptional {
		return
	}
	s := &w.chatResults
	s.mu.Lock()
	ordered := s.ordered[chatResultKey(run, task)]
	s.mu.Unlock()
	if !ordered {
		return
	}
	text := fmt.Sprintf("The build of task %s failed. Build it again with /marshal build %s.", task, task)
	if reason = capFeedText(runNoticePart(reason), maxFeedReasonRunes); reason != "" {
		text = fmt.Sprintf("The build of task %s failed: %s. Build it again with /marshal build %s.", task, reason, task)
	}
	w.queueChatResult(chatResultLine{run: run, task: task, text: text, at: time.Now(), failed: true})
}

// queueChatResult adds lines and starts the poster when it is not running.
func (w *Workspace) queueChatResult(lines ...chatResultLine) {
	s := &w.chatResults
	s.mu.Lock()
	s.waiting = append(s.waiting, lines...)
	start := len(s.waiting) > 0 && !s.running
	if start {
		s.running = true
	}
	s.mu.Unlock()
	if start && !w.startBackground(w.workers.context(), w.postChatResults) {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}
}

// noteChatResults compares the published panels and queues a line for each
// chat-ordered task of the current run that reached a result since. The first
// look at a task, and a run this Board did not watch change, post nothing.
// Called under the session lock: the posting runs in the background.
func (w *Workspace) noteChatResults(prev, cur *MarshalPanel) {
	if !marshal.ManualSafeguardsOptional || cur == nil || cur.RunID == "" {
		return
	}
	s := &w.chatResults
	var fresh []chatResultLine
	cleared := false
	s.mu.Lock()
	if s.seen == nil {
		s.seen = map[string]chatSeen{}
	}
	if s.shown != "" && s.shownRun != "" && s.shownRun != cur.RunID {
		// The strip's line is about another run.
		s.clearShownLocked()
		cleared = true
	}
	for _, t := range cur.run.Tasks {
		key := chatResultKey(cur.RunID, t.PlanTaskID)
		last, known := s.seen[key]
		s.seen[key] = chatSeen{state: t.State, commit: t.ResultCommit}
		shownAt := -1
		if s.shown != "" && s.shownRun == cur.RunID {
			shownAt = slices.IndexFunc(s.shownTasks, func(e chatShownTask) bool { return e.task == t.PlanTaskID })
		}
		var shownEntry chatShownTask
		if shownAt >= 0 {
			shownEntry = s.shownTasks[shownAt]
		}
		stale := t.ResultCommit != shownEntry.commit || t.State != shownEntry.state && !(shownEntry.state == marshal.HandedIn && t.State == marshal.Accepted)
		if shownEntry.state == "failed-build" {
			// Clear a failed build's line only when the task is built again
			// or reaches a result, merge or drop.
			switch t.State {
			case marshal.HandedIn, marshal.Accepted, marshal.Merged, marshal.Cancelled:
				stale = true
			case marshal.Dispatched:
				stale = last.state != marshal.Dispatched && known
			default:
				stale = false
			}
		}
		if shownAt >= 0 && stale {
			// A later rebuild, merge or drop of the task: the line is no longer
			// true of it. The other built tasks stay in the line.
			s.shownTasks = slices.Delete(s.shownTasks, shownAt, shownAt+1)
			if len(s.shownTasks) == 0 {
				s.clearShownLocked()
			} else if s.shownBuilt {
				s.shown, s.armed = s.builtTextLocked(), false
			}
			cleared = true
		}
		if !known || !s.ordered[key] || prev == nil || prev.RunID != cur.RunID {
			continue
		}
		// Only a standalone run reaches the owner's branch on its last merge.
		othersOpen := false
		for _, o := range cur.run.Tasks {
			if !cur.run.StandaloneManual() {
				break
			}
			if o.PlanTaskID != t.PlanTaskID && o.State != marshal.Merged && o.State != marshal.Cancelled {
				othersOpen = true
				break
			}
		}
		if text := chatResultText(last, t, othersOpen); text != "" {
			built := t.State == marshal.HandedIn && t.DoesNotCompile() == "" && t.BuildNoteLine() == "" && t.CheckPassed()
			fresh = append(fresh, chatResultLine{run: cur.RunID, task: t.PlanTaskID, text: text, at: time.Now(), state: t.State, commit: t.ResultCommit, built: built})
		}
	}
	s.mu.Unlock()
	if cleared {
		go w.kickDock()
	}
	if len(fresh) > 0 {
		w.queueChatResult(fresh...)
	}
}

// postChatResults posts the waiting lines, oldest first, each when the chat can
// take it, and ends when none waits. A line whose run is no longer the current
// run, or that waited longer than chatResultWait, is dropped.
func (w *Workspace) postChatResults(ctx context.Context) {
	s := &w.chatResults
	for {
		s.mu.Lock()
		if len(s.waiting) == 0 {
			s.running = false
			s.mu.Unlock()
			return
		}
		line := s.waiting[0]
		s.mu.Unlock()
		done := false
		if p := w.marshalPanel(); p == nil || p.RunID != line.run || time.Since(line.at) > chatResultWait {
			done = true
		} else {
			done = w.postChatResult(line)
		}
		if done {
			s.mu.Lock()
			if len(s.waiting) > 0 && s.waiting[0] == line {
				s.waiting = s.waiting[1:]
			}
			s.mu.Unlock()
			continue
		}
		t := time.NewTimer(chatResultPoll)
		select {
		case <-ctx.Done():
			t.Stop()
			s.mu.Lock()
			s.waiting, s.running = nil, false
			s.mu.Unlock()
			return
		case <-t.C:
		}
	}
}

// postChatResult shows one line and reports whether it is settled. The docked
// chat takes a note while its input is empty (false means: try again). With
// the terminal chat, or none, the line goes to the Board's Activity and the
// event feed; no key is sent to any pane.
func (w *Workspace) postChatResult(line chatResultLine) bool {
	w.chat.mu.Lock()
	if w.chat.tr != nil {
		if w.chat.view.Text() != "" {
			w.chat.mu.Unlock()
			return false
		}
		w.chat.view.Append(chat.Entry{Role: chat.Note, At: time.Now(), Text: line.text})
		w.chat.mu.Unlock()
		w.requestRepaint()
	} else {
		w.chat.mu.Unlock()
		w.addNote(line.text, false)
		// The terminal chat: the line goes in the strip Marshal draws for
		// the chat pane (its title), never into the CLI.
		w.setChatResultFor(line)
	}
	if line.failed {
		// Built and merged changes are already in the event feed
		// (taskChangeFeed); the planner reads a failure there too.
		w.recordChatEvents(line.text)
	}
	return true
}
