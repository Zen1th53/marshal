package tui

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// Which of Marshal's own notes cost the Marshal a turn. Every turn makes its
// model read the whole conversation again, so a note starts one only when the
// Marshal has something to do about it: a note that only informs goes in the
// inbox, a note whose matter was settled while it waited is not sent, and notes
// that wait together go as one message.

// noteTurnBytes bounds a message made of several notes.
const noteTurnBytes = 16 << 10

// notesTogether is one turn for the notes at the head of the queue, which first
// is the oldest of, and the notes in it. A message of the owner ends them, and
// so does a notice that is bound to a request. Settled notes stay out of the
// turn; the queue drops them when they come up.
func (w *Workspace) notesTogether(first sayItem) ([]sayItem, chattransport.Turn) {
	if !first.plainNote() {
		return []sayItem{first}, first.turn
	}
	w.say.mu.Lock()
	waiting := append([]sayItem(nil), w.say.pending...)
	w.say.mu.Unlock()
	notes, size := []sayItem{first}, len(first.turn.Text)
	texts := []string{first.turn.Text}
	for _, item := range waiting {
		if item.id == first.id {
			continue
		}
		if !item.plainNote() {
			break
		}
		if item.settled != nil && item.settled() {
			continue
		}
		if size += len(item.turn.Text) + 2; size > noteTurnBytes {
			break
		}
		notes, texts = append(notes, item), append(texts, item.turn.Text)
	}
	if len(notes) == 1 {
		return notes, first.turn
	}
	turn := chattransport.NewTurn(strings.Join(texts, "\n\n"))
	turn.Owner = false
	return notes, turn
}

func (i sayItem) plainNote() bool {
	return !i.turn.Owner && i.delivery == nil && strings.HasPrefix(i.turn.Text, marshalNotePrefix)
}

// draftCount counts the plan drafts that Marshal took from the Marshal.
type draftCount struct{ taken atomic.Int64 }

// takeMarshalDraft is consumeMarshalDraft for a draft the Marshal published. It
// counts before the draft goes, so untilNextDraft never misses it.
func (w *Workspace) takeMarshalDraft(root string) ([]byte, bool, error) {
	if marshalDraftReady(root) {
		w.drafts.taken.Add(1)
	}
	return consumeMarshalDraft(root)
}

// untilNextDraft reports, each time it is asked, whether the Marshal has
// published a plan draft since now. A note about the plan before it is settled
// then: when that draft is refused too, the refusal is a note of its own.
func (w *Workspace) untilNextDraft() func() bool {
	root, seen := w.providerRoot(), w.drafts.taken.Load()
	return func() bool { return marshalDraftReady(root) || w.drafts.taken.Load() != seen }
}

// planningGoesOn reports whether what autoPlanNotice asks for is done or cannot
// be done yet: a requirements card that came after the Goal waits for the owner,
// whose answer is a message of its own, or the plan and an architecture came in
// the same turn as the Goal.
func (w *Workspace) planningGoesOn(goalAt time.Time, drafted func() bool) bool {
	if card := w.currentReq(); card != nil && card.At.After(goalAt) {
		return true
	}
	return drafted() && w.architectureSubmitted()
}

// runGoesOn reports whether an Auto run is being carried out: Marshal builds,
// reviews and delivers without the Marshal, also after the owner's Accept.
func (w *Workspace) runGoesOn() bool {
	p := w.marshalPanel()
	return p != nil && p.run.Pause == nil && runCarriedOut(p.run.State) && p.run.Settings.EffectiveWorkMode() != marshal.WorkModeManual
}

// noteRunStarted tells the owner in Activity, and the Marshal in its inbox, that
// the tasks began. There is nothing for the Marshal to do about it.
func (w *Workspace) noteRunStarted(total int) {
	w.RecordActivity("The run started: " + countQueued(total) + " for workers.")
	view, err := openMarshalInbox(w.workDir)
	if err == nil {
		err = view.write(fmt.Sprintf("## runtime · %s · run started\n\n%s\n", time.Now().UTC().Format(time.RFC3339), runStartedNotice(total)))
	}
	if err != nil {
		w.logTUIError("tell the Marshal that the run started", err)
		return
	}
	_ = view.trim()
}
