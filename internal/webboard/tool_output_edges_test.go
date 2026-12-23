package webboard

import (
	"context"
	"net/url"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
)

// The page asks for the output of a call by the key of its row. Only a call of
// the conversation on screen is read; one whose row has left the frame needs
// the key of its turn too. Another conversation gets nothing.
func TestOutputOfACallByItsRow(t *testing.T) {
	s := newEvidence(t, false, &evidence{run: "run-a", commit: "c1"})
	use := func(turn, id string) vm.ThreadRecord {
		return vm.ThreadRecord{Event: chattransport.Event{Kind: chattransport.EventToolUse, TurnID: turn, ToolID: id, ToolName: "Bash"}}
	}
	src := ThreadSource{Session: "s", Conversation: "chat", First: 5, Records: []vm.ThreadRecord{
		{Turn: chattransport.Turn{ID: "m2"}, State: vm.ThreadRunning}, // 6
		use("m2", "a"), // 7
		{Event: chattransport.Event{Kind: chattransport.EventText, TurnID: "m2", Text: "hello"}}, // 8
	}}
	s.ConfigureThread(func() (ThreadSource, bool) { return src, true })
	var asked []uint64
	s.ConfigureConversation(ConversationControl{Output: func(_ context.Context, id string, record uint64) (control.CallOutput, error) {
		if id != "chat" {
			t.Errorf("asked of %q", id)
		}
		asked = append(asked, record)
		if record == 4 {
			return control.CallOutput{}, model.ErrNotFound
		}
		return control.CallOutput{Text: "printed", Shortened: true}, nil
	}})
	for _, c := range []struct {
		name, conversation, turn, block string
		code                            int
		record                          uint64 // 0: the host is not asked
	}{
		{"a call on screen", "chat", "", s.threadKey("s", "t6", "7"), 200, 7},
		{"an earlier call with its turn", "chat", s.threadKey("s", "t2", ""), s.threadKey("s", "t2", "3"), 200, 3},
		{"an earlier call without a kept output", "chat", s.threadKey("s", "t2", ""), s.threadKey("s", "t2", "4"), 404, 4},
		{"an earlier call without its turn", "chat", "", s.threadKey("s", "t2", "3"), 404, 0},
		{"the call of another turn", "chat", s.threadKey("s", "t1", ""), s.threadKey("s", "t2", "3"), 404, 0},
		{"a row that is no call", "chat", "", s.threadKey("s", "t6", "8"), 404, 0},
		{"the key of another conversation's row", "chat", "", s.threadKey("other", "t6", "7"), 404, 0},
		{"another conversation", "elsewhere", "", s.threadKey("s", "t6", "7"), 409, 0},
		{"no conversation", "", "", s.threadKey("s", "t6", "7"), 409, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			asked = nil
			var got ToolOutput
			code := read(t, s, outputPath+"?"+url.Values{"conversation": {c.conversation}, "turn": {c.turn}, "block": {c.block}}.Encode(), &got)
			if code != c.code || code == 200 && (got.Text != "printed" || !got.Cut) {
				t.Fatalf("%d %+v, want %d", code, got, c.code)
			}
			if c.record == 0 && len(asked) != 0 || c.record != 0 && (len(asked) != 1 || asked[0] != c.record) {
				t.Fatalf("the host was asked for %v, want %d", asked, c.record)
			}
		})
	}
}
