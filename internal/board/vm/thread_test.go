package vm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	ct "github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/redaction"
)

func ownerRecord(seq uint64, id string, state ThreadState) ThreadRecord {
	return ThreadRecord{SessionID: "s", Seq: seq, Turn: ct.Turn{ID: id, Text: "Hello", Owner: true}, State: state}
}

func eventRecord(seq uint64, e ct.Event) ThreadRecord {
	return ThreadRecord{SessionID: "s", Seq: seq, Event: e}
}

func threadGolden(t *testing.T, name string, got Thread) {
	t.Helper()
	want, err := os.ReadFile("testdata/console/thread/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, want); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(compact.Bytes(), data) {
		t.Errorf("%s: got %s, want %s", name, data, want)
	}
}

// Feed the checked-in recordings through the transport's own parsers.
// The pipe stays empty until Send has registered the turn ID.
type threadRecording struct {
	*io.PipeReader
	bytes.Buffer
}

func (p *threadRecording) Output(context.Context, string, ...string) ([]byte, error) {
	return []byte(ct.ClaudeRange.Min + " --json"), nil
}
func (p *threadRecording) Start(context.Context, string, string, []string, []string) (ct.Process, error) {
	return p, nil
}
func (p *threadRecording) Stdin() io.WriteCloser { return p }
func (p *threadRecording) Stdout() io.Reader     { return p.PipeReader }
func (p *threadRecording) Close() error          { return nil }
func (p *threadRecording) Wait() error           { return nil }
func (p *threadRecording) Kill() error           { return p.PipeReader.Close() }

func TestThreadRecordings(t *testing.T) {
	for _, provider := range []string{"claude", "codex"} {
		t.Run(provider, func(t *testing.T) {
			data, err := os.ReadFile("../../chattransport/testdata/" + provider + "-v1.jsonl")
			if err != nil {
				t.Fatal(err)
			}
			reader, writer := io.Pipe()
			defer reader.Close()
			defer writer.Close()
			tr, err := ct.New(provider, &threadRecording{PipeReader: reader})
			if err != nil {
				t.Fatal(err)
			}
			defer tr.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if err := tr.Start(ctx, ct.Session{Binary: provider}); err != nil {
				t.Fatal(err)
			}
			records := []ThreadRecord{ownerRecord(1, "a", ThreadRunning)}
			if err := tr.Send(ctx, records[0].Turn); err != nil {
				t.Fatal(err)
			}
			if _, err := writer.Write(data); err != nil {
				t.Fatal(err)
			}
			writer.Close()
			for {
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case e, ok := <-tr.Events():
					if !ok {
						t.Fatal("missing result")
					}
					records = append(records, eventRecord(uint64(len(records)+1), e))
					if provider == "claude" && e.Kind == ct.EventExit {
						if e.TurnID != "" {
							t.Fatal("expected idle exit")
						}
						threadGolden(t, "complete", ProjectThread(records))
						got := ProjectThread(append(records, ownerRecord(uint64(len(records)+1), "b", ThreadRunning)))
						if got.Resync || len(got.Turns) != 2 || got.Turns[1].State != ThreadRunning {
							t.Fatal("resume after exit")
						}
						return
					}
					if e.Kind == ct.EventResult {
						threadGolden(t, "complete", ProjectThread(append(records, records...)))
						if provider == "claude" {
							continue
						}
						return
					}
				}
			}
		})
	}
}

func TestThreadReplay(t *testing.T) {
	delta := ct.Event{TurnID: "a", Kind: ct.EventTextDelta, MessageID: "m", Text: "ha"}
	records := []ThreadRecord{
		ownerRecord(1, "a", ThreadQueued), ownerRecord(2, "a", ThreadRunning),
		eventRecord(3, delta), eventRecord(3, delta), eventRecord(4, delta),
		eventRecord(5, ct.Event{TurnID: "a", Kind: ct.EventToolUse, ToolID: "m", ToolName: "Read", ToolInput: "private"}),
		ownerRecord(6, "b", ThreadQueued),
	}
	threadGolden(t, "streaming", ProjectThread(records))
	exit := eventRecord(7, ct.Event{TurnID: "a", Kind: ct.EventExit, Text: "private", IsError: true})
	threadGolden(t, "interrupted", ProjectThread(append(records, exit, ownerRecord(8, "b", ThreadRefused))))
	final := eventRecord(7, ct.Event{TurnID: "a", Kind: ct.EventText, MessageID: "m", Text: "Hello"})
	result := eventRecord(8, ct.Event{TurnID: "a", Kind: ct.EventResult})
	threadGolden(t, "gap", ProjectThread(append(records, result, final)))
	got := ProjectThread(append(records, final, result))
	a := got.Turns[0]
	if got.Resync || a.State != ThreadComplete || len(a.Blocks) != 2 || a.Blocks[0].ID != 3 || a.Blocks[0].Text != "Hello" || a.Blocks[1].State != ThreadUnavailable {
		t.Fatalf("resync: %+v", got)
	}
}

func TestThreadToolResults(t *testing.T) {
	records := []ThreadRecord{ownerRecord(1, "a", ThreadRunning)}
	for _, e := range []ct.Event{
		{Kind: ct.EventToolUse, ToolID: "1", ToolName: "Read"},
		{Kind: ct.EventToolUse, ToolID: "2", ToolName: "Write"},
		{Kind: ct.EventToolResult, ToolID: "2", Text: "private", IsError: true},
		{Kind: ct.EventToolResult, ToolID: "1", Text: "private"},
		{Kind: ct.EventError, Text: "private"},
		{Kind: ct.EventResult, Text: "private", IsError: true},
		{Kind: ct.EventExit, Text: "private"},
	} {
		e.TurnID = "a"
		records = append(records, eventRecord(uint64(len(records)+1), e))
	}
	threadGolden(t, "failed", ProjectThread(records))
}

func TestThreadUnavailable(t *testing.T) {
	if !reflect.DeepEqual(ProjectThread(nil), Thread{}) {
		t.Fatal("missing source")
	}
	notice := ownerRecord(1, "a", ThreadRunning)
	notice.Turn.Owner = false
	if got := ProjectThread([]ThreadRecord{notice}); got.Available || len(got.Turns) != 0 {
		t.Fatal("runtime notice exposed as owner prompt")
	}
	start := ownerRecord(1, "a", ThreadRunning)
	for _, r := range []ThreadRecord{
		ownerRecord(3, "a", ThreadRunning),
		{Seq: 2, SessionID: "other"},
		eventRecord(2, ct.Event{Kind: "unsupported", TurnID: "a", Text: "private"}),
		eventRecord(2, ct.Event{Kind: ct.EventToolResult, ToolID: "unknown", TurnID: "a"}),
		eventRecord(2, ct.Event{Kind: ct.EventText, TurnID: "a", Text: "unkeyed"}),
		eventRecord(2, ct.Event{Kind: ct.EventResult, TurnID: "b"}),
	} {
		got := ProjectThread([]ThreadRecord{start, r})
		if !got.Resync || len(got.Turns) != 1 || got.Turns[0].State != ThreadUnavailable || len(got.Turns[0].Blocks) != 0 {
			t.Fatalf("%+v", got)
		}
	}
}

func TestThreadBounds(t *testing.T) {
	start := ownerRecord(1, "a", ThreadRunning)
	start.Turn.Text += strings.Repeat("\x00", threadBytes) + "overflow"
	threadGolden(t, "bounded", ProjectThread([]ThreadRecord{start}))

	var records []ThreadRecord
	for i := 0; i <= threadTurns; i++ {
		records = append(records, ownerRecord(uint64(i+1), fmt.Sprint(i), ThreadRunning))
	}
	for i := 0; i <= threadBlocks; i++ {
		records = append(records, eventRecord(uint64(len(records)+1), ct.Event{
			TurnID: fmt.Sprint(threadTurns), Kind: ct.EventText, MessageID: "m", Text: "\x1b\u202e" + strings.Repeat("界", threadBytes),
		}))
	}
	got := ProjectThread(records)
	if got.Resync || !got.Truncated || len(got.Turns) != threadTurns || got.Turns[0].ID != "t2" {
		t.Fatal("turn limit")
	}
	last := got.Turns[threadTurns-1]
	if len(last.Blocks) != threadBlocks {
		t.Fatal("block limit")
	}
	for i, b := range last.Blocks {
		wantID := uint64(threadTurns + 2 + i)
		if i >= threadBlocks/2 {
			wantID++ // the middle block was folded
		}
		if b.ID != wantID || !utf8.ValidString(b.Text) || len(b.Text) > threadTextBytes || strings.Trim(b.Text, "界") != "" || b.Text == "" {
			t.Fatal("text limit or identity")
		}
	}
}

func textRecord(seq uint64, kind ct.EventKind, text string) ThreadRecord {
	return eventRecord(seq, ct.Event{TurnID: "a", Kind: kind, MessageID: "m", Text: text})
}

func TestThreadPrivacy(t *testing.T) {
	for _, test := range []struct{ name, left, right, private string }{
		{"database", "postgres://sample:synt", "hetic@sample", "synt"},
		{"key", "AI" + "za" + strings.Repeat("Q", 20), strings.Repeat("Q", 15), strings.Repeat("Q", 10)},
		{"protocol", "MARSHAL PRO", "TOCOL synthetic", "MARSHAL"},
		{"url", "https://sample:synthetic", "@sample", "synthetic"},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, pad := range []int{0, threadBytes - len(test.left), threadTextBytes - len(test.left), threadScanBytes} {
				left := strings.Repeat(" ", pad) + test.left
				start := ownerRecord(1, "a", ThreadRunning)
				start.Turn.Text = left + test.right
				records := []ThreadRecord{start, textRecord(2, ct.EventTextDelta, left), textRecord(3, ct.EventTextDelta, test.right)}
				check := func(records []ThreadRecord) {
					t.Helper()
					got := ProjectThread(records)
					data, err := json.Marshal(got)
					if err != nil || got.Resync || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != 1 || bytes.Contains(data, []byte(test.private)) {
						t.Fatal("unsafe or missing projection")
					}
					if pad == threadScanBytes && (!got.Truncated || got.Turns[0].Prompt != redaction.Marker || got.Turns[0].Blocks[0].Text != redaction.Marker) {
						t.Fatal("incomplete scan published a prefix")
					}
				}
				check(records[:2])
				check(records)
				check(append(records, eventRecord(4, ct.Event{TurnID: "a", Kind: ct.EventExit})))
				check([]ThreadRecord{start, textRecord(2, ct.EventText, left+test.right)})
			}
		})
	}
}

func TestThreadStreamPrefix(t *testing.T) {
	prefix := strings.Repeat("x", threadTextBytes-1)
	for _, tail := range []string{"界", strings.Repeat("x", threadScanBytes)} {
		records := []ThreadRecord{ownerRecord(1, "a", ThreadRunning), textRecord(2, ct.EventTextDelta, prefix+tail), textRecord(3, ct.EventTextDelta, "z")}
		got := ProjectThread(append(records, ownerRecord(4, "a", ThreadInterrupted)))
		b := got.Turns[0].Blocks[0]
		if got.Resync || !got.Truncated || b.State != ThreadInterrupted || (tail == "界" && b.Text != prefix) || strings.Contains(b.Text, "z") {
			t.Fatal("non-contiguous interrupted prefix")
		}
		final := ProjectThread(append(records, textRecord(4, ct.EventText, "final")))
		if b := final.Turns[0].Blocks[0]; final.Truncated || b.ID != 2 || b.Text != "final" || b.State != ThreadComplete {
			t.Fatal("final replacement")
		}
	}
}

func TestThreadRetainedOverflow(t *testing.T) {
	large := strings.Repeat("x", threadScanBytes+1)
	other := textRecord(3, ct.EventTextDelta, large)
	other.Event.MessageID = "other"
	rs := []ThreadRecord{ownerRecord(1, "a", ThreadRunning), textRecord(2, ct.EventTextDelta, large), other,
		textRecord(4, ct.EventText, "final")}
	got := ProjectThread(rs)
	if got.Resync || !got.Truncated || len(got.Turns[0].Blocks) != 2 || got.Turns[0].Blocks[1].Text != redaction.Marker {
		t.Fatal("replacement lost independent overflow")
	}
	other = textRecord(5, ct.EventText, "done")
	other.Event.MessageID = "other"
	if got := ProjectThread(append(rs, other)); got.Resync || got.Truncated {
		t.Fatal("overflow survived both replacements")
	}
}

func TestThreadEvictedRunning(t *testing.T) {
	records := []ThreadRecord{ownerRecord(1, "a", ThreadRunning)}
	for i := 0; i < threadTurns; i++ {
		records = append(records, ownerRecord(uint64(len(records)+1), fmt.Sprint(i), ThreadQueued))
	}
	for _, e := range []ct.Event{
		{Kind: ct.EventTextDelta, MessageID: "m", Text: "sample"},
		{Kind: ct.EventToolUse, ToolID: "tool", ToolName: "Read"},
		{Kind: ct.EventToolResult, ToolID: "tool"},
		{Kind: ct.EventResult},
	} {
		e.TurnID = "a"
		records = append(records, eventRecord(uint64(len(records)+1), e))
	}
	records = append(records, ownerRecord(uint64(len(records)+1), "0", ThreadRunning))
	got := ProjectThread(records)
	if got.Resync || !got.Truncated || len(got.Turns) != threadTurns || got.Turns[0].ID != "t2" || got.Turns[0].State != ThreadRunning || got.Turns[1].State != ThreadQueued {
		t.Fatal("eviction lost correlation")
	}
	for i := threadTurns; i < threadReplayTurns; i++ {
		records = append(records, ownerRecord(uint64(len(records)+1), fmt.Sprint(i), ThreadQueued))
	}
	if ProjectThread(records).Resync {
		t.Fatal("terminal correlation not reclaimed")
	}
	if !ProjectThread(append(records, ownerRecord(uint64(len(records)+1), "extra", ThreadQueued))).Resync {
		t.Fatal("unbounded correlation")
	}
}

func TestThreadExit(t *testing.T) {
	start := ownerRecord(1, "a", ThreadRunning)
	got := ProjectThread([]ThreadRecord{start, ownerRecord(2, "a", ThreadInterrupted), eventRecord(3, ct.Event{Kind: ct.EventExit, TurnID: "a"})})
	if got.Resync || got.Turns[0].State != ThreadInterrupted {
		t.Fatal("matching exit")
	}
	got = ProjectThread([]ThreadRecord{start, ownerRecord(2, "b", ThreadRunning), eventRecord(3, ct.Event{Kind: ct.EventResult, TurnID: "a"}), eventRecord(4, ct.Event{Kind: ct.EventExit})})
	if !got.Resync || got.Turns[1].State != ThreadUnavailable {
		t.Fatal("ambiguous exit")
	}
}

func TestThreadOwnerIdentity(t *testing.T) {
	for _, blank := range []string{" ", "\t\n", "\u00a0"} {
		first := ownerRecord(1, "a", ThreadRunning)
		first.Turn.Text = blank
		if got := ProjectThread([]ThreadRecord{first}); !got.Resync || got.Available || len(got.Turns) != 0 {
			t.Fatalf("blank owner prompt %q accepted", blank)
		}
		queued := ownerRecord(1, "a", ThreadQueued)
		next := ownerRecord(2, "a", ThreadRunning)
		next.Turn.Text = blank
		if got := ProjectThread([]ThreadRecord{queued, next}); !got.Resync || got.Turns[0].State != ThreadUnavailable {
			t.Fatalf("blank owner transition %q accepted", blank)
		}
	}
	padded := ownerRecord(1, "a", ThreadQueued)
	padded.Turn.Text = " Hello\n"
	running := ownerRecord(2, "a", ThreadRunning)
	running.Turn.Text = padded.Turn.Text
	if got := ProjectThread([]ThreadRecord{padded, running}); got.Resync || got.Turns[0].State != ThreadRunning || got.Turns[0].Prompt != padded.Turn.Text {
		t.Fatal("exact padded prompt not kept")
	}
	if got := ProjectThread([]ThreadRecord{padded, ownerRecord(2, "a", ThreadRunning)}); !got.Resync {
		t.Fatal("trimmed text matched the exact original")
	}
	start := ownerRecord(1, "a", ThreadQueued)
	start.Turn.Text = strings.Repeat("x", threadBytes+1)
	for _, state := range []ThreadState{ThreadRunning, ThreadInterrupted, ThreadRefused} {
		for _, turn := range []ct.Turn{{ID: "a", Text: start.Turn.Text}, {ID: "a", Owner: true}, {ID: "a", Owner: true, Text: start.Turn.Text + "!"}} {
			next := ownerRecord(2, "a", state)
			next.Turn = turn
			got := ProjectThread([]ThreadRecord{start, next})
			if !got.Resync || got.Turns[0].State != ThreadUnavailable {
				t.Fatal("contradictory owner transition")
			}
		}
	}
}

func TestThreadToolOverflow(t *testing.T) {
	records := []ThreadRecord{ownerRecord(1, "a", ThreadRunning)}
	add := func(kind ct.EventKind, id string) ThreadRecord {
		return eventRecord(uint64(len(records)+1), ct.Event{Kind: kind, TurnID: "a", ToolID: id, ToolName: "Read"})
	}
	for i := 0; i <= threadBlocks; i++ {
		records = append(records, textRecord(uint64(len(records)+1), ct.EventText, "sample"))
	}
	if !ProjectThread(append(records, add(ct.EventToolResult, "unknown"))).Resync {
		t.Fatal("text overflow masked unknown result")
	}
	records[1] = eventRecord(2, ct.Event{Kind: ct.EventToolUse, TurnID: "a", ToolID: "first", ToolName: "Read"})
	records = append(records, add(ct.EventToolUse, "omitted"))
	if !ProjectThread(append(records, add(ct.EventToolResult, "unknown"))).Resync {
		t.Fatal("tool overflow masked unknown result")
	}
	records = append(records, add(ct.EventToolResult, "omitted"))
	records = append(records, add(ct.EventToolResult, "first"))
	got := ProjectThread(records)
	if got.Resync || !got.Truncated || got.Turns[0].Blocks[0].State != ThreadComplete {
		t.Fatal("valid result lost")
	}
	if !ProjectThread(append(records, add(ct.EventToolResult, "omitted"))).Resync {
		t.Fatal("duplicate omitted result")
	}
	for i := 2; i < threadToolIDs; i++ {
		records = append(records, add(ct.EventToolUse, fmt.Sprint(i)))
	}
	// The hidden call that has ended makes room for one more, and only for one.
	records = append(records, add(ct.EventToolUse, "extra"))
	if ProjectThread(records).Resync || !ProjectThread(append(records, add(ct.EventToolUse, "too many"))).Resync {
		t.Fatal("tool correlation bound")
	}
}

func TestThreadCredentialSnapshots(t *testing.T) {
	for _, tc := range []struct{ name, left, middle, end string }{
		{"basic", "Authorization: Bas", "ic sample", "value=="},
		{"double", `password="first `, `escaped\" sample`, ` value"`},
		{"single", `client_secret='first `, `escaped\' sample`, ` value'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, pad := range []int{0, threadBytes - len(tc.left+tc.middle)} {
				left := strings.Repeat(" ", pad) + tc.left
				start := ownerRecord(1, "a", ThreadRunning)
				start.Turn.Text = left + tc.middle
				records := []ThreadRecord{start, textRecord(2, ct.EventTextDelta, left), textRecord(3, ct.EventTextDelta, tc.middle)}
				check := func(rs []ThreadRecord, state ThreadState, gap bool) {
					t.Helper()
					got := ProjectThread(rs)
					data, err := json.Marshal(got)
					if err != nil || bytes.Contains(data, []byte("sample")) || bytes.Contains(data, []byte("escaped")) ||
						got.Resync != gap || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != 1 || got.Turns[0].Blocks[0].State != state {
						t.Fatal("unsafe or missing credential snapshot")
					}
				}
				check(records, ThreadStreaming, false)
				check(append(records, eventRecord(4, ct.Event{Kind: ct.EventExit, TurnID: "a"})), ThreadInterrupted, false)
				check(append(records, textRecord(5, ct.EventTextDelta, tc.end)), ThreadUnavailable, true)
				check(append(records, textRecord(4, ct.EventTextDelta, tc.end)), ThreadStreaming, false)
				start.Turn.Text += tc.end
				check([]ThreadRecord{start, textRecord(2, ct.EventText, start.Turn.Text)}, ThreadComplete, false)
			}
		})
	}
}

func TestThreadOpaqueID(t *testing.T) {
	for _, id := range []string{"ordinary", "password=synthetic", "MARSHAL PROTOCOL synthetic"} {
		records := []ThreadRecord{
			ownerRecord(1, id, ThreadQueued), ownerRecord(2, id, ThreadRunning),
			eventRecord(3, ct.Event{Kind: ct.EventResult, TurnID: id}),
			ownerRecord(4, "t1", ThreadRunning),
		}
		first := ProjectThread(records[:1]).Turns[0].ID
		got := ProjectThread(append(records, records...))
		data, err := json.Marshal(got)
		if err != nil || bytes.Contains(data, []byte(id)) || first == "" || got.Resync || len(got.Turns) != 2 ||
			got.Turns[0].ID != first || got.Turns[0].State != ThreadComplete || got.Turns[1].ID == first {
			t.Fatal("private turn identity exposed or correlation lost")
		}
	}
}

func TestThreadIdleResume(t *testing.T) {
	got := ProjectThread([]ThreadRecord{
		eventRecord(1, ct.Event{Kind: ct.EventSession}),
		eventRecord(2, ct.Event{Kind: ct.EventExit}),
		eventRecord(3, ct.Event{Kind: ct.EventExit}),
		ownerRecord(4, "a", ThreadQueued),
		eventRecord(5, ct.Event{Kind: ct.EventExit}),
		ownerRecord(6, "a", ThreadRunning),
		eventRecord(7, ct.Event{Kind: ct.EventResult, TurnID: "a"}),
	})
	if got.Resync || len(got.Turns) != 1 || got.Turns[0].State != ThreadComplete {
		t.Fatal("idle exit prevented resume")
	}
}

func TestThreadReclaimVisibleTerminal(t *testing.T) {
	var records []ThreadRecord
	for i := 0; i < threadReplayTurns; i++ {
		state := ThreadQueued
		if i >= threadReplayTurns-threadTurns {
			state = ThreadRefused
		}
		records = append(records, ownerRecord(uint64(i+1), fmt.Sprint(i), state))
	}
	records = append(records, ownerRecord(threadReplayTurns+1, "new", ThreadRunning),
		eventRecord(threadReplayTurns+2, ct.Event{Kind: ct.EventResult, TurnID: "new"}),
		ownerRecord(threadReplayTurns+3, "0", ThreadRunning))
	got := ProjectThread(records)
	if got.Resync || !got.Truncated || len(got.Turns) != threadTurns || got.Turns[threadTurns-1].State != ThreadComplete {
		t.Fatal("lost replay at display eviction")
	}
}

func TestThreadProposal(t *testing.T) {
	const proposal = "MARSHAL_PROPOSAL synthetic"
	start := ownerRecord(1, "a", ThreadRunning)
	check := func(rs []ThreadRecord, want string, state ThreadState) {
		t.Helper()
		got := ProjectThread(rs)
		data, err := json.Marshal(got)
		if err != nil || bytes.Contains(data, []byte("synthetic")) || got.Resync || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != 1 {
			t.Fatal("proposal exposed or block lost")
		}
		if b := got.Turns[0].Blocks[0]; b.Text != want || b.ID != 2 || b.State != state {
			t.Fatal("unexpected assistant prose or state")
		}
	}
	check([]ThreadRecord{start, textRecord(2, ct.EventText, proposal)}, "", ThreadComplete)
	check([]ThreadRecord{start, textRecord(2, ct.EventText, "M")}, "M", ThreadComplete)
	for i := 1; i < len("MARSHAL_PROPOSAL"); i++ {
		records := []ThreadRecord{start, textRecord(2, ct.EventTextDelta, "before\n  "+proposal[:i]), textRecord(3, ct.EventTextDelta, proposal[i:])}
		check(records[:2], "before", ThreadStreaming)
		check(records, "before", ThreadStreaming)
		check(append(records, ownerRecord(4, "a", ThreadInterrupted)), "before", ThreadInterrupted)
		check(append(records, textRecord(4, ct.EventText, "first\n"+proposal+"\nlast")), "first\nlast", ThreadComplete)
	}
}

// Synthetic credential shapes, assembled from pieces so that no complete
// value appears in the source.
func threadSynthetic(parts ...string) string { return strings.Join(parts, "") }

func TestThreadPartialTokens(t *testing.T) {
	unit := "Q7"
	for _, tc := range []struct{ name, prefix, full string }{
		{"github", "gh" + "p_", threadSynthetic("gh", "p_", strings.Repeat(unit, 10))},
		{"github pat", "github" + "_pat_", threadSynthetic("github", "_pat_", strings.Repeat(unit, 10))},
		{"openai", "sk" + "-", threadSynthetic("sk", "-", strings.Repeat(unit, 10))},
		{"openai hyphen", "sk" + "-", threadSynthetic("sk", "-", strings.Repeat(unit, 7), "Q-", strings.Repeat(unit, 4))},
		{"aws", "AK" + "IA", threadSynthetic("AK", "IA", strings.Repeat(unit, 8))},
		{"slack", "xo" + "xb-", threadSynthetic("xo", "xb-", strings.Repeat(unit, 6))},
		{"slack hyphen", "xo" + "xb-", threadSynthetic("xo", "xb-", strings.Repeat(unit, 4), "Q-", strings.Repeat(unit, 3))},
		{"oauth hyphen", "ya" + "29.", threadSynthetic("ya", "29.", strings.Repeat(unit, 7), "Q-", strings.Repeat(unit, 4))},
		{"oauth", "ya" + "29.", threadSynthetic("ya", "29.", strings.Repeat(unit, 10))},
		{"jwt", "ey" + "J", threadSynthetic("ey", "J", strings.Repeat(unit, 5), ".", strings.Repeat(unit, 5), ".", strings.Repeat(unit, 5))},
		{"bearer", "Bearer ", threadSynthetic("Bearer ", strings.Repeat(unit, 8))},
		{"private key", "-----BEGIN PRIVATE" + " KEY-----\n", threadSynthetic("-----BEGIN PRIVATE", " KEY-----\n", strings.Repeat(unit, 32), "\n", unit, unit, "\n-----END PRIVATE", " KEY-----")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			leaked := func(data []byte) bool {
				return bytes.Contains(data, []byte(tc.full[:len(tc.prefix)+1])) || bytes.Contains(data, []byte(unit))
			}
			for i := len(tc.prefix); i < len(tc.full); i++ {
				left := "Use " + tc.full[:i]
				start := ownerRecord(1, "a", ThreadRunning)
				start.Turn.Text = left
				records := []ThreadRecord{start, textRecord(2, ct.EventTextDelta, left)}
				check := func(rs []ThreadRecord, state ThreadState, gap bool) {
					t.Helper()
					got := ProjectThread(rs)
					data, err := json.Marshal(got)
					if err != nil || leaked(data) || got.Resync != gap || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != 1 || got.Turns[0].Blocks[0].State != state {
						t.Fatalf("split %d: unsafe or missing snapshot", i)
					}
				}
				check(records, ThreadStreaming, false)
				check(append(records, eventRecord(3, ct.Event{Kind: ct.EventExit, TurnID: "a"})), ThreadInterrupted, false)
				stop := start
				stop.Seq, stop.State = 3, ThreadInterrupted
				check(append(records, stop), ThreadInterrupted, false)
				check(append(records, textRecord(3, ct.EventText, left)), ThreadComplete, false)
				check([]ThreadRecord{start, textRecord(2, ct.EventText, left)}, ThreadComplete, false)
				check(append(records, textRecord(4, ct.EventTextDelta, tc.full[i:])), ThreadUnavailable, true)
				check(append(records, textRecord(3, ct.EventTextDelta, tc.full[i:]), eventRecord(4, ct.Event{Kind: ct.EventExit, TurnID: "a"})), ThreadInterrupted, false)
				check(append(records, textRecord(3, ct.EventText, "Use "+tc.full)), ThreadComplete, false)
			}
			start := ownerRecord(1, "a", ThreadRunning)
			start.Turn.Text = "Use " + tc.full
			if data, _ := json.Marshal(ProjectThread([]ThreadRecord{start})); leaked(data) {
				t.Fatal("complete prompt leaked")
			}
		})
	}
}

func TestThreadCookies(t *testing.T) {
	value := "z" + "q=1"
	for _, full := range []string{"Cookie: " + value, "Set-Cookie: " + value + "; Path=/", "cookie:" + value, "SET-COOKIE:\t" + value} {
		header := full[:strings.Index(full, value)]
		start := ownerRecord(1, "a", ThreadRunning)
		start.Turn.Text = full
		check := func(rs []ThreadRecord, state ThreadState, gap bool) {
			t.Helper()
			got := ProjectThread(rs)
			data, err := json.Marshal(got)
			if err != nil || bytes.Contains(data, []byte(value[:2])) || got.Resync != gap || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != 1 || got.Turns[0].Blocks[0].State != state {
				t.Fatalf("%q: cookie exposed", header)
			}
		}
		check([]ThreadRecord{start, textRecord(2, ct.EventText, "Sent "+full)}, ThreadComplete, false)
		for i := 1; i < len(full); i++ {
			records := []ThreadRecord{start, textRecord(2, ct.EventTextDelta, full[:i]), textRecord(3, ct.EventTextDelta, full[i:])}
			check(records, ThreadStreaming, false)
			check(records[:2], ThreadStreaming, false)
			check(append(records, eventRecord(4, ct.Event{Kind: ct.EventExit, TurnID: "a"})), ThreadInterrupted, false)
			check(append(records[:2:2], eventRecord(3, ct.Event{Kind: ct.EventExit, TurnID: "a"})), ThreadInterrupted, false)
			check(append(records[:2:2], textRecord(4, ct.EventTextDelta, full[i:])), ThreadUnavailable, true)
		}
	}
}

func TestThreadOrdinaryProse(t *testing.T) {
	for _, text := range []string{"Travel to Asia", "Bake a cookie", "Read the cookie jar notes", "Store the key in a vault", "Use a skill",
		"Explain Bearer authentication here", "The bearer of good news", "run --verbose after", "Read about ?type=short",
		"Open http://localhost:8080/docs", "http://example.invalid:9000/", "https://dev.invalid:8443/a?type=short",
		"Visit http://localhost:8080.", "[preview](http://localhost:8080)", "Open http://localhost:8080/@scope/pkg.",
		"http://localhost:8080/docs/page@v2", "[preview](http://localhost:8080/@scope/pkg)", "http://localhost:8080/?tab=@dev",
		"Visit http://localhost:3000", "http://[" + net.IPv6loopback.String() + "]:8080/docs", "https://dev.invalid:443#section", "Run MARSHAL_MODE=manual",
		"[\n  \"--verbose\",\n  \"details\"\n]"} {
		checkThreadMask(t, text, "", text, true)
		checkThreadMask(t, text[:len(text)/2], text[len(text)/2:], text, true)
		got := ProjectThread([]ThreadRecord{ownerRecord(1, "a", ThreadRunning), textRecord(2, ct.EventText, text)})
		if got.Resync || got.Turns[0].Blocks[0].Text != text {
			t.Fatal("ordinary prose withheld")
		}
	}
}

func TestThreadManualProtocol(t *testing.T) {
	protocol, err := constitution.ManualPlanningProtocol()
	if err != nil {
		t.Fatal("manual protocol unavailable")
	}
	var lines []string
	for _, line := range strings.Split(protocol, "\n") {
		if line = strings.TrimSpace(line); len(line) >= threadProtocolLine && !strings.Contains(line, "MARSHAL PROTOCOL") {
			lines = append(lines, line)
		}
	}
	if len(lines) < 5 {
		t.Fatalf("too few instruction lines: %d", len(lines))
	}
	for index, line := range lines {
		words := strings.Fields(line)
		wrapped := strings.Join(words[:len(words)/2], " ") + "\n  " + strings.Join(words[len(words)/2:], " ")
		start := ownerRecord(1, "a", ThreadRunning)
		check := func(rs []ThreadRecord, prompt bool, split int) {
			t.Helper()
			got := ProjectThread(rs)
			if got.Resync || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != 1 {
				t.Fatalf("case %d split %d: resync=%t turns=%d", index, split, got.Resync, len(got.Turns))
			}
			text := got.Turns[0].Blocks[0].Text
			if prompt {
				text = got.Turns[0].Prompt
			}
			if text != redaction.Marker {
				t.Fatalf("case %d split %d: masking failed, prompt=%t state=%s", index, split, prompt, got.Turns[0].Blocks[0].State)
			}
		}
		for _, echo := range []string{line, "Sure.\n" + line + "\nDone.", wrapped} {
			check([]ThreadRecord{start, textRecord(2, ct.EventText, echo)}, false, 0)
			prompt := start
			prompt.Turn.Text = echo
			check([]ThreadRecord{prompt, textRecord(2, ct.EventText, "ok")}, true, 0)
		}
		for _, k := range []int{threadProtocolPrefix, len(line) / 2, len(line) - 1} {
			if k < threadProtocolPrefix {
				continue
			}
			records := []ThreadRecord{start, textRecord(2, ct.EventTextDelta, "Note: "+line[:k])}
			check(records, false, k)
			checkThreadMask(t, "Note: "+line[:k], "", redaction.Marker, true)
			checkThreadMask(t, line[:k], "\n", redaction.Marker, true)
			check([]ThreadRecord{start, textRecord(2, ct.EventText, line[:k])}, false, k)
			check(append(records, ownerRecord(3, "a", ThreadInterrupted)), false, k)
			check(append(records, textRecord(3, ct.EventTextDelta, line[k:])), false, k)
		}
	}
}

// Check a split stream before and after interruption, a sequence gap and
// authoritative replacement. Only structural details belong in failures.
func checkThreadMask(t *testing.T, left, right, want string, complete bool) {
	t.Helper()
	start := ownerRecord(1, "a", ThreadRunning)
	if complete {
		start.Turn.Text = left + right
	}
	records := []ThreadRecord{start, textRecord(2, ct.EventTextDelta, left)}
	if right != "" {
		records = append(records, textRecord(3, ct.EventTextDelta, right))
	}
	next := uint64(len(records) + 1)
	check := func(rs []ThreadRecord, state ThreadState) {
		t.Helper()
		got := ProjectThread(rs)
		if got.Resync != (state == ThreadUnavailable) || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != 1 {
			t.Fatalf("invalid snapshot for %s", state)
		}
		turn := got.Turns[0]
		block := turn.Blocks[0]
		if block.State != state || block.Text != want || (complete && turn.Prompt != want[:min(len(want), threadBytes)]) {
			t.Fatalf("mask or state mismatch for %s at split %d", state, len(left))
		}
	}
	check(records, ThreadStreaming)
	check(append(records, eventRecord(next, ct.Event{Kind: ct.EventExit, TurnID: "a"})), ThreadInterrupted)
	check(append(records, textRecord(next+1, ct.EventTextDelta, "more")), ThreadUnavailable)
	if complete {
		check(append(records, textRecord(next, ct.EventText, left+right)), ThreadComplete)
	}
}

func TestThreadUnicodeKeyHeader(t *testing.T) {
	prefix := strings.Repeat("\u023a", 20)
	checkThreadMask(t, prefix, "-----BEGIN", prefix+redaction.Marker, false)
	checkThreadMask(t, prefix+"-----begin", " PRIVATE KEY-----\nQ", prefix+redaction.Marker, false)
}

func TestThreadTokenEndingHyphen(t *testing.T) {
	body := func(n int) string { return strings.Repeat("Q", n-1) + "-" }
	for i, token := range []string{
		threadSynthetic("sk", "-", body(16)),
		threadSynthetic("xo", "xb-", body(10)),
		threadSynthetic("ya", "29.", body(16)),
		threadSynthetic("AI", "za", body(35)),
		threadSynthetic("ey", "J", body(8), ".", body(8), ".", body(8)),
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			checkThreadMask(t, token[:5], token[5:], redaction.Marker, true)
			pads := []int{0, threadBytes - len(token) + 1}
			if i == 0 { // masking a text of this size takes a moment
				pads = append(pads, threadTextBytes-len(token)+1)
			}
			for _, pad := range pads {
				before := strings.Repeat(" ", pad)
				want := before + redaction.Marker + " after"
				checkThreadMask(t, before+token, " after", want[:min(len(want), threadTextBytes)], true)
			}
		})
	}
}

func TestThreadAccountEmail(t *testing.T) {
	address := threadSynthetic("Sample", "@", "Example.invalid")
	const masked = "sam…@example.invalid"
	for split := 1; split < len(address); split++ {
		checkThreadMask(t, "Account "+address[:split], address[split:]+" here", "Account "+masked+" here", true)
		checkThreadFinalSplit(t, "Account "+address+" here", len("Account ")+split, func(left, right string) bool {
			want := "Account " + string([]rune(masked)[:min(split, 4)+max(0, split-len("Sample"))])
			return left == want && left+right == "Account "+masked+" here"
		})
	}
	checkThreadMask(t, "Sample", "@", redaction.Marker, false)
	checkThreadMask(t, "Sample@", "Ex", "sam…@ex", false)
	checkThreadMask(t, "X@", "Example.invalid", "…@example.invalid", true)
	pad := strings.Repeat(" ", threadTextBytes-6)
	checkThreadMask(t, pad+"Sample", "@Example.invalid", pad+"sam…", true)
	pad = strings.Repeat(" ", threadBytes-6)
	checkThreadMask(t, pad+"Sample", "@Example.invalid", pad+"sam…@example.invalid", true)
	got := ProjectThread([]ThreadRecord{ownerRecord(1, "a", ThreadRunning),
		eventRecord(2, ct.Event{Kind: ct.EventToolUse, TurnID: "a", ToolID: "tool", ToolName: address})})
	if got.Resync || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != 1 || got.Turns[0].Blocks[0].Text != masked {
		t.Fatal("tool name masking failed")
	}
}

func TestThreadCredentialSplits(t *testing.T) {
	// Every synthetic value uses sentinel characters outside the surrounding
	// prose and markers. Check decoded fields without logging their contents.
	for _, tc := range []struct{ name, prefix, value, suffix string }{
		{"flag", "run --token ", "QXZ", " after"},
		{"quoted", "run --password ", "\"QX XZ\"", " after"},
		{"equals", "run --api-key=", "QXZ", " after"},
		{"quoted equals", "run --token=", "'QX XZ'", " after"},
		{"array", `["--token",`, `"QXZ"`, "]"},
		{"pretty array", "[\n  \"--token\",\n  ", "\"QXZ\"", "\n]"},
		{"nested array", "{\n \"args\": [\"run\",\n \"--api-key\"\n ,\n ", "\"QX\\\" Z\"", "\n ]\n}"},
		{"marshal env", "env MARSHAL_MCP_" + "TOKEN=", strings.Repeat("QXZ", 9), " after"},
		{"control boundary", "status\rMARSHAL_MCP_" + "TOKEN=", "QXZ", " after"},
		{"assignment boundary", "status\rpassword=", "QXZ", " after"},
		{"invisible boundary", "status\u200bMARSHAL_MCP_" + "TOKEN=", "QXZ", " after"},
		{"color boundary", "status\x1b[38:5:1mMARSHAL_MCP_" + "TOKEN=", "QXZ", " after"},
		{"mixed controls", "status\rMARSHAL_\x00MCP_" + "TOKEN=", "Q\x1b[2KXZ", " after"},
		{"mixed password", "status\rpass\x00word=", "QXZ", " after"},
		{"mixed authorization", "status\u200bAuthor\x1b[2Kization: Basic ", "QXJ", " after"},
		{"mixed token", "status\x1b[2Kgh\x00p_", "QXZ", " after"},
		{"continued assignment", "MARSHAL_MCP_" + "TOKEN=", "Q\\\nXZ", " after"},
		{"continued password", "password=\\\r\n  ", "Q\\\r\nXZ", " after"},
		{"concatenated assignment", "password=", "Q'XZ'", " after"},
		{"escaped assignment", "password=", `Q\ XZ`, " after"},
		{"escaped equals", `"password\u003d`, "QXZ", ` after"`},
		{"escaped property", `{"p\u0061ssword":`, `"Q XZ"`, `,"ok":true}`},
		{"formatted property", "{\n  \"passwor\\u0064\" :\n  ", `"Q\" XZ"`, "\n}"},
		{"escaped numeric property", `{"passw\u006frd":`, "777", "}"},
		{"escaped w property", `{"pass\u0077ord":`, "888", "}"},
		{"escaped board", `"http://localhost:8080/?t\u003d`, "QXZ", `"`},
		{"escaped colon", `"password\u003A`, "QXZ", ` after"`},
		{"escaped command", `{"cmd":"password\u003D`, `\"Q XZ\"`, ` after"}`},
		{"contraction", "Don't paste MARSHAL_MCP_" + "TOKEN=", "'QXZ'", " after"},
		{"possessive", "Users' notes MARSHAL_MCP_" + "TOKEN=", "'Q XZ'", " after"},
		{"netrc", "machine host.invalid login user password ", "QXZ", " after"},
		{"default netrc", "default\npassword ", "QXZ", " after"},
		{"single continued", "run '--token' \\\n  ", "'Q XZ'", " --verbose details"},
		{"double continued", "run \"--token\" \\\n\t", "QXZ", " --verbose details"},
		{"single continued CRLF", "run '--token' \\\r\n\t", "QXZ", " --verbose details"},
		{"double continued CRLF", "run \"--token\" \\\r\n  ", "\"Q XZ\"", " --verbose details"},
		{"encoded command", `{"cmd":"run --token=`, `\"Q XZ\"`, ` after"}`},
		{"encoded nested quote", `{"cmd":"run --token `, `\"Q\\\" XZ\"`, ` after"}`},
		{"encoded multiline", "{\n  \"cmd\": \"run --token=", `\"Q\nXZ\"`, "\"\n}"},
		{"encoded delimiter", `{"cmd":"run --token=`, `\u0022Q XZ\u0022`, ` after"}`},
		{"encoded space", `{"cmd":"run --token=`, `Q\\ XZ`, ` after"}`},
		{"structured cookie", `{"Cookie":`, `"id=Q XZ"`, `,"ok":true}`},
		{"formatted cookie", "{\n  \"Set-Cookie\" :\n  ", `"id=Q\" XZ; Path=/"`, "\n}"},
		{"key with token", threadSynthetic("-----BEGIN PRIVATE", " KEY-----\ney", "J"), strings.Repeat("Q", 20) + "\n" + strings.Repeat("XZ", 12), threadSynthetic("\n-----END PRIVATE", " KEY-----\nafter")},
		{"quoted argument", `"--token=`, "QXZ", `" followed by ordinary prose`},
		{"quoted array argument", `["--token=`, "Q XZ", `","--verbose","details"]`},
		{"board color", "http://localhost:8080/?t=", "Q\x1b[38:2::1:2:3mX\x1b[2KZ", " after"},
		{"quoted suffix", `run "--token=`, `Q"XZ`, " --verbose details"},
		{"quoted segments", `run '--token=`, `Q'"X"Z`, " --verbose details"},
		{"continued head", "run --token\\\n ", "QXZ", " --verbose details"},
		{"continued quoted head", "run '--token'\\\r\n ", "QXZ", " --verbose details"},
		{"lowercase access key", threadSynthetic("ak", "ia"), strings.Repeat("qxz", 6), " after"},
		{"mixed prefix", threadSynthetic("aK", "Ia"), strings.Repeat("QxZ", 6), " after"},
		{"mixed access key", threadSynthetic("AK", "IA"), strings.Repeat("qxz", 6), " after"},
		{"continued flag", "run --token \\\n  ", "QXZ", " after"},
		{"continued equals", "run --api-key=\\\r\n", "QXZ", " after"},
		{"continued word", "run --secret ", "Q\\\nXZ", " after"},
		{"multiline single", "run --password ", "'Q\nXZ'", " after"},
		{"multiline double", "run --token=", "\"Q\\\"\nXZ\"", " after"},
		{"joined quoted", "run --token ", "Q'X\nZ'", " after"},
		{"continued quoted", "run --token \\\n ", "\"Q\nXZ\"", " after"},
		{"numeric", `{"token":`, "777", "}"},
		{"formatted numeric", "{\n  \"password\" :\n  ", "-77.77e+7", "\n}"},
		{"quoted fragment", "Use \"gh" + "p_", "QXZ", "\" after"},
		{"code fragment", "Use `sk" + "-", "QXZ", "` after"},
		{"sentence fragment", "Use ya" + "29.", "QXZ", ". See notes."},
		{"marshal controls", "MARSHAL_MCP_\x00TOKEN=", "Q\x1b[32mXZ", " after"},
		{"board controls", "http://localhost:8080/?t=", "Q\x00X\u200bZ", " after"},
		{"base64", "Use Bearer ", "Q+/XZZQXZZQ/X+Z==", " after"},
		{"base64 suffix", "Use bearer ", strings.Repeat("Q", 12) + "/X+Z==", " after"},
		{"uri", "redis" + "://:", "QXZ", "@host.invalid"},
		{"unfinished key", threadSynthetic("-----BEGIN PRIVATE", " KEY-----\n"), "QXZ", ""},
		{"fragment", "?t=", "QXZ", " after"},
		{"parameter", "&token=", "QX%2FZ", " after"},
		{"escaped", "\\u0026t=", "QXZ", " after"},
		{"wrapped", "https://host.invalid/?\n│ t=", "QX\n│ XZ", " after"},
		{"escaped authorization", `"Authorization\u003a Basic `, "QXJ", ` after"`},
		{"escaped header name", `{"h":"\u0041uthor\u0069zation\u003A Basic `, "QXJ", ` after"}`},
		{"escaped array flag", `["--to\u006ben",`, `"QXZ"`, "]"},
		{"escaped pretty array", "[\n  \"run\",\n  \"--api\\u002dkey\"\n  ,\n  ", "\"Q\\\" XZ\"", "\n]"},
		{"escaped open array", `["run","--passwor\u0064","`, "QXZ", ""},
		{"continued flag name", "run --to\\\nken ", "QXZ", " after"},
		{"continued flag name CRLF", "run --api-\\\r\nkey=", "QXZ", " after"},
		{"continued assignment name", "pass\\\nword=", "QXZ", " after"},
		{"continued env name CRLF", "MARSHAL_MCP_TO" + "\\\r\nKEN=", "QXZ", " after"},
		{"encoded continued flag name", `{"cmd":"run --to\\\nken `, "QXZ", ` after"}`},
		{"encoded continued CRLF name", `{"cmd":"run --api-\\\r\nkey `, "QXZ", ` after"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sentinels := "QXZqxz7"
			switch tc.value {
			case "QXJ": // The header itself contains z.
				sentinels = "QXJqxj7"
			case "888": // The incomplete escape can expose a literal 7.
				sentinels = "QXZqxz8"
			}
			if strings.ContainsAny(tc.prefix+tc.suffix+redaction.Marker, sentinels) {
				t.Fatal("sentinel overlaps nonsecret text")
			}
			full := tc.prefix + tc.value + tc.suffix
			check := func(records []ThreadRecord, state ThreadState, split int) {
				t.Helper()
				got := ProjectThread(records)
				if got.Resync != (state == ThreadUnavailable) || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != 1 {
					t.Fatalf("missing snapshot at %d (%s)", split, state)
				}
				turn := got.Turns[0]
				block := turn.Blocks[0]
				if block.ID != 2 || block.State != state || strings.ContainsAny(block.Text+turn.Prompt, sentinels) {
					t.Fatalf("unsafe snapshot or invalid block at %d (%s)", split, state)
				}
			}
			for i := 1; i <= len(full); i++ {
				start := ownerRecord(1, "a", ThreadRunning)
				start.Turn.Text = full[:i]
				rs := []ThreadRecord{start, textRecord(2, ct.EventTextDelta, full[:i])}
				check(rs, ThreadStreaming, i)
				check(append(rs, eventRecord(3, ct.Event{Kind: ct.EventExit, TurnID: "a"})), ThreadInterrupted, i)
				stop := start
				stop.Seq, stop.State = 3, ThreadInterrupted
				check(append(rs, stop), ThreadInterrupted, i)
				check(append(rs, textRecord(4, ct.EventTextDelta, "more")), ThreadUnavailable, i)
				check(append(rs, textRecord(3, ct.EventText, full[:i])), ThreadComplete, i)
				check([]ThreadRecord{start, textRecord(2, ct.EventText, full[:i])}, ThreadComplete, i)
				check(append(rs, textRecord(3, ct.EventText, full)), ThreadComplete, i)
				replaced := append(rs, textRecord(3, ct.EventText, full))
				check(append(replaced, eventRecord(4, ct.Event{Kind: ct.EventExit, TurnID: "a"})), ThreadComplete, i)
				corrected := ProjectThread(append(rs, textRecord(3, ct.EventText, "ordinary reply")))
				if corrected.Resync || corrected.Turns[0].Blocks[0].Text != "ordinary reply" {
					t.Fatalf("correction lost at %d", i)
				}
				if i < len(full) {
					check(append(rs, textRecord(3, ct.EventTextDelta, full[i:])), ThreadStreaming, i)
					checkThreadFinalSplit(t, full, i, func(left, right string) bool {
						return !strings.ContainsAny(left+right, sentinels)
					})
				}
			}
			start := ownerRecord(1, "a", ThreadRunning)
			start.Turn.Text = strings.Repeat(" ", threadBytes-len(tc.prefix)-2) + full
			check([]ThreadRecord{start, textRecord(2, ct.EventText, start.Turn.Text)}, ThreadComplete, threadBytes)
		})
	}
}

func TestThreadCredentialContext(t *testing.T) {
	checkThreadMask(t, "Use `sk"+"-", "QXZ` after", "Use `"+redaction.Marker+"` after", true)
	checkThreadMask(t, "open http://localhost:8080/Sample", "@Example.invalid", "open http://localhost:8080/sam…@example.invalid", true)
	checkThreadMask(t, "env MARSHAL_MCP_"+"TOKEN=", "QXZ after", "env "+redaction.Marker+" after", true)
	checkThreadMask(t, "run --token ", "QXZ for Sample@Example.invalid", "run --token [redacted] for sam…@example.invalid", true)
	checkThreadMask(t, "Use Bearer ", "token", "Use "+redaction.Marker, true)
	checkThreadMask(t, "Use Bearer Q+", "/XZ== after", "Use "+redaction.Marker+" after", true)
	checkThreadMask(t, "link ?t=Q", "XZ after", "link "+redaction.Marker+" after", true)
}

func TestThreadFinalBlockOrder(t *testing.T) {
	tool := func(seq uint64, id string) ThreadRecord {
		return eventRecord(seq, ct.Event{TurnID: "a", Kind: ct.EventToolUse, MessageID: "m", ToolID: id, ToolName: "Read"})
	}
	rs := []ThreadRecord{ownerRecord(1, "a", ThreadRunning), textRecord(2, ct.EventTextDelta, "draft"),
		tool(3, "first"), tool(4, "second"), textRecord(5, ct.EventText, "final"), tool(6, "last"),
		textRecord(7, ct.EventText, "more"), eventRecord(8, ct.Event{TurnID: "a", Kind: ct.EventToolResult, ToolID: "first"})}
	for _, tc := range []struct {
		n   int
		ids []uint64
	}{
		{2, []uint64{2}},
		{3, []uint64{3, 2}},
		{5, []uint64{3, 4, 2}},
		{8, []uint64{3, 4, 2, 6, 7}},
	} {
		var replay []ThreadRecord
		for _, r := range rs[:tc.n] {
			replay = append(replay, r, r)
		}
		got := ProjectThread(replay)
		if got.Resync || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != len(tc.ids) || !reflect.DeepEqual(got, ProjectThread(rs[:tc.n])) {
			t.Fatalf("invalid replay through %d", tc.n)
		}
		for i, b := range got.Turns[0].Blocks {
			if b.ID != tc.ids[i] {
				t.Fatalf("wrong block at position %d through %d", i, tc.n)
			}
			if b.ID == 2 {
				text, state := "draft", ThreadStreaming
				if tc.n >= 5 {
					text, state = "final", ThreadComplete
				}
				if b.Text != text || b.State != state {
					t.Fatalf("wrong text replacement through %d", tc.n)
				}
			}
			if tc.n == 8 && b.ID == 3 && b.State != ThreadComplete {
				t.Fatal("tool result lost after reordering")
			}
		}
	}
}

func TestThreadToolNamePrivacy(t *testing.T) {
	for _, name := range []string{threadSynthetic("gh", "p_", "Q"), threadSynthetic("MARSHAL_MCP_", "TOKEN=", "Q")} {
		got := ProjectThread([]ThreadRecord{ownerRecord(1, "a", ThreadRunning),
			eventRecord(2, ct.Event{Kind: ct.EventToolUse, TurnID: "a", ToolID: "call", ToolName: name})})
		if got.Resync || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != 1 || got.Turns[0].Blocks[0].Text != redaction.Marker {
			t.Fatal("tool name exposed")
		}
	}
}

func TestThreadBoardWraps(t *testing.T) {
	for _, head := range []string{`"http://localhost:8080/?t\u003d`, `"http:\/\/localhost:8080/\u003ft\u003D`, `"\u0026token\u003d`} {
		for _, n := range []int{1, 3, 43} {
			full := head + strings.Repeat("Q", n) + `" after`
			for split := 1; split < len(full); split++ {
				checkThreadFinalSplit(t, full, split, func(left, right string) bool {
					return !strings.Contains(left+right, "Q") && strings.HasSuffix(left+right, " after")
				})
			}
		}
	}
	for n, wrap := range []string{" \x1b[0m│\r\n│\x1b[32m ", "\x1b[38:2::1:2:3m", "\x1b[2K", "\u009bK"} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			checkThreadBoardWrap(t, wrap)
		})
	}
}

func checkThreadBoardWrap(t *testing.T, wrap string) {
	base := "http://localhost:12345/?t="
	link := base + strings.Repeat("Q", 43)
	for i := 0; i <= len(link); i++ {
		left, right := link[:i]+wrap, link[i:]+"#architecture"
		start := ownerRecord(1, "a", ThreadRunning)
		start.Turn.Text = left + right
		rs := []ThreadRecord{start, textRecord(2, ct.EventTextDelta, left), textRecord(3, ct.EventTextDelta, right)}
		check := func(records []ThreadRecord, state ThreadState) {
			t.Helper()
			got := ProjectThread(records)
			if got.Resync != (state == ThreadUnavailable) || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != 1 {
				t.Fatalf("missing block at wrap %d", i)
			}
			b := got.Turns[0].Blocks[0]
			if b.State != state || strings.Contains(got.Turns[0].Prompt+b.Text, "Q") {
				t.Fatalf("unsafe board wrap %d in %s", i, state)
			}
		}
		check(rs[:2], ThreadStreaming)
		check(rs, ThreadStreaming)
		stop := start
		stop.Seq, stop.State = 4, ThreadInterrupted
		check(append(rs, stop), ThreadInterrupted)
		check(append(rs, eventRecord(4, ct.Event{Kind: ct.EventExit, TurnID: "a"})), ThreadInterrupted)
		check(append(rs, textRecord(5, ct.EventTextDelta, "later")), ThreadUnavailable)
		check(append(rs, textRecord(4, ct.EventText, left+right)), ThreadComplete)
		check([]ThreadRecord{start, textRecord(2, ct.EventText, left+right)}, ThreadComplete)
	}
}

func TestThreadBoundedOrder(t *testing.T) {
	prefix := []ThreadRecord{ownerRecord(1, "a", ThreadRunning)}
	for len(prefix) < threadBlocks {
		prefix = append(prefix, textRecord(uint64(len(prefix)+1), ct.EventText, "before"))
	}
	tool := func(seq uint64, msg, id string) ThreadRecord {
		return eventRecord(seq, ct.Event{TurnID: "a", Kind: ct.EventToolUse, MessageID: msg, ToolID: id, ToolName: "Read"})
	}
	result := func(seq uint64, id string) ThreadRecord {
		return eventRecord(seq, ct.Event{TurnID: "a", Kind: ct.EventToolResult, ToolID: id})
	}
	const next = threadBlocks + 1
	for _, streamed := range []bool{false, true} {
		rs := slices.Clone(prefix)
		if streamed {
			rs = append(rs, textRecord(next, ct.EventTextDelta, "draft"))
		}
		n := uint64(len(rs) + 1)
		rs = append(rs, tool(n, "m", "first"), textRecord(n+1, ct.EventText, "final"), result(n+2, "first"))
		got := ProjectThread(append(rs, rs...))
		if got.Resync || !got.Truncated || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != threadBlocks {
			t.Fatalf("invalid prefix, streamed=%t", streamed)
		}
		want := ThreadBlock{ID: n, Kind: ct.EventToolUse, State: ThreadComplete, Text: "Read"}
		b := got.Turns[0].Blocks
		answer := ThreadBlock{ID: next + 1, Kind: ct.EventText, State: ThreadComplete, Text: "final"}
		if streamed {
			answer.ID = next
		}
		if b[threadBlocks-2] != want || b[threadBlocks-1] != answer {
			t.Fatalf("lost tool or final answer, streamed=%t", streamed)
		}
	}
	// A separate call now stays visible after the replaced draft.
	// Its result must be accepted exactly once, even if already resolved.
	for _, early := range []bool{false, true} {
		rs := append(slices.Clone(prefix[:threadBlocks-1]), textRecord(threadBlocks, ct.EventTextDelta, "draft"), tool(next, "other", "hidden"))
		if early {
			rs = append(rs, result(next+1, "hidden"))
		}
		n := uint64(len(rs) + 1)
		rs = append(rs, tool(n, "m", "first"), textRecord(n+1, ct.EventText, "final"))
		if !early {
			rs = append(rs, result(n+2, "hidden"))
		}
		got := ProjectThread(rs)
		if got.Resync || !got.Truncated || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != threadBlocks {
			t.Fatal("lost displaced tool correlation")
		}
		b := got.Turns[0].Blocks
		if b[threadBlocks-3].ID != n || b[threadBlocks-3].State != ThreadRunning ||
			b[threadBlocks-2] != (ThreadBlock{ID: threadBlocks, Kind: ct.EventText, State: ThreadComplete, Text: "final"}) ||
			b[threadBlocks-1] != (ThreadBlock{ID: next, Kind: ct.EventToolUse, State: ThreadComplete, Text: "Read"}) ||
			!ProjectThread(append(rs, result(uint64(len(rs)+1), "hidden"))).Resync {
			t.Fatal("displaced result changed retained blocks or allowed duplicate")
		}
	}
}

func TestThreadRelatedFinals(t *testing.T) {
	const value = "QXZ"
	for n, head := range []string{"Authorization: Basic ", "password=", "status\rpass\x00word=", "run --token ", `{"Cookie":"`} {
		for split := 1; split < len(head+value); split++ {
			full := head + value
			rs := []ThreadRecord{ownerRecord(1, "a", ThreadRunning), textRecord(2, ct.EventTextDelta, full),
				textRecord(3, ct.EventText, full[:split]),
				eventRecord(4, ct.Event{Kind: ct.EventToolUse, TurnID: "a", MessageID: "m", ToolID: "call", ToolName: "Read"}),
				textRecord(5, ct.EventText, full[split:])}
			other := textRecord(6, ct.EventText, "ordinary reply")
			other.Event.MessageID = "other"
			rs = append(rs, other, eventRecord(7, ct.Event{Kind: ct.EventExit, TurnID: "a"}))
			for k := 2; k <= len(rs); k++ {
				got := ProjectThread(rs[:k])
				if got.Resync || got.Truncated || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != max(1, min(k, 6)-2) {
					t.Fatalf("case %d split %d replay %d lost blocks", n, split, k)
				}
				for i, b := range got.Turns[0].Blocks {
					if b.ID != []uint64{2, 4, 5, 6}[i] || strings.ContainsAny(b.Text, "QXZ") ||
						i == 1 && (b.Kind != ct.EventToolUse || b.Text != "Read") ||
						i == 3 && b.Text != "ordinary reply" || i != 1 && k >= 3 && b.State != ThreadComplete {
						t.Fatalf("case %d split %d replay %d invalid block %d", n, split, k, i)
					}
				}
			}
		}
	}
}

func TestThreadQuotedFlagContext(t *testing.T) {
	for _, tc := range []struct{ left, right string }{
		{`"--token=`, `" followed by ordinary prose`},
		{`'--token=`, `' --verbose details`},
		{`["--token=`, `","--verbose","details"]`},
		{`{"cmd":"run --token=`, ` after","note":"details"}`},
	} {
		checkThreadMask(t, tc.left+"Q", "XZ"+tc.right, tc.left+"[redacted]"+tc.right, true)
	}
}

func TestThreadProtocolPunctuation(t *testing.T) {
	for sourceIndex, load := range []func() (string, error){constitution.MarshalProtocol, constitution.ManualPlanningProtocol} {
		source, err := load()
		if err != nil {
			t.Fatal("protocol unavailable")
		}
		checked := 0
		// Lines that are only words for the owner have no private excerpt.
		for _, prefix := range constitution.ProtocolExcerpts(source, threadProtocolLine, threadProtocolPrefix) {
			for _, suffix := range []string{"…", `"`, " with commentary"} {
				checkThreadMask(t, "Note: "+prefix, suffix, redaction.Marker, true)
			}
			checked++
		}
		if checked < 5 {
			t.Fatalf("too few instruction cases for source %d", sourceIndex)
		}
	}
}

func TestThreadMessageContext(t *testing.T) {
	rs := []ThreadRecord{ownerRecord(1, "a", ThreadRunning),
		textRecord(2, ct.EventTextDelta, "old reply"),
		textRecord(3, ct.EventText, "before\nMARSHAL_PROPOSAL synthetic\nstatus\rpass\x00word="),
		textRecord(4, ct.EventText, "QXZ after"),
		textRecord(5, ct.EventText, " ordinary reply")}
	got := ProjectThread(rs)
	if got.Resync || got.Truncated || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != 3 {
		t.Fatal("invalid related message")
	}
	b := got.Turns[0].Blocks
	if !strings.HasPrefix(b[0].Text, "before\n") || strings.Contains(b[0].Text, "synthetic") ||
		b[1].Text != redaction.Marker+" after" || b[2].Text != " ordinary reply" {
		t.Fatal("related message lost prose or exposed private content")
	}
}

// Check the correlated text on either side of a tool, including an open
// second stream, a gap, interruption and an authoritative replacement.
func checkThreadFinalSplit(t *testing.T, full string, split int, valid func(string, string) bool) {
	t.Helper()
	if !utf8.RuneStart(full[split]) {
		return
	}
	other := textRecord(4, ct.EventText, "ordinary reply")
	other.Event.MessageID = "other"
	rs := []ThreadRecord{ownerRecord(1, "a", ThreadRunning),
		textRecord(2, ct.EventText, full[:split]),
		eventRecord(3, ct.Event{Kind: ct.EventToolUse, TurnID: "a", MessageID: "m", ToolID: "call", ToolName: "Read"}),
		other, textRecord(5, ct.EventTextDelta, full[split:])}
	check := func(records []ThreadRecord, state ThreadState) {
		t.Helper()
		got := ProjectThread(records)
		if got.Resync != (state == ThreadUnavailable) || got.Truncated || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != 4 {
			t.Fatalf("missing related blocks at %d (%s)", split, state)
		}
		b := got.Turns[0].Blocks
		if b[0].ID != 2 || b[0].State != ThreadComplete || b[1].ID != 3 || b[1].Kind != ct.EventToolUse || b[1].Text != "Read" ||
			b[2].ID != 4 || b[2].Text != "ordinary reply" || b[3].ID != 5 || b[3].State != state || !valid(b[0].Text, b[3].Text) {
			t.Fatalf("invalid related text or chronology at %d (%s)", split, state)
		}
	}
	check(rs, ThreadStreaming)
	check(append(rs, ownerRecord(6, "a", ThreadInterrupted)), ThreadInterrupted)
	check(append(rs, textRecord(7, ct.EventTextDelta, "more")), ThreadUnavailable)
	final := textRecord(6, ct.EventText, full[split:])
	rs[4].Event.Text = "discarded draft"
	check(append(rs, final), ThreadComplete)
	check(append(rs, final, eventRecord(7, ct.Event{Kind: ct.EventExit, TurnID: "a"})), ThreadComplete)
	rs[4] = textRecord(5, ct.EventText, full[split:])
	check(rs, ThreadComplete)
}

func TestThreadSharedCredentialFinals(t *testing.T) {
	for _, value := range []string{
		threadSynthetic("ak", "ia", strings.Repeat("qxz", 6)),
		threadSynthetic("AK", "IA", strings.Repeat("qxz", 6)),
		threadSynthetic("aK", "Ia", strings.Repeat("QxZ", 6)),
		threadSynthetic("sk", "-", strings.Repeat("qxz", 6)),
	} {
		full := "before " + value + " after"
		want := "before " + redaction.Marker + " after"
		for i := 1; i < len(full); i++ {
			checkThreadMask(t, full[:i], full[i:], want, true)
			checkThreadFinalSplit(t, full, i, func(left, right string) bool {
				return left+right == want
			})
		}
		checkThreadFinalSplit(t, "before"+value+" after", len("before"), func(left, right string) bool {
			return left == "before" && right == redaction.Marker+" after"
		})
	}
}

func TestThreadRelatedProposals(t *testing.T) {
	proposal := threadSynthetic("MARSHAL_", "PROPOSAL ", "synthetic payload")
	for i := 1; i < len(proposal); i++ {
		rs := []ThreadRecord{ownerRecord(1, "a", ThreadRunning),
			textRecord(2, ct.EventText, "before"),
			textRecord(3, ct.EventText, proposal[:i]),
			textRecord(4, ct.EventTextDelta, proposal[i:])}
		got := ProjectThread(rs)
		if got.Resync || len(got.Turns) != 1 || len(got.Turns[0].Blocks) != 3 {
			t.Fatalf("missing proposal blocks at %d", i)
		}
		b := got.Turns[0].Blocks
		if b[0].Text != "before" || b[1].Text != "" || b[2].Text != "" {
			t.Fatalf("invalid block-edge suppression at %d", i)
		}
		checkThreadFinalSplit(t, proposal, i, func(left, right string) bool {
			return left == "" && right == ""
		})
		checkThreadFinalSplit(t, "before\n  "+proposal+"\nafter", len("before\n  ")+i, func(left, right string) bool {
			return left == "before" && right == "\nafter"
		})
	}
}

func TestThreadArgumentProse(t *testing.T) {
	for _, text := range []string{"task-list", "desk-lamp", "risk-free", "mask-layer", "multitask-list items", "Don't change the user's notes", "Open http://localhost:8080/@scope/pkg.", `"mode\u003dmanual"`, `"see\u003a notes"`,
		`"password\u003`, `{"cmd":"don't change it"}`, "run '--verbose' \\\n  details",
		"run --to\\\nday-list \\\n  details", "Open http://localhost:8080 now", "See http://[::1]:3000, then"} {
		checkThreadMask(t, text, "", text, true)
		for i := 1; i < len(text); i++ {
			checkThreadFinalSplit(t, text, i, func(left, right string) bool {
				return left == text[:i] && right == text[i:]
			})
		}
	}
	for _, head := range []string{`run "--token=Q"XZ`, `run '--token=Q'"X"Z`, "run --token\\\n QXZ", "run '--token'\\\r\n QXZ"} {
		const tail = " --verbose details"
		full := head + tail
		for i := 1; i < len(full); i++ {
			checkThreadFinalSplit(t, full, i, func(left, right string) bool {
				return strings.HasPrefix(left+right, "run ") && strings.HasSuffix(left+right, tail) &&
					!strings.ContainsAny(left+right, "QXZ")
			})
		}
	}
	for _, prefix := range []string{"Don't paste ", "It's here ", "Users' notes "} {
		head := prefix + "MARSHAL_MCP_" + "TOKEN="
		checkThreadMask(t, head, "'QXZ' after", prefix+redaction.Marker+" after", true)
	}
	for _, quote := range []string{"'", "\""} {
		for _, newline := range []string{"\n", "\r\n"} {
			head := "run " + quote + "--token" + quote + " \\" + newline + "  "
			full := head + "QXZ --verbose details"
			for i := 1; i < len(full); i++ {
				checkThreadFinalSplit(t, full, i, func(left, right string) bool {
					return strings.HasPrefix(left+right, "run ") && strings.HasSuffix(left+right, " --verbose details") &&
						!strings.ContainsAny(left+right, "QXZ")
				})
			}
		}
	}
}

// A URI fragment withheld while its block was the last one stays hidden
// when a later block of the same message completes the word with prose.
func TestThreadPendingURIBlocks(t *testing.T) {
	const head, value, tail = "see redis://user:", "QXZ", " and more prose"
	checkThreadMask(t, head, value, "see "+redaction.Marker, true)
	full := head + value + tail
	for split := len(head); split <= len(head+value); split++ {
		checkThreadFinalSplit(t, full, split, func(left, right string) bool {
			return strings.HasPrefix(left, "see ") && strings.HasSuffix(right, tail) &&
				!strings.ContainsAny(left+right, value)
		})
	}
}

// A complete Board credential has a known length. A terminal wrap after
// it starts ordinary text, which must stay visible.
func TestThreadBoardLinkProse(t *testing.T) {
	link := "http://localhost:12345/?t=" + strings.Repeat("Q", 43)
	for _, tail := range []string{"\nDone", "\nDone\nRun the checks\nnext", " \n│ Done"} {
		full := link + tail
		valid := func(text string) bool { return !strings.Contains(text, "Q") && strings.HasSuffix(text, tail) }
		start := ownerRecord(1, "a", ThreadRunning)
		start.Turn.Text = full
		rs := []ThreadRecord{start, textRecord(2, ct.EventTextDelta, full)}
		stop := start
		stop.Seq, stop.State = 3, ThreadInterrupted
		for n, records := range [][]ThreadRecord{rs, append(rs, stop),
			append(rs, eventRecord(3, ct.Event{Kind: ct.EventExit, TurnID: "a"})),
			append(rs, textRecord(4, ct.EventTextDelta, "later")),
			append(rs, textRecord(3, ct.EventText, full)),
			{start, textRecord(2, ct.EventText, full)}} {
			got := ProjectThread(records)
			if len(got.Turns) != 1 || len(got.Turns[0].Blocks) != 1 ||
				!valid(got.Turns[0].Blocks[0].Text) || !valid(got.Turns[0].Prompt) {
				t.Fatalf("board link consumed prose or exposed value in replay %d", n)
			}
		}
		for split := 1; split < len(full); split++ {
			checkThreadFinalSplit(t, full, split, func(left, right string) bool { return valid(left + right) })
		}
	}
}
