//go:build linux

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/boardevents"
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
		waitChatEvents()
		lines, err := boardevents.TakeUnseen(runtime.ProjectRoot(), "marshal")
		if err != nil || len(lines) != 1 || !strings.HasSuffix(lines[0], "The owner gave /marshal build t1 on the Board: Building t1.") {
			t.Fatalf("start %s: feed = %q, %v", start, lines, err)
		}
	}
	if _, err := os.Stat(filepath.Join(sub, ".marshal")); !os.IsNotExist(err) {
		t.Fatalf("a stray .marshal was made in the subfolder: %v", err)
	}
}
