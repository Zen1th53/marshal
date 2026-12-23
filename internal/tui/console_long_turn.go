package tui

import (
	"slices"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// One turn can have more records than the display holds. Its beginning and its
// newest part stay, and the middle goes, as in the rows that are shown of it.

const (
	longTurnHead = consoleThreadRecords / 8 // records of the beginning
	longTurnTail = consoleThreadRecords / 2 // records of the newest part
)

// threadPart is a message or a call of a turn: several records belong to it.
type threadPart struct {
	turn, id string
	call     bool
	whole    bool // the turn itself, without an id
}

// gather adds streamed text to the record of the same message before it, so a
// long answer does not fill the log with fragments. The caller holds mu.
func (l *consoleThreadLog) gather(r vm.ThreadRecord) bool {
	n := len(l.records)
	if n == 0 || r.Event.Kind != chattransport.EventTextDelta {
		return false
	}
	last := &l.records[n-1]
	if e := last.Event; e.Kind != r.Event.Kind || e.TurnID != r.Event.TurnID || e.MessageID != r.Event.MessageID ||
		len(e.Text) >= consoleThreadDelta || max(last.Seq, last.Through)+1 != r.Seq {
		return false
	}
	last.Event.Text += r.Event.Text
	last.Through = r.Seq
	l.bytes += len(r.Event.Text)
	return true
}

// leftOut reports a record whose beginning is not held any more. The whole text
// of a message stands for itself. The caller holds mu.
func (l *consoleThreadLog) leftOut(r vm.ThreadRecord) bool {
	if r.State == "" && l.lost[threadPart{turn: r.Event.TurnID, whole: true}] {
		return true
	}
	switch message, call := partsOf(r); r.Event.Kind {
	case chattransport.EventTextDelta:
		return l.lost[message]
	case chattransport.EventText:
		delete(l.lost, message)
	case chattransport.EventToolResult:
		if l.lost[call] {
			delete(l.lost, call)
			return true
		}
	}
	return false
}

func partsOf(r vm.ThreadRecord) (message, call threadPart) {
	return threadPart{turn: r.Event.TurnID, id: r.Event.MessageID}, threadPart{turn: r.Event.TurnID, id: r.Event.ToolID, call: true}
}

// openParts is what has begun and not ended up to a place in the log: a message
// without its whole text and a call without its result.
type openParts map[threadPart]bool

func (o openParts) follow(r vm.ThreadRecord) {
	switch message, call := partsOf(r); r.Event.Kind {
	case chattransport.EventTextDelta:
		o[message] = true
	case chattransport.EventText:
		delete(o, message)
	case chattransport.EventToolUse:
		o[call] = true
	case chattransport.EventToolResult:
		delete(o, call)
	}
}

// shorten leaves out the middle of the newest turn when that turn alone is more
// than the log holds. The caller holds mu.
func (l *consoleThreadLog) shorten() {
	if len(l.records) <= consoleThreadRecords && l.bytes <= consoleJournalBytes {
		return
	}
	all := l.records
	head, tail := 0, len(all)
	for size := 0; head < tail && head < longTurnHead && size < consoleJournalBytes/8; head++ {
		size += journalRecordBytes(all[head])
	}
	for size := 0; tail > head && len(all)-tail < longTurnTail && size < consoleJournalBytes/2; {
		tail--
		size += journalRecordBytes(all[tail])
	}

	open := openParts{}
	for _, r := range all[:head] {
		open.follow(r)
	}
	kept := make([]vm.ThreadRecord, 0, head+len(all)-tail)
	// A message that goes on in the middle is not shown with a hole in it.
	unfinished := openParts{}
	for i := head - 1; i >= 0; i-- {
		message, _ := partsOf(all[i])
		switch all[i].Event.Kind {
		case chattransport.EventText:
			unfinished[message] = false
		case chattransport.EventTextDelta:
			if _, seen := unfinished[message]; !seen {
				unfinished[message] = open[message]
			}
			if unfinished[message] {
				continue
			}
		}
		kept = append(kept, all[i])
	}
	slices.Reverse(kept)
	queued := map[string]bool{} // turns that are known to wait
	for _, r := range kept {
		queued[r.Turn.ID] = queued[r.Turn.ID] || r.State == vm.ThreadQueued
	}
	calls := map[threadPart]bool{} // of the beginning, without a result yet
	for part := range open {
		if part.call {
			calls[part] = true
		}
	}
	for _, r := range all[head:tail] {
		if r.State == vm.ThreadQueued {
			if queued[r.Turn.ID] {
				continue
			}
			queued[r.Turn.ID] = true
		}
		_, call := partsOf(r)
		ends := r.State != "" || r.Event.Kind == chattransport.EventResult || r.Event.Kind == chattransport.EventExit
		if result := r.Event.Kind == chattransport.EventToolResult && calls[call]; ends || result {
			kept = append(kept, r)
			delete(calls, call)
		}
		open.follow(r)
	}
	for part := range calls {
		delete(open, part) // their results can still come
	}
	// What was left out before is still without its beginning.
	for part, lost := range l.lost {
		open[part] = open[part] || lost
	}
	l.lost = open
	for _, r := range all[tail:] {
		if !l.leftOut(r) {
			kept = append(kept, r)
		}
	}
	if len(kept) > consoleThreadRecords*3/4 {
		// Many messages that waited in line, with no pause between them.
		whole := newestWhole(kept)
		if len(whole) < len(kept) {
			l.withoutTurnsOf(kept, whole)
		}
		kept = whole
		l.trimmed, l.starts, l.base = true, []int{0}, kept[0].Seq-1
	}
	l.records, l.bytes = kept, 0
	for _, r := range kept {
		l.bytes += journalRecordBytes(r)
	}
}

// withoutTurnsOf notes the turns that are not held any more, so that what still
// comes of them is left out as well. The caller holds mu.
func (l *consoleThreadLog) withoutTurnsOf(all, whole []vm.ThreadRecord) {
	held := map[string]bool{}
	for _, r := range whole {
		held[r.Turn.ID] = true
	}
	for _, r := range all {
		if id := r.Event.TurnID; id != "" && !held[id] {
			l.lost[threadPart{turn: id, whole: true}] = true
		}
	}
}

// newestWhole is the newest part of the records that holds only turns which begin
// in it.
func newestWhole(records []vm.ThreadRecord) []vm.ThreadRecord {
	begun := map[string]bool{}
	var out []vm.ThreadRecord
	for _, r := range records[len(records)-longTurnTail:] {
		turn := r.Event.TurnID
		if r.State != "" {
			turn = r.Turn.ID
			begun[turn] = begun[turn] || r.State != vm.ThreadInterrupted
		}
		if begun[turn] || turn == "" && len(out) > 0 {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return records
	}
	return out
}
