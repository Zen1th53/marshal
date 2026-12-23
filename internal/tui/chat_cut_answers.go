package tui

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// When the work mode changes, the Marshal's conversation ends and starts again.
// An answer that was being written ends in the middle then. The host's journal
// says so; this file shows it in the drawn chat.

// journalChatEntries draws records of the journal. more has what the provider's
// own history does not say: that an answer was cut off, where the conversation
// went on with another provider, and all turns from before that.
func journalChatEntries(records []control.JournalRecord) (entries, more []chat.Entry) {
	var v chat.View
	start := 0 // of the turn, among the entries
	type part struct {
		from, to int
		cut      bool
	}
	var parts []part
	for _, r := range records {
		at, id, text := r.At.Local(), string(r.Message), string(r.Text)
		switch {
		case r.State == "running":
			visible, role := nativeChatVisibleText(text), chat.You
			if visible != text {
				role = chat.Note
			}
			start = len(v.Entries())
			if r.FromMarshal {
				continue // the notice is not for the owner
			}
			v.Append(chat.Entry{Role: role, At: at, Text: visible, MessageID: string(r.Turn)})
		case r.State == "interrupted" && vm.CutOffWords(r.CutBy) != "":
			v.EndTurn()
			cut := vm.CutOffLine(r.CutBy)
			if r.FromMarshal {
				cut = vm.CutOffWords(r.CutBy) // there is no message to send again
			}
			v.Append(chat.Entry{Role: chat.Note, At: at, Text: cut})
			n := len(v.Entries())
			from := n - 1
			if r.Carried {
				from = start
			}
			parts = append(parts, part{from, n, !r.FromMarshal})
		case r.State == "interrupted" || r.Kind == string(chattransport.EventResult) || r.Kind == string(chattransport.EventExit):
			v.EndTurn()
			if n := len(v.Entries()); r.Carried && r.Turn != "" && n > start {
				parts = append(parts, part{start, n, false})
				start = n
			}
		case r.Kind == string(chattransport.EventHandOver):
			v.EndTurn()
			v.Append(chat.Entry{Role: chat.Note, At: at, Text: text})
			n := len(v.Entries())
			parts = append(parts, part{n - 1, n, false})
		case r.ParentCall != "":
		case r.Kind == string(chattransport.EventTextDelta):
			v.Delta(at, id, text)
		case r.Kind == string(chattransport.EventText):
			v.Final(at, id, text)
		}
	}
	v.EndTurn()
	entries = v.Entries()
	for _, p := range parts {
		for i := p.to - 2; p.cut && i >= 0 && entries[i].Role != chat.You; i-- {
			entries[i].CutOff = entries[i].Role == chat.Marshal
		}
		more = append(more, entries[p.from:p.to]...)
	}
	return entries, more
}

// withJournalKnows adds to a provider's own history what only the journal knows,
// each at its time.
func (w *Workspace) withJournalKnows(ctx context.Context, conversation string, history []chat.Entry) []chat.Entry {
	reply, err := w.sessionOperation(ctx, conversation, control.ReadJournal{Before: math.MaxInt64, Limit: control.MaxSessionPage})
	if err != nil || reply.Journal == nil {
		return history
	}
	_, more := journalChatEntries(reply.Journal.Records)
	for _, e := range more {
		at := len(history)
		for at > 0 && history[at-1].At.After(e.At) {
			at--
		}
		history = slices.Insert(history, at, e)
		if e.Role != chat.Note || !strings.HasSuffix(e.Text, vm.CutOffAdvice) && e.Text != vm.CutOffLine(vm.CutByOwner) {
			continue
		}
		for i := at - 1; i >= 0 && history[i].Role != chat.You; i-- {
			history[i].CutOff = history[i].Role == chat.Marshal
		}
	}
	return history
}
