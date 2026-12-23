package tui

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// The host refuses a request of the confined Marshal by itself exactly when the
// chat's own rules refuse it even with the owner's yes.
func TestHostRefusesWhatTheChatRulesRefuse(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-same-rules", false)
	w.screen = NewScreen(nil)
	setWorkModeQuietly(t, w, marshal.WorkModeAuto)
	withChatHost(t, w)
	fake := hostedFake(t, w)
	if err := launchHostedFake(t, w); err != nil {
		t.Fatal(err)
	}
	type ask struct{ tool, field, value string }
	var asks []ask
	for _, command := range []string{"ls -la", "cat main.go", "go test ./...", "git status", "git log -3", "git diff", "git add .", "git commit -m x",
		"git push", "git reset --hard", "git checkout -b x", "cd sub && git commit -am x", "git -C sub commit -m x", "sudo ls", "su -c ls", "ls; sudo rm -rf x", "sudoku"} {
		asks = append(asks, ask{"Bash", "command", command})
	}
	for _, file := range []string{"main.go", "docs/readme.md", ".git/config", ".marshal/marshal/plan.md", ".marshal/proposals/a.json", "../outside.txt"} {
		for _, tool := range []string{"Write", "Edit", "MultiEdit", "Read"} {
			asks = append(asks, ask{tool, "file_path", file})
		}
	}
	for i, a := range asks {
		id := fmt.Sprintf("ask-%d", i)
		value := a.value
		if a.field == "file_path" {
			value = filepath.Join(w.providerRoot(), value) // the chat works in its planning folder
		}
		input, _ := json.Marshal(map[string]string{a.field: value})
		fake.perms <- chattransport.PermissionAsk{ID: id, Provider: "codex", ToolName: a.tool, Input: input, Summary: value}
		refused := false
		chatWaitFor(t, a.tool+" "+a.value, func() bool {
			if d, answered := fake.decision(id); answered {
				refused = !d.Allow
				return true
			}
			w.permissions.mu.Lock()
			defer w.permissions.mu.Unlock()
			for _, r := range w.permissions.inbox {
				if r.ApprovalBinding == id {
					return true
				}
			}
			return false
		})
		chat := evaluateMarshalConfinement(marshalConfinementRequest{Surface: surfacePermissionAdapter, Provider: "codex", Rights: marshal.RightsReadOnly,
			ExplicitOperatorGrant: true, OwnerAnswer: true, ToolName: a.tool, Command: a.value, TargetPath: a.value})
		if refused == chat.Allowed {
			t.Errorf("%s %q: the host refuses %v, the chat's rules allow %v (%s)", a.tool, a.value, refused, chat.Allowed, chat.Reason)
		}
	}
}
