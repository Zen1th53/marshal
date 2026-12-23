//go:build linux

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/boardevents"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// The feed is written under the project root the planner's server reads,
// whatever folder Marshal was started in, also through a symlinked path.
func TestBoardCommandReachesTheChatFeedFromASubfolder(t *testing.T) {
	w, runtime := realControlWorkspace(t, "SESSION-chat-feed-root")
	sub := filepath.Join(runtime.ProjectRoot(), "pkg", "deep")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(sub, link); err != nil {
		t.Fatal(err)
	}
	for _, start := range []string{sub, link} {
		w.workDir = start
		w.recordCommandResult("/marshal build t1", "Building t1.", nil)
		w.chatFeed.writer.Wait()
		lines, err := boardevents.TakeUnseen(runtime.ProjectRoot(), "marshal")
		if err != nil || len(lines) != 1 || !strings.HasSuffix(lines[0], "The owner gave /marshal build t1 on the Board: Building t1.") {
			t.Fatalf("start %s: feed = %q, %v", start, lines, err)
		}
	}
	if _, err := os.Stat(filepath.Join(sub, ".marshal")); !os.IsNotExist(err) {
		t.Fatalf("a stray .marshal was made in the subfolder: %v", err)
	}
}

func TestChatFeedFileHasNoSecretAndMarksWorkerText(t *testing.T) {
	w, runtime := realControlWorkspace(t, "SESSION-chat-feed-secret")
	secret := "ghp_" + strings.Repeat("a1B2", 9)
	prev := &MarshalPanel{RunID: "r", run: marshal.Run{Tasks: []marshal.Task{{PlanTaskID: "t1", State: marshal.Dispatched}}}}
	cur := &MarshalPanel{RunID: "r", run: marshal.Run{Tasks: []marshal.Task{{PlanTaskID: "t1", State: marshal.Escalated, EscalationReason: "needs " + secret}}}}
	w.recordChatFeed(taskChangeFeed(prev, cur)...)
	w.chatFeed.writer.Wait()
	raw, err := os.ReadFile(boardevents.Path(runtime.ProjectRoot()))
	if err != nil || strings.Contains(string(raw), secret) {
		t.Fatalf("feed file = %q, %v", raw, err)
	}
	lines, _ := boardevents.TakeUnseen(runtime.ProjectRoot(), "marshal")
	if len(lines) != 1 || !strings.Contains(lines[0], boardevents.ReportedPrefix) {
		t.Fatalf("planner text = %q", lines)
	}
}
