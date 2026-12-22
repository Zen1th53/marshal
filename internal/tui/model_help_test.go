package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestOpenCodeModelHelpWorkerOnly(t *testing.T) {
	const id = "opencode/example-free"
	for _, tc := range []struct {
		reply string
		want  []string
	}{
		{openCodeModelsFooter(""), []string{"none chosen", "/model select opencode <model>"}},
		{openCodeModelsFooter(id), []string{id, "new sessions", "marked free"}},
		{openCodeSelectionReply(model.ExecutionModelPreference{Model: id, Revision: 7}),
			[]string{id, "revision 7", "after a check", "/provider check opencode", "Runs already started keep their model"}},
	} {
		for _, want := range append(tc.want, "only be a worker", "cannot be the Marshal") {
			if !strings.Contains(tc.reply, want) {
				t.Errorf("missing %q in %q", want, tc.reply)
			}
		}
		if strings.Contains(tc.reply, "Marshal chat") {
			t.Errorf("implies a chat selection: %q", tc.reply)
		}
	}
}

func TestOpenCodeModelRefusalOnlyShowsKnownMessage(t *testing.T) {
	const line = "/marshal model opencode"
	_, err := (&Workspace{}).marshalSetModel(t.Context(), []string{"opencode"})
	if err == nil || plainCommandError(line, err) != providerspec.OpenCodeWorkerOnly {
		t.Fatalf("expected the worker-only refusal, got %v", err)
	}
	for _, raw := range []string{
		"open /tmp/private.db: " + providerspec.OpenCodeWorkerOnly,
		providerspec.OpenCodeWorkerOnly + "\nopen /tmp/private.db",
	} {
		got := plainCommandError(line, errors.New(raw))
		if strings.Contains(got, "private.db") || strings.Contains(got, "OpenCode cannot") {
			t.Errorf("unexpected raw error or partial match: %q", got)
		}
	}
}

func TestModelLookupBoardFeedback(t *testing.T) {
	// An unknown provider returns usage without consulting any installed CLI.
	args := []string{"list", "unknown-provider"}
	w := &Workspace{uiEvents: make(chan func()), repaint: make(chan struct{}, 1)}
	h := NewCommandHandler(w)
	for _, source := range []string{commandSourceChat, commandSourceWeb} {
		_, _ = h.handleModel(context.WithValue(t.Context(), commandSourceKey{}, source), args)
		if w.answer != "" || len(w.repaint) != 0 {
			t.Fatalf("lookup from %s changed the Board", source)
		}
	}
	ctx, cancel := context.WithCancel(w.stampCommandSource(t.Context()))
	defer cancel()
	if reply, err := h.handleModel(ctx, args); err != nil || !strings.Contains(reply, "Usage:") {
		t.Fatalf("lookup lost its result: %q, %v", reply, err)
	}
	if !strings.Contains(w.answer, "Looking up models") || !strings.Contains(w.answer, "Ctrl+C") || len(w.repaint) == 0 {
		t.Fatalf("missing lookup feedback: %q", w.answer)
	}
	cancel()
	reply, err := h.handleModel(ctx, args)
	if reply != "" || err != context.Canceled || plainCommandError("/model", err) != "/model was canceled." {
		t.Fatalf("canceled lookup returned %q, %v", reply, err)
	}
}
