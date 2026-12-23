package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

func TestLateHelpDoesNotCoverALaterAnswer(t *testing.T) {
	w := &Workspace{}
	at := func(turn uint64) context.Context {
		return context.WithValue(context.Background(), commandTurnKey{}, turn)
	}
	w.recordCommandResultInTurn(at(2), "/review", "the review", nil)
	w.recordCommandResultInTurn(at(1), "/help", "the help", nil)
	if w.state.LastOutput != "the review" {
		t.Fatalf("shown: %q", w.state.LastOutput)
	}
	w.recordCommandResultInTurn(at(1), "/marshal build a", "Build of a started.", nil)
	if w.state.LastOutput != "Build of a started." {
		t.Fatalf("an order's answer is hidden behind %q", w.state.LastOutput)
	}
}

func TestPromptDrawsTheCaretWhereTheOwnerEdits(t *testing.T) {
	view := console.View{Cols: 30, Rows: 3, Plain: true, Draft: "helo", After: " world"}
	row := StripANSI(view.Render(vm.Board{})[1])
	if !strings.Contains(row, "helo world") || VisibleLen(row) != 30 {
		t.Fatalf("prompt %q", row)
	}
	view.Plain = false
	if row := view.Render(vm.Board{})[1]; !strings.Contains(row, "helo") || !strings.Contains(StripANSI(row), "helo world") {
		t.Fatalf("prompt %q", row)
	}
}

func TestOwnersStopIsKnownAfterARestart(t *testing.T) {
	w := &Workspace{}
	in, run := manualIdleFlow(w, marshal.Queued)
	now := time.Now()
	stopped := marshal.ManualAttempt{RunID: "R-1", TaskID: "order-1", Stage: "build", Started: now, Finished: now, Outcome: "stopped by owner"}
	w.recallManualStop(&MarshalPanel{RunID: "R-1", run: run}, []marshal.ManualAttempt{stopped})
	w.applyManualFlow(&in)
	if from, _ := fromYou(in); !strings.Contains(from, "you stopped it") {
		t.Fatalf("from you = %q", from)
	}
	w = &Workspace{}
	again := marshal.ManualAttempt{RunID: "R-1", TaskID: "order-1", Stage: "build", Started: now}
	w.recallManualStop(&MarshalPanel{RunID: "R-1", run: run}, []marshal.ManualAttempt{again, stopped})
	if w.manualRefused.Load() != nil {
		t.Fatal("a build ordered again still reads as stopped")
	}
}

func TestIdentityRefusalEndsWithItsPause(t *testing.T) {
	w := &Workspace{}
	in, run := manualIdleFlow(w, marshal.Queued)
	w.noteManualRefusal("R-1", "order-1", false, errors.New("Git has no user.name here"))
	paused := run
	paused.State, paused.Pause = marshal.AwaitingUser, &marshal.Pause{Code: marshal.CodeGitIdentity, TaskID: "order-1"}
	if turn := w.manualTurnNow("R-1", paused, in.v); turn == nil || !strings.Contains(turn.refused, "user.name") {
		t.Fatalf("while it waits: %+v", turn)
	}
	if turn := w.manualTurnNow("R-1", run, in.v); turn == nil || turn.refused != "" {
		t.Fatalf("after Continue: %+v", turn)
	}
}

func TestDraftIsNotCutThroughASecret(t *testing.T) {
	if before, after := draftAtCaret("hello wrld", 7, nil); before != "hello w" || after != "rld" {
		t.Fatalf("%q %q", before, after)
	}
	if before, after := draftAtCaret("key hunter2hunter2 end", 10, []string{"hunter2hunter2"}); after != "" || strings.Contains(before, "hunter2") {
		t.Fatalf("%q %q", before, after)
	}
}

func TestConsoleLeavesTheTerminalsCursorHidden(t *testing.T) {
	w := consoleStatusWorkspace(t)
	if _, row, _ := w.frameLinesFull(120, 40); row == 0 {
		t.Fatal("the classic Board lost its cursor")
	}
	consoleViewCommand(t, w, t.Context(), "/view console")
	if _, row, _ := w.frameLinesFull(120, 40); row != 0 {
		t.Fatalf("a second cursor on row %d", row)
	}
}

func TestPaletteOffersNoBuildThatNeedsAContract(t *testing.T) {
	if !marshal.ManualSafeguardsOptional {
		t.Skip("this edition builds no draft")
	}
	w := &Workspace{}
	run := marshal.Run{State: marshal.Drafting, Settings: marshal.Settings{WorkMode: marshal.WorkModeManual},
		Tasks: []marshal.Task{{PlanTaskID: "a", State: marshal.Queued}}}
	p := newMarshalPanel("R-1", "", run, "")
	if rows := w.manualStepRows(p, ""); len(rows) != 1 {
		t.Fatalf("a plain draft offers %d steps", len(rows))
	}
	p.needsContract = true
	if rows := w.manualStepRows(p, ""); len(rows) != 0 {
		t.Fatalf("offered: %+v", rows)
	}
}

func TestTypedPicturePathsAreFiles(t *testing.T) {
	picture := filepath.Join(t.TempDir(), "plan.png")
	if err := os.WriteFile(picture, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := typedPictures("look at " + picture + ", then at /no/such.png and plan.png; again " + picture)
	if len(got) != 1 || got[0] != picture {
		t.Fatalf("%q", got)
	}
}
