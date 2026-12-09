package tui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// The "what next?" card. Protocol v2 step 9: when a run closes, the Marshal's
// report stays in the chat, and the Board shows a short card with the runtime
// counts and the one key that resolves it. The card is built from the run
// head alone — these are facts the Board already holds, never the Marshal's
// words. It opens once, when the run the TUI is watching moves to Closed, and
// is remembered by run id so a later Closed publish does not re-open it.

// nextCard shows how many tasks merged when the run closed.
type nextCard struct {
	RunID     string
	Done      int
	Total     int
	Budget    int
	HasBudget bool
	// Unverified: the owner closed a Manual run without the final check
	// (delivery kind manual_unverified), so the card never says verified.
	Unverified bool
	At         time.Time
}

func newNextCard(h boardmodel.RunHead) nextCard {
	card := nextCard{RunID: h.ID, Done: h.Done, Total: h.Total, At: time.Now()}
	if h.TokenLimit > 0 && h.Tokens.Known {
		card.HasBudget = true
		card.Budget = int(math.Round(100 * float64(h.Tokens.Value) / float64(h.TokenLimit)))
	}
	return card
}

func (c nextCard) line() string {
	merged := "verified and merged"
	if c.Unverified {
		merged = "merged (not verified)"
	}
	s := fmt.Sprintf("Done: %d of %s %s.", c.Done, count(c.Total, "task", "tasks"), merged)
	if c.Done < c.Total {
		s += fmt.Sprintf(" Not done: %d.", c.Total-c.Done)
	}
	if c.HasBudget {
		s += fmt.Sprintf(" Budget %d%%.", c.Budget)
	}
	return s
}

// noteRunClosed opens the card when a run the TUI watched moves to Closed. It
// compares the previously published panel with the new one: the card shows
// only on the transition to Closed for the same run. The first publish of an
// already-closed run — a stored run recovered at startup — has no non-closed
// predecessor here, so it shows no card.
func (w *Workspace) noteRunClosed(prev, cur *MarshalPanel) {
	if cur == nil {
		return
	}
	head := cur.Board.Run
	if head.State != marshal.Closed || head.ID == "" {
		return
	}
	if prev == nil || prev.RunID != cur.RunID || prev.Board.Run.State == marshal.Closed {
		return
	}
	// In the default edition's Manual mode the owner closed the run
	// himself and already has its reply: the Board shows the run as done
	// and asks nothing (no "what next?" card on From you, which a live
	// trial read as a decision the owner had not asked about), and nothing
	// is typed into the chat.
	if manualRunClosedQuietly(cur.run) {
		return
	}
	if ownerClosedUndelivered(cur.run) {
		// The owner closed the run without delivering and already has
		// the reply: nothing was delivered, so there is no "what next?"
		// about it; the Marshal is told the truth and asks nothing.
		w.tellMarshalClosedUndelivered(cur)
		return
	}
	w.openNextCard(head, manualUnverifiedDelivery(cur.run))
	w.tellMarshalRunClosed(cur)
}

// ownerClosedUndelivered reports whether the owner closed run without
// delivering it (/marshal close on a waiting or stopped run).
func ownerClosedUndelivered(run marshal.Run) bool {
	return run.DeliveryKind == app.DeliveryNotDelivered
}

// closedUndeliveredNotice is what the Marshal chat is told when the owner
// closed the run without delivering: never "merged to main".
func closedUndeliveredNotice(integration, target string) string {
	if target == "" {
		target = "the target branch"
	}
	return marshalNotePrefix + "The person closed the run without delivering. The merged work stays on the branch " + integration + "; " + target + " was not changed. Do not ask what is next and start nothing; wait for the person's next message."
}

// tellMarshalClosedUndelivered sends closedUndeliveredNotice once per run.
func (w *Workspace) tellMarshalClosedUndelivered(cur *MarshalPanel) {
	head := cur.Board.Run
	w.next.mu.Lock()
	if w.next.toldFor == head.ID {
		w.next.mu.Unlock()
		return
	}
	w.next.toldFor = head.ID
	w.next.mu.Unlock()
	if w.sayPane() == "" && !w.nativeChatActive() {
		return
	}
	text := closedUndeliveredNotice(app.IntegrationBranch(cur.RunID, cur.run), strings.TrimPrefix(cur.run.TargetRef, "refs/heads/"))
	ctx := w.workers.context()
	w.startBackground(ctx, func(context.Context) {
		w.noticeToMarshal(ctx, text)
	})
}

// manualRunClosedQuietly reports whether a closed run opens no "what next?"
// card and sends the chat no notice: a Manual run in the default edition.
func manualRunClosedQuietly(run marshal.Run) bool {
	return marshal.ManualSafeguardsOptional && run.Settings.EffectiveWorkMode() == marshal.WorkModeManual
}

// manualUnverifiedDelivery reports whether a run was closed without the
// final check (Manual, default edition).
func manualUnverifiedDelivery(run marshal.Run) bool {
	return run.DeliveryKind == "manual_unverified"
}

// marshalNotePrefix opens every message MARSHAL itself types into the
// Marshal chat. Neither Codex nor Claude Code accepts a system or developer
// message into a running interactive session (Codex's `queue` and the typed
// prompt are both user turns; Claude Code hooks add context only to a turn
// the person starts), so a notice is a user turn the CLI prints as typed.
// The prefix tells a person glancing at the chat, and the model (the
// protocol says so), that the note is MARSHAL's, not theirs.
const marshalNotePrefix = "[Marshal] "

// runClosedNoticeFor describes a delivery that may have skipped
// the final check: such work is never called verified.
func runClosedNoticeFor(done, total int, targetRef string, unverified bool) string {
	merged := "verified and merged"
	if unverified {
		merged = "merged without the final check"
	}
	if branch := strings.TrimPrefix(strings.TrimSpace(targetRef), "refs/heads/"); branch != "" {
		merged += " to " + branch
	}
	return fmt.Sprintf(marshalNotePrefix+"The run closed: %d of %s %s. Tell the person briefly what was delivered and ask what is next; start nothing until they answer.", done, count(total, "task", "tasks"), merged)
}

// tellMarshalRunClosed sends the run-closed notice once per run, only when
// a Marshal chat is open (the what-next card covers the rest) and never for
// a run whose execution stopped with an error. It goes through the runtime
// notice path, off the caller's locks; marshalPublish calls this under the
// session lock. The delivery waits for the chat's idle prompt and, when the
// chat stays busy past sayGiveUp, Activity says it was not sent.
func (w *Workspace) tellMarshalRunClosed(cur *MarshalPanel) {
	if cur.Stopped {
		return
	}
	head := cur.Board.Run
	w.next.mu.Lock()
	if w.next.toldFor == head.ID {
		w.next.mu.Unlock()
		return
	}
	w.next.toldFor = head.ID
	w.next.mu.Unlock()
	if w.sayPane() == "" && !w.nativeChatActive() {
		return
	}
	text := runClosedNoticeFor(head.Done, head.Total, cur.run.TargetRef, manualUnverifiedDelivery(cur.run))
	// The notice is handed the workspace's own context, not this short
	// task's: the task ends as soon as the notice is queued, and its
	// context ending then stopped the delivery before the chat got it.
	ctx := w.workers.context()
	w.startBackground(ctx, func(context.Context) {
		w.noticeToMarshal(ctx, text)
	})
}

// openNext shows the card for the run, once per run id: after the owner
// resolves it with n, a later Closed publish for the same run does not
// re-open it.
func (w *Workspace) openNext(head boardmodel.RunHead) {
	w.openNextCard(head, false)
}

// openNextCard is openNext for a run that may have been delivered without
// the final check.
func (w *Workspace) openNextCard(head boardmodel.RunHead, unverified bool) {
	card := newNextCard(head)
	card.Unverified = unverified
	w.next.mu.Lock()
	if w.next.shownFor == head.ID {
		w.next.mu.Unlock()
		return
	}
	w.next.card = &card
	w.next.shownFor = head.ID
	w.next.mu.Unlock()
	w.requestRepaint()
}

// currentNext is the open card, nil for none.
func (w *Workspace) currentNext() *nextCard {
	w.next.mu.Lock()
	card := w.next.card
	w.next.mu.Unlock()
	if card != nil {
		// A card re-opened for a run the next goal took over from (after
		// a restart, say) is history, not an ask.
		if mark := w.nextGoalMark(); mark != nil && mark.afterRun == card.RunID {
			return nil
		}
	}
	return card
}

// clearNext closes the open card. The run id it was shown for is remembered,
// so the card does not re-open for that run.
func (w *Workspace) clearNext() {
	w.next.mu.Lock()
	w.next.card = nil
	w.next.mu.Unlock()
	w.requestRepaint()
}

// handleNextKey is the card's keys on the Board, taken before the gate keys
// while the card is open: n focuses the Marshal chat for the next goal (as m
// does) and closes the card; d opens the Web Board and leaves the card up;
// q is the normal quit (it asks first while work runs). The owner types the next goal; nothing auto-starts.
func (w *Workspace) handleNextKey(event KeyEvent) bool {
	if w.currentNext() == nil {
		return false
	}
	if event.Type == KeyEnter || isRune(event, 'n') || isRune(event, 'y') {
		w.clickNext("n")
		return true
	}
	if event.Type != KeyRune {
		return false
	}
	switch event.Rune {
	case 'd':
		w.openWebBoardKey()
		return true
	case 'q':
		w.settleKey(event, func() { w.requestQuitKey(context.Background(), event) })
		return true
	}
	return false
}

// clickNext is a click on one of the card's buttons: the same effect as its
// key.
func (w *Workspace) clickNext(id string) {
	switch id {
	case "n":
		w.clearNext()
		w.openChatFromBoard(w.workers.context())
	case "d":
		w.openWebBoardKey()
	case "q":
		w.requestQuit(context.Background())
	}
}

// requestExit asks the workspace to exit, as /quit does.
func (w *Workspace) requestExit() {
	// The chat's open submissions (a proposed revision) wait for the next
	// start; keep its lease before anything is torn down.
	w.keepChatLeaseForRestart()
	w.mu.Lock()
	w.exitRequested = true
	w.mu.Unlock()
}

// nextCount is 1 while the card is open, for the inbox's counts.
func (v boardVisual) nextCount() int {
	if v.next != nil {
		return 1
	}
	return 0
}
