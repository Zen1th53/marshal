//go:build unix

package work

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/work/rework"
)

func TestStoppedOrderKeepsConversation(t *testing.T) {
	n := Needs{Folder: t.TempDir(), WorkersFolder: t.TempDir(), Store: memory(), Conversation: func(string) (Conversation, bool) { return Conversation{Engine: EngineChoice{Engine: "played"}}, true }}
	h := New()
	h.Connect(n)
	defer h.Close()
	h.workers.Git = func(_ context.Context, _ string, args ...string) (string, string, int) {
		switch args[1] {
		case "--show-toplevel":
			return n.Folder, "", 0
		case "--show-prefix":
			return "", "", 0
		case "--verify":
			return "base", "", 0
		case "--quiet":
			return "main", "", 0
		}
		t.Fatal(args)
		return "", "", 1
	}
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), conversationKey{}, "shop"))
	engine, terms, err := h.termsOf(ctx, Worker, EngineChoice{}, false)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	j := &job{id: "catalog", about: about{what: "build", terms: terms}, grown: make(chan struct{})}
	if last := h.build(ctx, j, BuildOrder{Task: Task{Title: "Build catalog"}, Engine: engine, Terms: terms}, nil, rework.Told{}, false); !last.Stopped {
		t.Fatal(last)
	}
	next := New()
	next.Connect(n)
	defer next.Close()
	runs, err := next.SavedRuns()
	if err != nil || len(runs) != 1 || runs[0].State != RunStopped {
		t.Fatal(runs, err)
	}
	if runs[0].Conversation != "shop" {
		t.Fatal("lost the ordering conversation")
	}
}
