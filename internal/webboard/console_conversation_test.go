package webboard

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	ct "github.com/Zen1th53/marshal/internal/chattransport"
)

func TestConsoleConversation(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	// Pass encoded v1 frames through stdin, including a rotated token for
	// the same launch. Only the optional replay may supply transcript rows.
	s := Server{actKey: []byte("fixture")}
	b := vm.Board{Top: vm.TopBar{WorkMode: "manual"}, Chat: vm.Chat{Bound: true},
		MarshalSays: vm.MarshalSays{Text: "legacy summary"}}
	state := SettingsState{ProjectID: "project", Fence: "session", Capabilities: []SettingCapability{
		{Op: "run/chat.send", Target: Target{Kind: "run", ID: "run"}, RunID: "run", AttemptID: "launch"},
		{Op: "run/stop", Target: Target{Kind: "run", ID: "session"}, RunID: "session", AttemptID: "board-work-control"},
	}}
	records := []vm.ThreadRecord{
		{SessionID: "session", Seq: 1, Turn: ct.Turn{Owner: true, ID: "turn", Text: "inspect"}, State: vm.ThreadRunning},
		{SessionID: "session", Seq: 2, Event: ct.Event{Kind: ct.EventToolUse, TurnID: "turn", ToolID: "tool", ToolName: "Read"}},
		{SessionID: "session", Seq: 3, Event: ct.Event{Kind: ct.EventTextDelta, TurnID: "turn", MessageID: "message", Text: "working private-value"}},
	}
	var frames []json.RawMessage
	for i := 0; i < 3; i++ {
		if i == 2 {
			b.Top.WorkMode = "auto"
			s.settingsTokens = nil
		}
		f := FromBoard(b)
		f.SettingsActions = s.mintSettingsFrame(state)
		if i > 0 {
			f.Thread = s.threadForFrame("session", records, []string{"private-value"})
		}
		raw, err := encodeFrame(f)
		if err != nil || bytes.Contains(raw, []byte("private-value")) {
			t.Fatal("invalid conversation frame", err)
		}
		frames = append(frames, raw)
	}
	input, err := json.Marshal(frames)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "testdata/console-conversation.cjs", "--frames")
	cmd.Stdin = bytes.NewReader(input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("console conversation: %v\n%s", err, out)
	}
}
