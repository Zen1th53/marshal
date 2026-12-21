package tui

import (
	"context"
	"fmt"
	"regexp"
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

const checkCheckoutNote = "It runs in a clean checkout of the hand-in; installed node_modules and vendor folders are reused when the lockfile matches, so an install step is needed only for a new lockfile."

// manualChatCommandsNote ends the Marshal's Manual briefing. It is the latest
// word on two points the protocol above it still words the old way: /marshal
// commands, and where results are told.
const manualChatCommandsNote = `Chat commands and results (this overrides any earlier line that says otherwise):
- A task's check is stored as one runnable shell command line (Marshal runs it with sh -c, as written, when the task is handed in and again at merge). ` + checkCheckoutNote + ` When the owner gives a check in prose, write the command form for it (for example python3 -B app.py | grep -qx 5) and keep the owner's own words as the task's goal text. Prefer forms without |, ; and && (a worker cannot run those; a ; inside a quoted -c string counts too): python3 -B -m unittest, or python3 -B -c "assert __import__('calc').add(2, 3) == 5". The built line says whether the check ran: "your check passed", "check failed: <first line>" (never offered for merge) or "check not run: <reason>".
- The owner can type /marshal commands (/marshal merge <task>, /marshal build <task>, /marshal return <task> <reason>, /marshal review <task>, /marshal check, /marshal close and the rest) in this chat: the line runs as the Board command. Never tell him to go to the Board to type one; tell him the command to type in this chat.
- When a task the owner ordered in this chat is built, fails or is merged, MARSHAL posts one short result line itself: the docked chat shows it as a note in its transcript; the terminal chat shows it in the MARSHAL CHAT strip above the chat (the latest line, replaced by the next, gone when he types; tasks built and waiting are named together in one line, with one /marshal merge command per task since a merge takes one task), and the Board shows it in Activity. Nothing is typed into the chat. Tell him the line appears there, not in the chat's own text. Do not repeat it and do not tell him that results will not appear or that he must ask you. When he asks how a task went, call marshal_status or task_get and answer from it; marshal_status also hands you these lines.
`

// chatResultWait bounds how long a line waits for the owner to stop typing.
const chatResultWait = 10 * time.Minute

// chatResultPoll is how often a waiting line looks at the chat input again.
const chatResultPoll = 2 * time.Second

// chatMergeRefusedState marks the strip's entry for a refused merge.
const chatMergeRefusedState marshal.TaskState = "merge-refused"

// chatResultLine is one result line waiting to be posted.
type chatResultLine struct {
	run  string
	task string
	text string
	at   time.Time
	// failed marks a failed build, which the event feed does not carry yet.
	failed bool
	// refused marks a merge the check refused: its line stays while the hand-in
	// stands, and the planner already has the refusal from the Board command's
	// feed line.
	refused bool
	// inActivity marks results the Board already shows from a decision or refusal.
	inActivity bool
	// built marks the plain "built, merge it" line: in the strip it is joined
	// with the other built tasks waiting.
	built bool
	// state and commit are the task's state and hand-in the line is about; ""
	// until the poster looks the task up.
	state  marshal.TaskState
	commit string
	// check is how the check ended (marshal.Task.CheckLine, "" when unknown) and
	// note the next step for a check that did not run.
	check, note string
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
	// recheck holds a task taken off the strip while its check ran, with its
	// result commit: it is named again when the check ends.
	recheck map[string]string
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
	// check is how the check ended (marshal.Task.CheckLine, "" when unknown) and
	// note the next step for a check that did not run.
	check, note string
}

// chatResultFormSep separates the forms of one strip line, longest first; the
// strip picks the longest that fits its width.
const chatResultFormSep = "\x1f"

// builtStripText shows the next step for each hand-in. Its shorter forms
// keep the commands whole.
func builtStripText(tasks []chatShownTask) string {
	ids := make([]string, len(tasks))
	for i, e := range tasks {
		ids[i] = e.task
	}
	if len(ids) == 1 {
		id, e := ids[0], tasks[0]
		switch {
		case chatCheckNotRun(e.check):
			return strings.Join([]string{
				fmt.Sprintf("%s: %s — %s", id, e.check, e.note),
				fmt.Sprintf("%s: check not run — %s", id, e.note),
			}, chatResultFormSep)
		case e.check == "":
			// An outcome that was never recorded: nothing is said about the check.
			return strings.Join([]string{
				fmt.Sprintf("Task %s is built. Merge it with /marshal merge %s.", id, id),
				fmt.Sprintf("%s is built: /marshal merge %s", id, id),
			}, chatResultFormSep)
		}
		return strings.Join([]string{
			fmt.Sprintf("Task %s is built · your check passed. Merge it with /marshal merge %s.", id, id),
			fmt.Sprintf("%s is built · your check passed: /marshal merge %s", id, id),
			fmt.Sprintf("%s built · your check passed: /marshal merge %s", id, id),
		}, chatResultFormSep)
	}
	names := strings.Join(ids[:len(ids)-1], ", ") + " and " + ids[len(ids)-1]
	if slices.ContainsFunc(tasks, func(e chatShownTask) bool { return chatCheckNotRun(e.check) }) {
		var full, brief []string
		for _, e := range tasks {
			if chatCheckNotRun(e.check) {
				full = append(full, e.task+": "+e.check+" — "+e.note)
				brief = append(brief, e.task+": check not run — "+e.note)
			} else {
				line := e.task + ": /marshal merge " + e.task
				full = append(full, line)
				brief = append(brief, line)
			}
		}
		return strings.Join([]string{strings.Join(full, " · "), strings.Join(brief, " · ")}, chatResultFormSep)
	}
	cmds := make([]string, len(ids))
	for i, id := range ids {
		cmds[i] = "/marshal merge " + id
	}
	all := strings.Join(cmds, ", then ")
	// The short command shows /marshal merge once and the later tasks by id, so
	// every task is still named.
	short := cmds[0] + ", then " + strings.Join(ids[1:], ", then ")
	if !slices.ContainsFunc(tasks, func(e chatShownTask) bool { return e.check != "your check passed" }) {
		// Every check passed: the line says so.
		return strings.Join([]string{
			fmt.Sprintf("%s are built · your check passed. Merge them one at a time: %s.", names, all),
			fmt.Sprintf("%s are built · your check passed: %s", names, short),
			fmt.Sprintf("%s built · your check passed: %s", names, short),
			"built · your check passed: " + short,
		}, chatResultFormSep)
	}
	return strings.Join([]string{
		fmt.Sprintf("%s are built. Merge them one at a time: %s.", names, all),
		fmt.Sprintf("%s are built: %s", names, short),
		fmt.Sprintf("%s built: %s", names, short),
		"built: " + short,
	}, chatResultFormSep)
}

// stripAdviceCmd is the first command an advice names in brackets.
var stripAdviceCmd = regexp.MustCompile(`\((/marshal [^)]+)\)`)

// chatStripForms gives a refusal line its shorter forms, longest first, joined
// by chatResultFormSep: the strip drops the least important words first. The
// task id, the outcome and the reason stay in every form; the advice is
// shortened to its command ("— not offered · /marshal build order-2"), then
// dropped, before the reason is ever cut. A line that is already in forms, or
// has none to give, comes back as it was.
func chatStripForms(text string) string {
	if strings.Contains(text, chatResultFormSep) {
		return text
	}
	const offered = " — not offered for merge: "
	if head, advice, ok := strings.Cut(text, offered); ok && strings.Contains(head, ": ") {
		forms := []string{text}
		if m := stripAdviceCmd.FindStringSubmatch(advice); m != nil {
			forms = append(forms, head+" — not offered · "+m[1])
		}
		forms = append(forms, head+" — not offered", head)
		return strings.Join(forms, chatResultFormSep)
	}
	if rest, ok := strings.CutPrefix(text, "The build of task "); ok {
		// "The build of task T failed[: reason]. Build it again with /marshal
		// build T.": the reason goes first, then the sentence, and the
		// command stays whole.
		if id, _, ok := strings.Cut(rest, " failed"); ok && !strings.Contains(id, " ") {
			if cmd := "/marshal build " + id; strings.HasSuffix(text, cmd+".") {
				return strings.Join([]string{
					text,
					"The build of task " + id + " failed. Build it again with " + cmd + ".",
					id + " build failed: " + cmd,
				}, chatResultFormSep)
			}
		}
	}
	if id, rest, ok := strings.Cut(text, " not merged: its check failed"); ok && !strings.Contains(id, " ") {
		return strings.Join([]string{text, id + " not merged: check failed" + rest}, chatResultFormSep)
	}
	return text
}

// chatCheckNotRun reports that a check line says the check did not run.
func chatCheckNotRun(check string) bool { return strings.HasPrefix(check, "check not run") }

// chatBuilt reports whether a hand-in belongs in the combined result strip.
// A failed or still-running check has its own result line.
func chatBuilt(t marshal.Task) bool {
	if t.State != marshal.HandedIn || t.DoesNotCompile() != "" || t.BuildNoteLine() != "" {
		return false
	}
	state, _ := t.CheckStatus()
	return state == "" || state == marshal.OwnerCheckPassed || state == marshal.OwnerCheckNotRun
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
	if line.refused {
		state = chatMergeRefusedState
		if p := w.marshalPanel(); commit == "" && p != nil && p.RunID == line.run {
			for _, t := range p.run.Tasks {
				if t.PlanTaskID == line.task {
					commit = t.ResultCommit
				}
			}
		}
	} else if line.failed {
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
	entry := chatShownTask{task: line.task, state: state, commit: commit, check: line.check, note: line.note}
	// Every chat-ordered task of the run that is built and still waiting, even
	// when its own line was cleared when the owner typed.
	var pending []chatShownTask
	if line.built {
		if p := w.marshalPanel(); p != nil && p.RunID == line.run {
			for _, t := range p.run.Tasks {
				if chatBuilt(t) {
					pending = append(pending, chatShownTask{task: t.PlanTaskID, state: t.State, commit: t.ResultCommit, check: t.CheckLine(), note: t.CheckNotRunAction()})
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
	s.shown = chatStripForms(line.text)
	if s.shownBuilt {
		s.shown = s.builtTextLocked()
	}
	s.mu.Unlock()
	go w.kickDock()
}

// builtTextLocked is the line for the built tasks shown; the caller holds s.mu.
func (s *chatResultState) builtTextLocked() string {
	tasks := slices.Clone(s.shownTasks)
	slices.SortFunc(tasks, func(a, b chatShownTask) int { return strings.Compare(a.task, b.task) })
	return builtStripText(tasks)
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
		if line := t.CheckFailedLine(); line != "" {
			return line
		}
		if line := t.CheckNotRunLine(); line != "" {
			return line
		}
		if state, _ := t.CheckStatus(); state == marshal.OwnerCheckRunning {
			return fmt.Sprintf("%s: your check is running on its result.", id)
		}
		if note := t.BuildNoteLine(); note != "" {
			return fmt.Sprintf("Task %s is handed in, but %s. Merge it with /marshal merge %s only if you accept that.", id, note, id)
		}
		if t.CheckPassed() {
			return fmt.Sprintf("Task %s is built · your check passed. Merge it with /marshal merge %s.", id, id)
		}
		// An outcome that was never recorded: nothing is said about the check.
		return fmt.Sprintf("Task %s is built. Merge it with /marshal merge %s.", id, id)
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
	if !marshal.ManualSafeguardsOptional && !strings.Contains(reason, " was not allowed to ") {
		return
	}
	s := &w.chatResults
	s.mu.Lock()
	ordered := s.ordered[chatResultKey(run, task)]
	s.mu.Unlock()
	if !ordered {
		return
	}
	text := chatBuildFailureText(task, reason)
	w.queueChatResult(chatResultLine{run: run, task: task, text: text, at: time.Now(), failed: true, inActivity: true})
}

func chatBuildFailureText(task, reason string) string {
	if strings.Contains(reason, " was not allowed to ") {
		return task + " build failed: " + reason
	}
	if reason = capFeedText(runNoticePart(reason), maxFeedReasonRunes); reason != "" {
		return fmt.Sprintf("The build of task %s failed: %s. Build it again with /marshal build %s.", task, reason, task)
	}
	return fmt.Sprintf("The build of task %s failed. Build it again with /marshal build %s.", task, task)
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
		if shownEntry.state == chatMergeRefusedState {
			// A refused merge leaves the hand-in as it was: its line stays until
			// the hand-in changes or the task is merged, sent back or dropped.
			stale = t.ResultCommit != shownEntry.commit || t.State != marshal.HandedIn && t.State != marshal.Accepted
		}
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
		if shownAt >= 0 && !stale && s.shownBuilt {
			// The check's outcome on the same hand-in moved: a failed or running
			// check leaves the line, any other outcome is refreshed.
			if st, _ := t.CheckStatus(); st == marshal.OwnerCheckFailed || st == marshal.OwnerCheckRunning {
				stale = true
				if st == marshal.OwnerCheckRunning {
					// Put the task back with its new outcome when the check ends.
					if s.recheck == nil {
						s.recheck = map[string]string{}
					}
					s.recheck[key] = t.ResultCommit
				}
			} else if cl := t.CheckLine(); cl != shownEntry.check {
				s.shownTasks[shownAt].check, s.shownTasks[shownAt].note = cl, t.CheckNotRunAction()
				s.shown, s.armed = s.builtTextLocked(), false
				cleared = true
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
		if rc, waiting := s.recheck[key]; waiting {
			st, _ := t.CheckStatus()
			switch {
			case t.State != marshal.HandedIn || t.ResultCommit != rc:
				delete(s.recheck, key)
			case st == marshal.OwnerCheckRunning:
			case chatBuilt(t):
				// The check ended and the task is still built: name it again.
				delete(s.recheck, key)
				// Back into the strip directly (no second chat line), with the
				// outcome the check ended with.
				entry := chatShownTask{task: t.PlanTaskID, state: t.State, commit: t.ResultCommit, check: t.CheckLine(), note: t.CheckNotRunAction()}
				if s.shown != "" && s.shownBuilt && s.shownRun == cur.RunID {
					if j := slices.IndexFunc(s.shownTasks, func(o chatShownTask) bool { return o.task == entry.task }); j >= 0 {
						s.shownTasks[j] = entry
					} else {
						s.shownTasks = append(s.shownTasks, entry)
					}
				} else {
					s.shownTasks, s.shownBuilt, s.shownRun = []chatShownTask{entry}, true, cur.RunID
				}
				s.shown, s.armed = s.builtTextLocked(), false
				cleared = true
			default:
				delete(s.recheck, key)
			}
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
			built := chatBuilt(t)
			fresh = append(fresh, chatResultLine{run: cur.RunID, task: t.PlanTaskID, text: text, at: time.Now(), state: t.State, commit: t.ResultCommit, built: built, check: t.CheckLine(), note: t.CheckNotRunAction()})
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

// A result can wait behind the owner's draft while the run moves on.
// Recheck it before posting so a resolved failure or merge instruction
// cannot reappear after the strip has already cleared it. Every hand-in line
// is true only of the task state and hand-in it was written for, and a merge
// refusal only of the hand-in it refused.
func (line chatResultLine) obsolete(run marshal.Run) bool {
	i := manualTaskIndex(run, line.task)
	if i < 0 {
		return true
	}
	t := run.Tasks[i]
	if line.built {
		return t.ResultCommit != line.commit || !chatBuilt(t)
	}
	if line.refused {
		return t.State != marshal.HandedIn && t.State != marshal.Accepted ||
			line.commit != "" && t.ResultCommit != line.commit
	}
	if line.state != "" && !line.failed {
		return t.State != line.state || t.ResultCommit != line.commit
	}
	if line.failed || line.state == "" {
		// Failed builds and outbox merge returns call for recovery only
		// until another result arrives.
		switch t.State {
		case marshal.HandedIn, marshal.Accepted, marshal.Merged, marshal.Cancelled:
			return true
		}
	}
	return false
}

// current rewrites a waiting hand-in line whose check outcome moved on the
// same hand-in (a running check that has since passed or failed), so it never
// posts an outcome or a merge instruction that is no longer true. ok is false
// when the hand-in no longer has a line of its own.
func (line chatResultLine) current(run marshal.Run) (chatResultLine, bool) {
	i := manualTaskIndex(run, line.task)
	if i < 0 || line.refused || line.failed || line.state != marshal.HandedIn {
		return line, true
	}
	t := run.Tasks[i]
	if t.CheckLine() == line.check {
		return line, true
	}
	text := chatResultText(chatSeen{}, t, false)
	if text == "" {
		return line, false
	}
	line.text, line.built = text, chatBuilt(t)
	line.check, line.note = t.CheckLine(), t.CheckNotRunAction()
	return line, true
}

// stampChatResult binds a merge refusal to the hand-in it refused, read when
// it is queued, not when it is finally posted.
func (w *Workspace) stampChatResult(ctx context.Context, line chatResultLine) chatResultLine {
	if line.commit != "" || w.store == nil || w.runtime == nil {
		return line
	}
	record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), line.run)
	if err != nil {
		return line
	}
	if i := manualTaskIndex(record.Value, line.task); i >= 0 {
		t := record.Value.Tasks[i]
		if t.State == marshal.HandedIn || t.State == marshal.Accepted {
			line.commit = t.ResultCommit
			if line.inActivity && !line.failed {
				// The merge refusal notice of a hand-in that stands.
				line.refused = true
			}
		}
	}
	return line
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
		if p := w.marshalPanel(); p == nil || p.RunID != line.run || time.Since(line.at) > chatResultWait || line.obsolete(p.run) {
			done = true
		} else if fresh, ok := line.current(p.run); !ok {
			done = true
		} else {
			done = w.postChatResult(fresh)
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
		if !line.inActivity {
			w.addNote(line.text, false)
		}
		// The terminal chat: the line goes in the strip Marshal draws for
		// the chat pane (its title), never into the CLI.
		w.setChatResultFor(line)
	}
	if line.failed && !line.refused {
		// Built and merged changes are already in the event feed
		// (taskChangeFeed); the planner reads a failure there too.
		w.recordChatEvents(line.text)
	}
	return true
}
