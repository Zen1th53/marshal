package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// A sudo ask is answered at once with the refusal, shown to the owner in
// Activity, and never becomes an inbox card, in Manual and in Auto. An owner's
// answer that still reaches the decision path does not allow it either.
func TestNativeChatRefusesRootAskAndTellsTheOwner(t *testing.T) {
	for _, mode := range []marshal.WorkMode{marshal.WorkModeManual, marshal.WorkModeAuto} {
		t.Run(string(mode), func(t *testing.T) {
			w, _, root := outsideRunWorkspaceFixture(t, "SESSION-root-"+string(mode))
			setWorkModeQuietly(t, w, mode)
			tr := newOutsideRunChatTransport("sess-root")
			w.attachNativeChat(tr, root, nil, nil, nil, nil, "", false)
			t.Cleanup(w.stopNativeChat)
			shown := func() int {
				w.mu.RLock()
				defer w.mu.RUnlock()
				return strings.Count(w.state.LastOutput, marshal.RootCommandRefusal)
			}
			// Long enough that the inbox summary would cut the sudo part off.
			input, _ := json.Marshal(map[string]string{"command": "make " + strings.Repeat("a-long-target-name ", 10) + "&& sudo make install"})
			ask := chattransport.PermissionAsk{ID: "asked", Provider: "claude", ToolName: "Bash", Input: input, Summary: chattransport.Summarize(input, 160)}
			w.routeChatAsk(ask)
			for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
				if _, ok := tr.decisionFor("asked"); ok {
					break
				}
			}
			if d, ok := tr.decisionFor("asked"); !ok || d.Allow || d.Message != marshal.RootCommandRefusal {
				t.Fatalf("decision %+v (%t)", d, ok)
			}
			if n := len(w.boardInbox()); n != 0 {
				t.Fatalf("%d inbox cards for a command nobody can allow", n)
			}
			if n := shown(); n != 1 {
				t.Fatalf("the owner saw the refusal %d times", n)
			}

			ask.ID = "clicked"
			req := w.chatAskRequest(ask)
			w.chat.mu.Lock()
			w.chat.asks[req.Key()] = ask
			w.chat.mu.Unlock()
			if err := w.decidePermission(t.Context(), req, true, "operator inbox; id=x; blast=low; action=A; result=allow"); err == nil {
				t.Fatal("an owner's click allowed sudo")
			}
			if d, ok := tr.decisionFor("clicked"); !ok || d.Allow || d.Message != marshal.RootCommandRefusal {
				t.Fatalf("clicked decision %+v (%t)", d, ok)
			}

			// The CLI's own deny rule refuses without asking Marshal.
			before := shown()
			tool := func(id, command, result string) {
				w.applyChatEvent(chattransport.Event{Kind: chattransport.EventToolUse, ToolID: id, ToolName: "Bash", ToolInput: command})
				w.applyChatEvent(chattransport.Event{Kind: chattransport.EventToolResult, ToolID: id, IsError: true, Text: result})
			}
			tool("u1", "ls /private", "Permission denied")
			if n := shown() - before; n != 0 {
				t.Fatalf("another command's failure was called a refusal %d times", n)
			}
			tool("u2", "sudo ls", "Permission to use Bash with command sudo ls has been denied.")
			if n := shown() - before; n != 1 {
				t.Fatalf("a refusal by the CLI's own rule was shown %d times", n)
			}
		})
	}
}
