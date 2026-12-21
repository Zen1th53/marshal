package vm

import (
	"strings"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// ThreadRecord is a collector observation, not a provider event format.
// SessionID and Seq belong to the host replay stream. Supply either an
// observed owner Turn with State (queued, running, refused or interrupted)
// or a correlated transport Event. A pending outbox alone proves no state.
type ThreadRecord struct {
	SessionID string
	Seq       uint64
	Turn      chattransport.Turn
	State     ThreadState
	Event     chattransport.Event
}

type ThreadState string

const (
	ThreadQueued      ThreadState = "queued"
	ThreadRunning     ThreadState = "running"
	ThreadStreaming   ThreadState = "streaming"
	ThreadComplete    ThreadState = "complete"
	ThreadFailed      ThreadState = "failed"
	ThreadRefused     ThreadState = "refused"
	ThreadInterrupted ThreadState = "interrupted"
	ThreadUnavailable ThreadState = "unavailable"
)

// Thread is a snapshot of one session. The zero value has no source.
// Resync means only a contiguous prefix was usable. Truncated flags
// eviction of older turns, omitted trailing blocks or clipped text.
type Thread struct {
	Available bool
	Resync    bool
	Truncated bool
	Turns     []ThreadTurn
}

type ThreadTurn struct {
	ID     string
	State  ThreadState
	Prompt string
	Blocks []ThreadBlock
}

// ThreadBlock.ID is the first observation's sequence within this session.
// Kind is EventText (including streaming text) or EventToolUse. Tool blocks
// expose only the name and outcome. Arguments, output, duration and provider
// diagnostics have no display-safe source here.
type ThreadBlock struct {
	ID    uint64
	Kind  chattransport.EventKind
	State ThreadState
	Text  string
}

const (
	threadTurns   = 16
	threadBlocks  = 16
	threadBytes   = 4096
	threadIDBytes = 128
)

type turnReplay struct {
	ThreadTurn
	messages      map[string]int
	tools         map[string]int
	omittedBlocks bool
}

// ProjectThread consumes a single session's ordered replay starting at 1.
// Replays must retain original sequence numbers, including for identical
// adjacent deltas. Rebuild from the source after a gap. No replay can be
// inferred from a last answer. Callers must apply their known-secret policy
// before display. Native session metadata does not identify a host session.
func ProjectThread(records []ThreadRecord) Thread {
	var out Thread
	if len(records) == 0 || !threadID(records[0].SessionID) {
		return out
	}
	turns := make(map[string]*turnReplay)
	var order []*turnReplay
	var last uint64
	for _, r := range records {
		if r.SessionID != records[0].SessionID || r.Seq == 0 || r.Seq > last+1 {
			out.Resync = true
			break
		}
		if r.Seq <= last {
			continue
		}
		last = r.Seq
		if r.Event.Kind == chattransport.EventSession && r.Turn.ID == "" && r.State == "" {
			continue
		}
		id := r.Event.TurnID
		if r.Event.Kind == "" {
			id = r.Turn.ID
		}
		if !threadID(id) {
			out.Resync = true
			break
		}
		t := turns[id]
		if t != nil {
			if !t.apply(r, &out) {
				out.Resync = true
				break
			}
			continue
		}
		t = &turnReplay{
			ThreadTurn: ThreadTurn{ID: strings.Clone(id)},
			messages:   make(map[string]int),
			tools:      make(map[string]int),
		}
		if r.Event.Kind != "" || !t.apply(r, &out) {
			out.Resync = true
			break
		}
		if len(order) == threadTurns {
			delete(turns, order[0].ID)
			order = order[1:]
			out.Truncated = true
		}
		turns[t.ID] = t
		order = append(order, t)
	}
	for _, t := range order {
		if out.Resync && (t.State == ThreadRunning || t.State == ThreadQueued) {
			t.finish(ThreadUnavailable)
		}
		t.Prompt = out.display(t.Prompt)
		for i := range t.Blocks {
			t.Blocks[i].Text = out.display(t.Blocks[i].Text)
		}
		out.Turns = append(out.Turns, t.ThreadTurn)
	}
	out.Available = len(order) > 0
	return out
}

func threadID(s string) bool {
	return len(s) > 0 && len(s) <= threadIDBytes && utf8.ValidString(s) &&
		strings.TrimSpace(s) != "" && !strings.ContainsAny(s, "\n\t") &&
		redaction.StripDiagnosticControls(s) == s
}

func (out *Thread) display(s string) string {
	return strings.Clone(out.bounded(redaction.RedactContent(redaction.StripDiagnosticControls(s), nil)))
}

func (out *Thread) bounded(s string) string {
	if len(s) > threadBytes {
		out.Truncated = true
		s = s[:threadBytes]
	}
	if !utf8.ValidString(s) {
		out.Truncated = true
		s = strings.ToValidUTF8(s, "")
	}
	return s
}

func (t *turnReplay) apply(r ThreadRecord, out *Thread) bool {
	e := r.Event
	if e.Kind == "" {
		switch r.State {
		case ThreadQueued, ThreadRunning, ThreadRefused, ThreadInterrupted:
		default:
			return false
		}
		if t.State == "" {
			if !r.Turn.Owner || r.Turn.Text == "" {
				return false
			}
			t.Prompt = out.bounded(r.Turn.Text)
		} else if t.State != ThreadQueued && !(t.State == ThreadRunning && r.State == ThreadInterrupted) {
			return false
		}
		t.finish(r.State)
		return true
	}
	if r.Turn.ID != "" || r.State != "" {
		return false
	}
	if t.State != ThreadRunning {
		// A process may exit after delivering its terminal result.
		return e.Kind == chattransport.EventExit && (t.State == ThreadComplete || t.State == ThreadFailed)
	}
	switch e.Kind {
	case chattransport.EventExit:
		t.finish(ThreadInterrupted)
	case chattransport.EventResult:
		if e.IsError {
			t.finish(ThreadFailed)
		} else {
			t.finish(ThreadComplete)
		}
	case chattransport.EventError:
		// A diagnostic alone does not end a turn.
	case chattransport.EventTextDelta, chattransport.EventText:
		if !threadID(e.MessageID) || e.IsError || e.Text == "" {
			return false
		}
		i, ok := t.messages[e.MessageID]
		if !ok {
			if len(t.Blocks) == threadBlocks {
				out.Truncated = true
				t.omittedBlocks = true
				return true
			}
			i = len(t.Blocks)
			t.messages[e.MessageID] = i
			t.Blocks = append(t.Blocks, ThreadBlock{ID: r.Seq, Kind: chattransport.EventText, State: ThreadStreaming})
		}
		b := &t.Blocks[i]
		if e.Kind == chattransport.EventText {
			b.Text = out.bounded(e.Text)
			b.State = ThreadComplete
			delete(t.messages, e.MessageID) // a message may contain several final blocks
		} else {
			b.Text = out.bounded(b.Text + out.bounded(e.Text))
		}
	case chattransport.EventToolUse:
		if !threadID(e.ToolID) || !threadID(e.ToolName) || e.IsError {
			return false
		}
		if _, ok := t.tools[e.ToolID]; ok {
			return false
		}
		if len(t.Blocks) == threadBlocks {
			out.Truncated = true
			t.omittedBlocks = true
			return true
		}
		t.tools[e.ToolID] = len(t.Blocks)
		t.Blocks = append(t.Blocks, ThreadBlock{ID: r.Seq, Kind: chattransport.EventToolUse, State: ThreadRunning, Text: e.ToolName})
	case chattransport.EventToolResult:
		i, ok := t.tools[e.ToolID]
		if !ok {
			return t.omittedBlocks
		}
		if t.Blocks[i].State != ThreadRunning {
			return false
		}
		if e.IsError {
			t.Blocks[i].State = ThreadFailed
		} else {
			t.Blocks[i].State = ThreadComplete
		}
	default:
		return false
	}
	return true
}

func (t *turnReplay) finish(state ThreadState) {
	t.State = state
	for i, b := range t.Blocks {
		if b.State == ThreadStreaming || b.State == ThreadRunning {
			t.Blocks[i].State = ThreadUnavailable
			if state == ThreadInterrupted {
				t.Blocks[i].State = ThreadInterrupted
			}
		}
	}
}
