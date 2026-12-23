package tui

import (
	"context"
	"slices"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// journalTurn is the times of the newest turn. One that a notice of Marshal
// started begins with its first words, as in the journal.
// Its start and end are those of the host's journal. The first words are not:
// the journal has streamed text only in parts, which come later, so they are
// known only from the host's facts.
type journalTurn struct {
	id    string
	times vm.TurnTime
}

func (t *journalTurn) follow(r control.JournalRecord) {
	id, kind := string(r.Turn), chattransport.EventKind(r.Kind)
	switch {
	case r.Own: // no agent works on it
	case vm.ThreadState(r.State) == vm.ThreadRunning:
		*t = journalTurn{id: id, times: vm.TurnTime{StartedAt: r.At}}
	case id == "" || id != t.id:
	case r.State != "":
		// The message was not sent, or nobody saw how the turn ended. This
		// record can be from hours later, after a restart.
		*t = journalTurn{}
	case kind == chattransport.EventResult || kind == chattransport.EventExit:
		if t.times.EndedAt.IsZero() {
			t.times.EndedAt = r.At
		}
	}
}

// know keeps the time of the first words, because the facts are soon those of
// another turn, which can be one that Marshal started.
func (t *journalTurn) know(facts *control.SessionFacts) (changed bool) {
	if facts == nil || facts.Turn == nil || t.id == "" || string(facts.Turn.ID) != t.id || t.times.FirstWords != nil {
		return false
	}
	start, first := facts.Turn.StartedAt, facts.Turn.FirstWordsAt
	if start == nil || first == nil || start.IsZero() || first.Before(*start) {
		return false
	}
	took := first.Sub(*start)
	t.times.FirstWords = &took
	return true
}

// chatTurnTime is the times of the newest turn in the open Marshal chat; nil
// when they are not known, also for a chat that the host does not keep.
func (w *Workspace) chatTurnTime() *vm.TurnTime {
	log := w.followedThread()
	if log == nil {
		return nil
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	if log.turn.id == "" {
		return nil
	}
	times := log.turn.times
	if times.EndedAt.IsZero() && w.attachedWindow() && w.attached.gone() {
		return nil // whether the turn still runs is not known without the host
	}
	return &times
}

// hostedConversation is the host's ID of the conversation that tr shows, "" for
// a chat that the host does not keep.
func hostedConversation(tr chattransport.Transport) string {
	if d, ok := tr.(*chattransport.Durable); ok {
		tr = d.Transport
	}
	if hosted, ok := tr.(hostedChat); ok {
		return hosted.ConversationID()
	}
	return ""
}

// followedThread is the open chat's conversation as attachNativeChat began to
// follow it. Collecting the Board only looks; it starts no reader.
func (w *Workspace) followedThread() *consoleThreadLog {
	w.chat.mu.Lock()
	tr := w.chat.tr
	w.chat.mu.Unlock()
	id := hostedConversation(tr)
	if id == "" {
		return nil
	}
	consoleJournals.Lock()
	defer consoleJournals.Unlock()
	if j := consoleJournals.by[w]; j != nil && j.id == id {
		return j.log
	}
	return nil
}

// refreshConsoleEvidence runs on the terminal's beat and reports whether the
// screen has to be painted.
func (w *Workspace) refreshConsoleEvidence(ctx context.Context) bool {
	return w.sampleConsoleEvidence(ctx) || w.consoleTurnRuns()
}

// Both the thread and the optional status segment count live seconds.
func (w *Workspace) consoleTurnRuns() bool {
	c := w.mountedConsole()
	if c == nil || c.thread == nil && !slices.Contains(c.editor.Preference.Layout, settingscatalog.StatusSegment{ID: "turn", Enabled: true}) {
		return false
	}
	t := w.chatTurnTime()
	return t != nil && t.EndedAt.IsZero()
}
