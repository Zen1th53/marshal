package vm

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// noteWords are for a note whose record brings none.
var noteWords = map[string]string{NoteCompacted: "The conversation was shortened"}

// groupDetailBytes bounds the list of what the calls of a group looked at.
const groupDetailBytes = 200

func recordTime(r ThreadRecord) *time.Time {
	if r.At.IsZero() {
		return nil
	}
	at := r.At
	return &at
}

func between(from, to *time.Time) *int64 {
	if from == nil || to == nil || to.Before(*from) {
		return nil
	}
	ms := to.Sub(*from).Milliseconds()
	return &ms
}

// figures takes what the record of a result says about its turn.
func (t *turnReplay) figures(r ThreadRecord) {
	t.FirstWordsMs, t.Engine, t.Model = r.FirstWordsMs, r.Engine, r.Model
	if r.Engine != "" {
		// A host that finds a lost end later writes it with its own time, and
		// without the engine.
		t.FinishedAt = recordTime(r)
	}
	if r.Usage != nil {
		t.OutputTokens, t.ModelMs = r.Usage.OutputTokens, r.Usage.ModelMs
	}
}

func (b *ThreadBlock) ends(r ThreadRecord) {
	b.TookMs, b.HasOutput, b.OutputCut = between(b.At, recordTime(r)), r.HasOutput, r.HasOutput && r.OutputCut
}

// noteTurn is the turn that a note belongs to although it may have ended: the one
// it names, or for the report of a helper the newest that an agent answered. It
// is nil for a note about the conversation.
func noteTurn(r ThreadRecord, turns map[string]*turnReplay, order []*turnReplay) *turnReplay {
	if r.Note == "" {
		return nil
	}
	if t := turns[r.Event.TurnID]; t != nil {
		return t
	}
	for _, t := range slices.Backward(order) {
		if r.Note == NoteHelper && !t.own {
			return t
		}
	}
	return nil
}

// take puts notes about the conversation into the turn that runs. The others
// wait for the next one.
func (t *turnReplay) take(notes []ThreadRecord, out *Thread) []ThreadRecord {
	if len(notes) == 0 || t.State != ThreadRunning || t.own {
		return notes
	}
	for _, r := range notes {
		t.note(r, out)
	}
	return nil
}

// note adds a row, or counts it when the row before it says the same. Repeated
// tries of one request are one row with the newest words.
func (t *turnReplay) note(r ThreadRecord, out *Thread) {
	if n := len(t.order); n > 0 {
		b := &t.Blocks[t.order[n-1]]
		if b.Kind == BlockNote && b.Note == r.Note && b.State == ThreadComplete && (r.Note == NoteRetry || b.Detail == r.Detail) {
			b.Detail, b.Count = r.Detail, max(b.Count, 1)+1
			return
		}
	}
	i := t.insert(len(t.order), out)
	if i == omittedTool {
		return
	}
	detail := r.Detail
	if detail == "" {
		detail = noteWords[r.Note]
	}
	t.Blocks[i] = ThreadBlock{ID: r.Seq, Kind: BlockNote, State: ThreadComplete, BlockDetail: BlockDetail{Note: r.Note, Detail: detail, At: recordTime(r)}}
}

// quietCall is a call that only looks at something. Several in a row share one
// block, so that they do not push the rest of a turn out of the display.
type quietCall struct {
	id     string
	action string // read or search
	block  ThreadBlock
}

// startQuiet opens a group with its first call.
func (t *turnReplay) startQuiet(i int, r ThreadRecord) {
	if t.quiet == nil {
		t.quiet = map[int][]quietCall{}
	}
	t.quiet[i] = []quietCall{{id: r.Event.ToolID, action: r.Quiet, block: t.Blocks[i]}}
}

// addQuiet puts a call into the group right before its place, if there is one.
func (t *turnReplay) addQuiet(r ThreadRecord, at int) bool {
	if r.Quiet == "" || r.Note != "" || at == 0 {
		return false
	}
	i := t.order[at-1]
	if t.quiet[i] == nil {
		return false
	}
	t.quiet[i] = append(t.quiet[i], quietCall{id: r.Event.ToolID, action: r.Quiet, block: ThreadBlock{
		ID: r.Seq, Kind: chattransport.EventToolUse, State: ThreadRunning, Text: r.Event.ToolName, BlockDetail: BlockDetail{Detail: r.Detail, At: recordTime(r)}}})
	t.tools[strings.Clone(r.Event.ToolID)] = i
	t.Blocks[i].State = ThreadRunning
	return true
}

// endQuiet takes the result of a call in a group. A call that failed gets a row
// of its own.
func (t *turnReplay) endQuiet(i int, r ThreadRecord, out *Thread) bool {
	calls := t.quiet[i]
	n := slices.IndexFunc(calls, func(c quietCall) bool { return c.id == r.Event.ToolID })
	if n < 0 || calls[n].block.State != ThreadRunning {
		return false
	}
	b := &calls[n].block
	b.ends(r)
	b.State = ThreadComplete
	if r.Event.IsError {
		b.State = ThreadFailed
		failed := *b
		if len(calls) == 1 {
			delete(t.quiet, i)
			t.Blocks[i] = failed
			return true
		}
		calls = slices.Delete(calls, n, n+1)
		t.quiet[i] = calls
		t.Blocks[i].ID = calls[0].block.ID
		slot := t.insert(slices.Index(t.order, i)+1, out)
		if t.tools[r.Event.ToolID] = resolvedOmittedTool; slot != omittedTool {
			t.tools[r.Event.ToolID] = slot
			t.Blocks[slot] = failed
		}
		if t.quiet[i] == nil {
			return true // the group itself had to make room
		}
	}
	t.Blocks[i].State = ThreadComplete
	if slices.ContainsFunc(calls, func(c quietCall) bool { return c.block.State == ThreadRunning }) {
		t.Blocks[i].State = ThreadRunning
	}
	return true
}

// sumQuiet gives each group its words. One call alone is an ordinary row.
func (t *turnReplay) sumQuiet() {
	for i, calls := range t.quiet {
		state := t.Blocks[i].State // of the whole turn, when that has ended
		if len(calls) == 1 {
			t.Blocks[i] = calls[0].block
			t.Blocks[i].State = state
			continue
		}
		first := calls[0].block
		b := ThreadBlock{ID: first.ID, Kind: BlockToolGroup, State: state, BlockDetail: BlockDetail{At: first.At, Count: len(calls)}}
		var files, details []string
		reads, searches, all := 0, 0, true
		for _, c := range calls {
			if c.action == chattransport.QuietSearch {
				searches++
			} else if c.block.Detail == "" || !slices.Contains(files, c.block.Detail) {
				reads++
				files = append(files, c.block.Detail)
			}
			if c.block.Detail != "" && !slices.Contains(details, c.block.Detail) {
				details = append(details, c.block.Detail)
			}
			if all = all && c.block.TookMs != nil; all {
				end := c.block.At.Add(time.Duration(*c.block.TookMs) * time.Millisecond)
				if took := between(first.At, &end); took != nil && (b.TookMs == nil || *took > *b.TookMs) {
					b.TookMs = took
				}
			}
		}
		if !all {
			b.TookMs = nil
		}
		var words []string
		if reads > 0 {
			words = append(words, plural(reads, "read %d file", "s"))
		}
		if searches > 0 {
			words = append(words, plural(searches, "%d search", "es"))
		}
		b.Text = "Explored: " + strings.Join(words, ", ")
		b.Detail = strings.Join(details, ", ")
		if len(b.Detail) > groupDetailBytes {
			cut := strings.LastIndex(b.Detail[:groupDetailBytes-len(", …")], ", ")
			if b.Detail = "…"; cut > 0 {
				b.Detail = strings.Join(details, ", ")[:cut] + ", …"
			}
		}
		t.Blocks[i] = b
	}
}

func plural(n int, one, more string) string {
	if n != 1 {
		one += more
	}
	return fmt.Sprintf(one, n)
}
