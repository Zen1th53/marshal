package marshal

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/work"
)

// The user adds a task and writes the command of the tests, and the page has both. The
// files of the project are found by name, and the changes since the last message are one
// of the things that can be reviewed. This test starts git, and only git, in a temporary
// folder of its own.
func TestTasksTestsAndSinceTheLastMessage(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("there is no git here")
	}
	folder := t.TempDir()
	r, _ := begin(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, f := startPage(t, r)
	p.do("work", "add", map[string]any{"title": "Make the page", "text": "Write page.html", "done": "It opens"})
	p.do("settings", "command", map[string]any{"text": "make proof"})
	p.do("work", "reload", map[string]any{})
	got := p.ask("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "action": "here", "request": "here"})
	if place, _ := got["place"].(map[string]any); got["status"] != "done" || place["branch"] != "main" {
		t.Fatalf("the place is not told: %v", got)
	}
	p.until("the task and the command", rawHas("Make the page", `"command":"make proof"`))

	if got := p.ask("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "action": "files", "text": "main", "request": "files"}); !strings.Contains(strings.Join(texts(got["files"]), " "), "main.go") {
		t.Fatalf("the file is not found: %v", got)
	}

	p.say(f, "Begin")
	f = p.until("the reply and the branch", func(f frame) bool { return ended(1)(f) && rawHas(`"branch":"main"`)(f) })
	list, _ := r.conversation.Conversations()
	marked := func() bool { // beside the reply the folder was looked at
		all, err := r.ownSources(t.Context(), list[0].ID)
		return err == nil && slices.ContainsFunc(all, func(s work.Source) bool { return s.Kind == "since" })
	}
	for end := time.Now().Add(10 * time.Second); !marked(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the folder was not remembered")
		}
	}
	if err := os.WriteFile(filepath.Join(folder, "later.txt"), []byte("later\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.do("work", "reload", map[string]any{})
	p.until("the changes since then", rawHas("Since the last message"))
	if got := p.get("/api/places/work?own=" + url.QueryEscape("since/"+list[0].ID)); !strings.Contains(got, "later.txt") {
		t.Fatalf("not what changed since then: %s", got)
	}
}
