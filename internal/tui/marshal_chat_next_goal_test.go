//go:build linux

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// A Marshal quit while the planner was writing the next goal's plan pack
// (after the bound run closed) leaves the pack behind. The next start
// resumes the chat on a new run and keeps the pack, which holds the
// requirements of record; it used to refuse to start the chat until the
// owner discarded the pack by hand.
func TestMarshalChatResumesNextGoalPackAfterQuit(t *testing.T) {
	for _, otherOpen := range []bool{false, true} {
		name := "closed"
		if otherOpen {
			name = "other-run-open"
		}
		t.Run(name, func(t *testing.T) {
			w := recoveryChatWorkspace(t)
			service := w.runtime.Marshal()
			done := marshal.Run{PlanID: "delivered-plan", PlanVersion: 2, State: marshal.Closed, Settings: marshal.DefaultSettings()}
			if _, err := service.Store.SetMarshalRun(t.Context(), service.ProjectID, "RUN-delivered", done, 0); err != nil {
				t.Fatal(err)
			}
			if otherOpen {
				open := marshal.Run{PlanID: "other-plan", PlanVersion: 2, State: marshal.AwaitingUser, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{{PlanTaskID: "codex", State: marshal.Queued}}}
				if _, err := service.Store.SetMarshalRun(t.Context(), service.ProjectID, "RUN-other-open", open, 0); err != nil {
					t.Fatal(err)
				}
			}
			root := w.providerRoot()
			if err := saveChatBinding(root, chatBinding{Provider: "codex", RunID: "RUN-delivered"}); err != nil {
				t.Fatal(err)
			}
			pack := filepath.Join(root, app.MarshalPackRelativePath)
			if err := os.MkdirAll(pack, 0o700); err != nil {
				t.Fatal(err)
			}
			requirements := filepath.Join(pack, "REQUIREMENTS.md")
			if err := os.WriteFile(requirements, []byte("# Requirements\n- initials(value)\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := w.marshalChat(t.Context())
			t.Cleanup(func() { stopRecoveryDraftWatcher(w) })
			if otherOpen {
				if err == nil || !strings.Contains(err.Error(), "unimported Marshal draft") {
					t.Fatalf("a draft beside another open run must still be refused: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("chat refused after a quit during the next goal: %v", err)
			}
			if _, err := os.Stat(requirements); err != nil {
				t.Fatalf("the next goal's requirements were lost: %v", err)
			}
			got := loadChatBinding(root).RunID
			if got == "" || got == "RUN-delivered" {
				t.Fatalf("chat not bound to a new run for the next goal: %q", got)
			}
			m := w.marshalSession()
			m.mu.Lock()
			watching := m.draftCancel != nil
			m.mu.Unlock()
			if !watching {
				t.Fatal("no draft watcher for the resumed planner's pack")
			}
		})
	}
}
