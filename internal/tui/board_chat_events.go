package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/boardevents"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// The Marshal chat does not see the Board. Without this feed it told the
// owner things that were false: that the run moved by itself, that he never
// ordered a step he typed on the Board, that an order was rejected (dogfood
// D7, D9, D15, D19). Every command the owner gives on the Board, with its
// answer, and every task state change goes to the feed as one line; the
// Marshal chat's marshal_status hands it the lines it has not seen
// (internal/boardevents). Nothing is typed into the chat: the planner reads
// them on its next look, so a running turn is never interrupted.

// boardCommandEvent is the feed line of a command the owner gave on the Board.
func boardCommandEvent(cmd, resp string, err error) string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return ""
	}
	answer := strings.TrimSpace(resp)
	if err != nil {
		answer = strings.TrimSpace(plainCommandError(cmd, err))
		if r := strings.TrimSpace(resp); r != "" {
			answer = r + " " + answer
		}
		return fmt.Sprintf("The owner gave %s on the Board; it failed: %s", cmd, firstLines(answer))
	}
	if answer == "" {
		return fmt.Sprintf("The owner gave %s on the Board.", cmd)
	}
	return fmt.Sprintf("The owner gave %s on the Board: %s", cmd, firstLines(answer))
}

// boardCommandStartEvent is the feed line of a Board stage command when it
// starts: a build's answer comes only when its worker is under way, and the
// chat must know meanwhile that the owner started it. "" for other commands.
func boardCommandStartEvent(cmd string) string {
	fields := strings.Fields(cmd)
	if len(fields) < 2 || fields[0] != "/marshal" {
		return ""
	}
	switch fields[1] {
	case "build", "review", "return", "merge", "drop", "accept-unreviewed", "check", "close", "stop":
		return fmt.Sprintf("The owner started %s on the Board.", strings.Join(fields, " "))
	}
	return ""
}

// firstLines joins the first lines of text into one.
func firstLines(text string) string {
	lines := strings.Split(hideMarshalProtocol(text), "\n")
	if len(lines) > 3 {
		lines = lines[:3]
	}
	return boardevents.OneLine(strings.Join(lines, " "))
}

// chatTaskStateWords names a task state for the feed.
func chatTaskStateWords(s marshal.TaskState) string {
	switch s {
	case marshal.Queued:
		return "not built"
	case marshal.Dispatched:
		return "building"
	case marshal.HandedIn:
		return "built, its hand-in waits for review or merge"
	case marshal.Accepted:
		return "accepted by review"
	case marshal.Returned:
		return "returned for rework"
	case marshal.Reassigned:
		return "reassigned"
	case marshal.Escalated:
		return "stopped, waits for the owner"
	case marshal.Merged:
		return "merged"
	case marshal.Cancelled:
		return "dropped"
	}
	return string(s)
}

// taskChangeEvents are the feed lines of the task changes from prev to cur.
func taskChangeEvents(prev, cur *MarshalPanel) []string {
	if cur == nil || cur.RunID == "" {
		return nil
	}
	before := map[string]marshal.Task{}
	if prev != nil && prev.RunID == cur.RunID {
		for _, t := range prev.run.Tasks {
			before[t.PlanTaskID] = t
		}
	}
	var out []string
	for _, t := range cur.run.Tasks {
		old, seen := before[t.PlanTaskID]
		if !seen {
			if prev != nil && prev.RunID == cur.RunID {
				out = append(out, fmt.Sprintf("Task %s added: %s.", t.PlanTaskID, chatTaskStateWords(t.State)))
			}
			continue
		}
		if old.State == t.State && old.ResultCommit == t.ResultCommit {
			continue
		}
		line := fmt.Sprintf("Task %s: %s -> %s", t.PlanTaskID, chatTaskStateWords(old.State), chatTaskStateWords(t.State))
		if old.State == t.State {
			line = fmt.Sprintf("Task %s has a new hand-in: %s", t.PlanTaskID, chatTaskStateWords(t.State))
		}
		if why := taskChangeReason(t); why != "" {
			line += " (" + why + ")"
		}
		out = append(out, line+".")
	}
	return out
}

// taskChangeReason is the short reason a task stopped, failed or came back.
func taskChangeReason(t marshal.Task) string {
	switch t.State {
	case marshal.Escalated, marshal.Returned, marshal.Reassigned, marshal.Cancelled:
		return strings.TrimSpace(t.EscalationReason)
	}
	return ""
}

// chatFeedRoot is the project root the feed lives under: the runtime's, the
// same one marshal_status reads, not the folder Marshal was started in. ""
// while no runtime is attached.
func (w *Workspace) chatFeedRoot() string {
	return w.beatRuntime.Load().ProjectRoot()
}

// recordChatEvents appends lines to the project's Board event feed. The
// write is one short append, done in place so no write outlives the
// workspace.
func (w *Workspace) recordChatEvents(lines ...string) {
	root := w.chatFeedRoot()
	if root == "" {
		return
	}
	at := time.Now()
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			_ = boardevents.Append(root, l, at)
		}
	}
}

// waitChatEvents is kept for tests: the feed is written in place.
func waitChatEvents() {}

// emptyCommandAnswer is the answer of a Board command that finished without
// one: every command answers (a /marshal merge that ended without a word
// left the owner guessing, dogfood D26, D27). For a task command it states
// the task's state now. The caller holds w.mu.
func (w *Workspace) emptyCommandAnswer(cmd string) string {
	fields := strings.Fields(cmd)
	if len(fields) < 2 || fields[0] != "/marshal" {
		return ""
	}
	out := strings.Join(fields, " ") + " finished."
	if len(fields) >= 3 {
		if p := w.state.Marshal; p != nil {
			for _, t := range p.run.Tasks {
				if t.PlanTaskID == fields[2] {
					out += " Task " + t.PlanTaskID + " is now " + chatTaskStateWords(t.State) + "."
					if t.EscalationReason != "" {
						out += " " + t.EscalationReason
					}
					out += " r then Enter on its row shows its card."
				}
			}
		}
	}
	return out
}
