package tui

import (
	"context"
	"fmt"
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
- The owner can type /marshal commands (/marshal merge <task>, /marshal build <task>, /marshal return <task> <reason>, /marshal review <task>, /marshal check, /marshal close and the rest) in this chat: the line runs as the Board command. Never tell him to go to the Board to type one; tell him the command to type in this chat.
- When a task the owner ordered in this chat is built, fails or is merged, MARSHAL posts one short result line itself: the docked chat shows it, and the Board shows it with the terminal chat. Do not repeat it and do not tell him that results will not appear or that he must ask you. When he asks how a task went, call marshal_status or task_get and answer from it; marshal_status also hands you these lines.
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
func chatResultText(old chatSeen, t marshal.Task) string {
	id := t.PlanTaskID
	switch t.State {
	case marshal.HandedIn:
		// A new hand-in of the same task (a rebuild) is a new result.
		if old.state == marshal.HandedIn && old.commit == t.ResultCommit {
			return ""
		}
		return fmt.Sprintf("Task %s is built. Merge it with /marshal merge %s.", id, id)
	case marshal.Merged:
		if old.state != marshal.Merged {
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
	s.mu.Lock()
	if s.seen == nil {
		s.seen = map[string]chatSeen{}
	}
	for _, t := range cur.run.Tasks {
		key := chatResultKey(cur.RunID, t.PlanTaskID)
		last, known := s.seen[key]
		s.seen[key] = chatSeen{state: t.State, commit: t.ResultCommit}
		if !known || !s.ordered[key] || prev == nil || prev.RunID != cur.RunID {
			continue
		}
		if text := chatResultText(last, t); text != "" {
			fresh = append(fresh, chatResultLine{run: cur.RunID, task: t.PlanTaskID, text: text, at: time.Now()})
		}
	}
	s.mu.Unlock()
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
	}
	if line.failed {
		// Built and merged changes are already in the event feed
		// (taskChangeFeed); the planner reads a failure there too.
		w.recordChatEvents(line.text)
	}
	return true
}
