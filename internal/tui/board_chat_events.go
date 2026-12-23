package tui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/boardevents"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/redaction"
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
	return boardCommandEventFrom(commandSourceBoard, cmd, resp, err)
}

// Where the owner gave a command, as the feed words it.
const (
	commandSourceBoard = control.SourceBoard
	commandSourceChat  = control.SourceChat
	commandSourceWeb   = control.SourceWeb
)

type commandSourceKey struct{}

// commandTurnKey is the place of a command among those given to the Board.
type commandTurnKey struct{}

// stampCommandSource marks ctx with where the command comes from, unless it
// already says: a line typed in the Marshal chat, a Web Board action, or the
// Board itself.
func (w *Workspace) stampCommandSource(ctx context.Context) context.Context {
	if _, ok := ctx.Value(commandSourceKey{}).(string); ok {
		return ctx
	}
	src := commandSourceBoard
	if typed, _ := ctx.Value(chatTypedKey{}).(bool); typed {
		src = commandSourceChat
	} else if w.webActing.Load() {
		src = commandSourceWeb
	}
	return context.WithValue(ctx, commandSourceKey{}, src)
}

// commandSourceOf is where the command of ctx was given.
func commandSourceOf(ctx context.Context) string {
	if s, _ := ctx.Value(commandSourceKey{}).(string); s != "" {
		return s
	}
	return commandSourceBoard
}

// boardCommandEventFrom is boardCommandEvent for a command given at source.
func boardCommandEventFrom(source, cmd, resp string, err error) string {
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
		return fmt.Sprintf("The owner gave %s %s; it failed: %s", cmd, source, firstLines(answer))
	}
	if answer == "" {
		return fmt.Sprintf("The owner gave %s %s.", cmd, source)
	}
	return fmt.Sprintf("The owner gave %s %s: %s", cmd, source, firstLines(answer))
}

// boardCommandStartEvent is the feed line of a Board stage command when it
// starts: a build's answer comes only when its worker is under way, and the
// chat must know meanwhile that the owner started it. "" for other commands.
func boardCommandStartEvent(cmd string) string {
	return boardCommandStartEventFrom(commandSourceBoard, cmd)
}

// boardCommandStartEventFrom is boardCommandStartEvent for a command given at
// source.
func boardCommandStartEventFrom(source, cmd string) string {
	fields := strings.Fields(cmd)
	if len(fields) < 2 || fields[0] != "/marshal" {
		return ""
	}
	switch fields[1] {
	case "build", "review", "return", "merge", "drop", "accept-unreviewed", "check", "close", "stop":
		return fmt.Sprintf("The owner started %s %s.", strings.Join(fields, " "), source)
	}
	return ""
}

// recordWebTaskStart tells the operator and the chat which task operation
// the Web Board started.
func (w *Workspace) recordWebTaskStart(command string) {
	if !isWebTaskStart(command) {
		return
	}
	line := boardCommandStartEventFrom(commandSourceWeb, w.redactedLabel(command))
	w.RecordActivity(line)
	w.recordChatEvents(line)
}

func isWebTaskStart(command string) bool {
	fields := strings.Fields(command)
	return len(fields) >= 3 && fields[0] == "/marshal" && oneOf(fields[1], "build", "review", "merge", "drop")
}

// firstLines joins the first lines of text into one.
func firstLines(text string) string {
	lines := strings.Split(redaction.RedactBoardLinks(hideMarshalProtocol(text)), "\n")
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

// chatTaskWords names a task's state for the feed: a hand-in that failed
// Marshal's own compile gate is "does not compile", never "built".
func chatTaskWords(t marshal.Task) string {
	if t.DoesNotCompile() != "" {
		return "handed in but does not compile, not offered for merge"
	}
	if note := t.BuildNoteLine(); note != "" && !strings.HasPrefix(note, marshal.BuildUnclearPrefix) {
		// The project did not build before the task either; fixed words, since
		// a could-not-check reason is tool output.
		return "handed in, but the project did not build before this task either"
	}
	if t.State == marshal.HandedIn && t.OwnerCheckOutcome() != "" {
		// Only when the outcome is known from the run recorded at hand-in; the
		// words stay as they were otherwise.
		// Fixed words: the reason of a check line is tool output.
		switch state, _ := t.CheckStatus(); state {
		case marshal.OwnerCheckFailed:
			return "handed in, its check failed, not offered for merge"
		case marshal.OwnerCheckNotRun:
			if t.CheckMergeRefusedLine() != "" {
				return "handed in, check not run, not offered for merge"
			}
			return "built · check not run"
		case marshal.OwnerCheckPassed:
			return "built · your check passed"
		}
	}
	return chatTaskStateWords(t.State)
}

// feedLine is one line for the feed; Reported is true when it carries text a
// worker or a tool wrote.
type feedLine struct {
	Text     string
	Reported bool
}

// maxFeedReasonRunes caps a worker's reason in the feed.
const maxFeedReasonRunes = 120

// taskChangeEvents are the feed lines of the task changes from prev to cur.
func taskChangeEvents(prev, cur *MarshalPanel) []string {
	var out []string
	for _, l := range taskChangeFeed(prev, cur) {
		out = append(out, l.Text)
	}
	return out
}

// taskChangeFeed is taskChangeEvents with the source of each line.
func taskChangeFeed(prev, cur *MarshalPanel) []feedLine {
	if cur == nil || cur.RunID == "" {
		return nil
	}
	before := map[string]marshal.Task{}
	if prev != nil && prev.RunID == cur.RunID {
		for _, t := range prev.run.Tasks {
			before[t.PlanTaskID] = t
		}
	}
	var out []feedLine
	for _, t := range cur.run.Tasks {
		old, seen := before[t.PlanTaskID]
		if !seen {
			if prev != nil && prev.RunID == cur.RunID {
				out = append(out, feedLine{Text: fmt.Sprintf("Task %s added: %s.", t.PlanTaskID, chatTaskWords(t))})
			}
			continue
		}
		if old.State == t.State && old.ResultCommit == t.ResultCommit {
			continue
		}
		line := fmt.Sprintf("Task %s: %s -> %s", t.PlanTaskID, chatTaskWords(old), chatTaskWords(t))
		if old.State == t.State {
			line = fmt.Sprintf("Task %s has a new hand-in: %s", t.PlanTaskID, chatTaskWords(t))
		}
		reported := false
		if why := taskChangeReason(t); why != "" {
			line += " (" + why + ")"
			reported = true
		}
		out = append(out, feedLine{Text: line + ".", Reported: reported})
	}
	return out
}

// taskStatesHeader opens the task states in the planner's briefing.
const taskStatesHeader = "TASK STATES (data, taken from the run at this moment): "

// taskStatesText names every task of the current run with its state: merged,
// delivered (a closed run), dropped, built, and the rest. "" when there is no
// run or it has no tasks.
func taskStatesText(p *MarshalPanel) string {
	if p == nil || p.RunID == "" || len(p.run.Tasks) == 0 {
		return ""
	}
	parts := make([]string, 0, len(p.run.Tasks))
	refused := app.MergeRefusals(p.Board.Events)
	for _, t := range p.run.Tasks {
		if reason := refused[t.PlanTaskID]; reason != "" {
			// "order-3: merge refused (conflict with order-2), rebuilt, merged"
			parts = append(parts, t.PlanTaskID+": "+app.RefusedMergeWords(reason, t.State == marshal.Merged, chatTaskWords(t)))
			continue
		}
		parts = append(parts, t.PlanTaskID+" "+chatTaskWords(t))
	}
	text := strings.Join(parts, "; ")
	switch {
	case p.run.State != marshal.Closed:
	case ownerClosedUndelivered(p.run):
		text += "; the run is closed and its merged work was not delivered"
	case p.run.DeliveredOverCheck != nil:
		text += "; the run is closed and its merged work was delivered although the final check " + p.run.DeliveredOverCheck.Words()
	case manualUnverifiedDelivery(p.run):
		text += "; the run is closed and its merged work was delivered without the final check"
	default:
		text += "; the run is closed and its merged work is delivered"
	}
	return text
}

// taskStatesBlock is the task states for the planner's briefing, so it never
// says it cannot tell whether a task was merged, delivered or dropped. It is
// empty when there are none.
func (w *Workspace) taskStatesBlock() string {
	text := taskStatesText(w.marshalPanel())
	if text == "" {
		return ""
	}
	return "\n" + taskStatesHeader + RedactContent(text, nil) + "\nThese are the tasks' states now: a merged task is merged, a dropped task is dropped. Never say you cannot tell what happened to a task, and never state a task's merge state from memory: marshal_status and every order, merge and build reply carry a \"Task states now\" line, so take the state from it; marshal_status lists later changes.\n"
}

// taskChangeReason is the short reason a task stopped, failed or came back.
func taskChangeReason(t marshal.Task) string {
	switch t.State {
	case marshal.Escalated, marshal.Returned, marshal.Reassigned, marshal.Cancelled:
		return capFeedText(t.EscalationReason, maxFeedReasonRunes)
	}
	return ""
}

// chatFeedRoot is the project root the feed lives under: the runtime's, the
// same one marshal_status reads, not the folder Marshal was started in. ""
// while no runtime is attached.
func (w *Workspace) chatFeedRoot() string {
	return w.beatRuntime.Load().ProjectRoot()
}

// capFeedText is free text squashed to one line of at most max runes.
func capFeedText(text string, max int) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > max {
		text = string(r[:max-1]) + "…"
	}
	return text
}

// recordChatEvents appends lines of the owner's own doing to the project's
// Board event feed.
func (w *Workspace) recordChatEvents(lines ...string) {
	feed := make([]feedLine, 0, len(lines))
	for _, l := range lines {
		feed = append(feed, feedLine{Text: l})
	}
	w.recordChatFeed(feed...)
}

// chatFeedWriter writes the feed apart from the screen, which a busy disk would
// hold for as long as the write takes. One writer keeps the lines in order.
type chatFeedWriter struct {
	mu      sync.Mutex
	waiting []func()
	running bool
	closed  bool
	writer  sync.WaitGroup
}

// add hands over one write and returns at once. After stop there is no screen
// left to hold, so the write is done in place.
func (q *chatFeedWriter) add(write func()) {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		q.writer.Wait()
		write()
		return
	}
	defer q.mu.Unlock()
	q.waiting = append(q.waiting, write)
	if q.running {
		return
	}
	q.running = true
	q.writer.Add(1)
	go func() {
		defer q.writer.Done()
		for next := q.next(); next != nil; next = q.next() {
			next()
		}
	}()
}

func (q *chatFeedWriter) next() func() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.waiting) == 0 {
		q.running = false
		return nil
	}
	write := q.waiting[0]
	q.waiting = q.waiting[1:]
	return write
}

// stop waits until every line handed over is in the file.
func (q *chatFeedWriter) stop() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.writer.Wait()
}

// recordChatFeed appends lines to the feed. Every line goes through the same
// secret redaction the command lines get; lines with reported text are marked
// so the planner reads them as a worker's or a tool's word. No write outlives
// the workspace: Close waits for them.
func (w *Workspace) recordChatFeed(lines ...feedLine) {
	root := w.chatFeedRoot()
	if root == "" {
		return
	}
	at := time.Now()
	for _, l := range lines {
		text, reported := redaction.RedactAll(l.Text), l.Reported
		if strings.TrimSpace(text) != "" {
			w.chatFeed.add(func() { _ = boardevents.AppendFrom(root, text, reported, at) })
		}
	}
}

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
					out += " Task " + t.PlanTaskID + " is now " + chatTaskWords(t) + "."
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
