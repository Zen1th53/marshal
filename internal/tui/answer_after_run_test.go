package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// A window of the background Marshal hears of the run a moment after the answer
// to its own command. The answer stays until it has stood long enough. In the
// window that owns the run a later note takes its place at once.
func TestAnswerStaysWhenTheRunFollowsIt(t *testing.T) {
	const answer = "Final check passed.\nNothing else waits."
	pair := attachedWindows(t)
	window, _ := pair.open(true)
	own, _ := receiptTestWorkspace(t, "own-window")
	t.Cleanup(own.Close)
	for _, tc := range []struct {
		name  string
		w     *Workspace
		stays bool
	}{{"attached window", window, true}, {"own window", own, false}} {
		t.Run(tc.name, func(t *testing.T) {
			w := tc.w
			w.screen, w.homeBoard = NewScreen(nil), false
			panel := func(note string) {
				w.mu.Lock()
				w.state.Marshal = newMarshalPanel("RUN-answer", "codex", marshal.Run{State: marshal.Reviewing, PlanID: "PLAN-1", PlanVersion: 1, Settings: marshal.DefaultSettings()}, note)
				w.mu.Unlock()
			}
			paint := func() {
				w.boardFrameVitals(w.GetUIState(), w.theme, nil, 120, 40, false)
			}
			panel("before")
			paint()
			w.mu.Lock()
			w.state.LastOutput, w.answer, w.answerIsError = answer, answer, false
			w.outputSeq.Add(1)
			w.mu.Unlock()
			paint()
			if w.boardAnswerText() != answer {
				t.Fatalf("the answer is not open: %q", w.boardAnswerText())
			}
			panel("the run changed")
			paint()
			if open := w.boardAnswerText() == answer; open != tc.stays {
				t.Fatalf("the answer is open: %v, want %v", open, tc.stays)
			}
			w.boardUI.outAt = w.boardUI.outAt.Add(-2 * transientAnswerFor)
			paint()
			if open := w.boardAnswerText(); open != "" {
				t.Errorf("the note never takes the place of the answer: %q", open)
			}
		})
	}
}

// The refusals that name the way this edition has are shown whole, also when
// they come from the host as text with more around them.
func TestAmendedPlanRefusalsAreShownWhole(t *testing.T) {
	for command, refusal := range map[string]string{"/marshal drop order-1": app.DropNeedsAmendedPlan, "/marshal edit order-1 --check true": app.EditNeedsAmendedPlan} {
		want := strings.ToUpper(refusal[:1]) + refusal[1:]
		for _, err := range []error{errors.New(refusal), fmt.Errorf("invalid input: %s (request 12)", refusal)} {
			if got := plainCommandError(command, err); got != want {
				t.Errorf("%v is shown as %q", err, got)
			}
		}
	}
}

// "Save the goal: … then build it" says what was saved under the owner's own
// message, wherever that was written, and once.
func TestGoalNoteStandsBelowItsMessage(t *testing.T) {
	for name, send := range manualOrderEntries {
		t.Run(name, func(t *testing.T) {
			w, tr := manualChatWorkspace(t)
			send(t, w, goalWithOrders)
			waitUntil(t, "the message at the Marshal chat", func() bool { return tr.count() > 0 })
			message, notes := -1, []int(nil)
			w.chat.mu.Lock()
			entries := w.chat.view.Entries()
			w.chat.mu.Unlock()
			for i, e := range entries {
				switch {
				case e.Role == chat.You && strings.Contains(e.Text, "tide.py"):
					message = i
				case e.Role == chat.Note && strings.HasPrefix(e.Text, "Goal saved: "):
					notes = append(notes, i)
				}
			}
			if message < 0 || len(notes) != 1 || notes[0] < message {
				t.Fatalf("message at %d, notes at %v: %+v", message, notes, entries)
			}
			if text := entries[notes[0]].Text; !strings.Contains(text, "Only the goal was saved.") {
				t.Errorf("the note says %q", text)
			}
		})
	}
}
