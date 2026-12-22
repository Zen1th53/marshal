package webboard

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

// The choices are the project's and the last turn's, the turn only while the
// engine tells what it changed, and they stay when the run on screen changes.
func TestDiffSourcesOfTheProjectAndTheLastTurn(t *testing.T) {
	e := &evidence{run: "run-a", commit: "c1"}
	s := newEvidence(t, false, e)
	s.ConfigureDiffSources(DiffSources{
		List: func(context.Context) ([]DiffChoice, error) { return []DiffChoice{{"tree", "Working tree"}}, nil },
		Read: func(_ context.Context, id string) (DiffPart, error) { return DiffPart{Text: "diff of " + id}, nil },
	})
	turn := ""
	s.ConfigureThread(func() (ThreadSource, bool) { return ThreadSource{Conversation: "chat"}, true })
	s.ConfigureConversation(ConversationControl{Output: func(context.Context, string, uint64) (control.CallOutput, error) {
		if turn == "" {
			return control.CallOutput{}, model.ErrNotFound
		}
		return control.CallOutput{Text: control.Text(turn)}, nil
	}})
	list := func() []DiffChoice {
		t.Helper()
		var reply struct{ Sources []DiffChoice }
		if code := read(t, s, diffSourcesPath, &reply); code != 200 {
			t.Fatalf("sources: %d", code)
		}
		return reply.Sources
	}
	if got := list(); len(got) != 1 || got[0].Label != "Working tree" || strings.Contains(got[0].ID, "tree") {
		t.Fatalf("sources without a turn = %+v", got)
	}
	turn = "+changed by the turn"
	got := list()
	if len(got) != 2 || got[1].Label != "Last turn" {
		t.Fatalf("sources with a turn = %+v", got)
	}
	e.mu.Lock()
	e.run = "run-b"
	e.mu.Unlock()
	for i, want := range []string{"diff of tree", turn} {
		var d DiffReply
		if code := read(t, s, page(got[i].ID), &d); code != 200 || d.Text != want {
			t.Fatalf("%s: %d %+v", got[i].Label, code, d)
		}
	}
	turn = ""
	if code := read(t, s, page(got[1].ID), nil); code != 404 {
		t.Fatalf("a turn that is gone: %d", code)
	}
	if code := read(t, s, page("tree"), nil); code != 400 {
		t.Fatalf("an unsigned source: %d", code)
	}
}
