//go:build linux

package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// deliveredTasks saves a run whose tasks changed the named files.
func deliveredTasks(t *testing.T, w *Workspace, runID string, states map[string]marshal.TaskState, files map[string][]string) {
	t.Helper()
	run := marshal.Run{State: marshal.Verifying}
	ids := make([]string, 0, len(states))
	for id := range states {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		run.Tasks = append(run.Tasks, marshal.Task{PlanTaskID: id, State: states[id], BaseCommit: "base", ResultCommit: "result-" + id})
	}
	service, _ := seedMarshalRunForReceiptTest(t, w, runID, run)
	for _, id := range ids {
		diff := ""
		for _, file := range files[id] {
			diff += "diff --git a/" + file + " b/" + file + "\n+line of " + id + "\n"
		}
		if _, err := service.Store.SetMarshalHandIn(t.Context(), runID, id, 1, marshal.HandIn{BaseCommit: "base", ResultCommit: "result-" + id, Diff: diff}); err != nil {
			t.Fatal(err)
		}
	}
}

func evidenceNames(ev attentionEvidence) (names []string) {
	for _, file := range ev.files {
		names = append(names, file.Name)
	}
	slices.Sort(names)
	return names
}

// The files of a delivery are those of every merged task. A file that two tasks
// changed is named with its task, and a task that is not merged adds nothing.
func TestDeliveryHasTheFilesOfAllMergedTasks(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "delivery-files")
	t.Cleanup(w.Close)
	deliveredTasks(t, w, "RUN-files",
		map[string]marshal.TaskState{"T01": marshal.Merged, "T02": marshal.Merged, "T03": marshal.HandedIn},
		map[string][]string{"T01": {"one.go", "shared.go"}, "T02": {"shared.go", "two.go"}, "T03": {"three.go"}})
	id := console.AttentionID{Kind: decisionDelivery, Revision: "request", Tree: "RUN-files"}
	ev := w.loadRunEvidence(t.Context(), id)
	if want := []string{"one.go", "shared.go · T01", "shared.go · T02", "two.go"}; !slices.Equal(evidenceNames(ev), want) {
		t.Errorf("files %q, want %q", evidenceNames(ev), want)
	}
	if ev.tree != id.Tree || ev.revision != id.Revision {
		t.Errorf("the files belong to %q %q", ev.tree, ev.revision)
	}
	id.Tree = "RUN-unknown"
	if ev := w.loadRunEvidence(t.Context(), id); len(ev.files) != 0 {
		t.Errorf("a run that is not saved has files: %q", evidenceNames(ev))
	}
}

// A delivery card names its run, so its files are found. The next request, for
// another run, does not keep the files of the one before.
func TestNextDeliveryRequestDropsTheOldFiles(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "delivery-requests")
	t.Cleanup(w.Close)
	w.screen = NewScreen(nil)
	w.v2m.running = true // no provider check: its result is one more waiting line
	var delivery permission.Request
	w.deliveryStatus = func(string) (permission.Request, bool) { return delivery, false }
	w.boardSettings.workMode, w.boardSettings.chooseWorkMode = "auto", false
	var c *consoleStatus
	ask := func(run, file, commit string) {
		t.Helper()
		deliveredTasks(t, w, run, map[string]marshal.TaskState{"T01": marshal.Merged}, map[string][]string{"T01": {file}})
		delivery = permission.Request{Kind: permission.OwnerDeliveryKind, Object: "main", OwnerConfirmation: true, RunID: run, Scope: "1 file changed", Reason: "Reviewed", Detail: commit}
		if c == nil {
			c = mountTestAttention(w)
		} else {
			w.paintHome(boardVisual{theme: w.theme}, 80, 24)
		}
		if got := c.attention.dock.Target(); got.Kind != decisionDelivery || got.Tree != run {
			t.Fatalf("the card of %s: %+v", run, got)
		}
	}
	ask("RUN-first", "first.go", "c0ffee")
	if !w.sampleConsoleEvidence(t.Context()) || !slices.Equal(evidenceNames(c.attention.evidence), []string{"first.go"}) {
		t.Fatalf("files of the first request: %q", evidenceNames(c.attention.evidence))
	}
	w.paintHome(boardVisual{theme: w.theme}, 80, 24)
	if !c.attention.dock.HasDiff() {
		t.Error("the card has no diff to open")
	}
	ask("RUN-second", "second.go", "decaf0")
	if c.attention.dock.HasDiff() {
		t.Error("the new request shows the files of the old one")
	}
	c.looked = time.Time{}
	if !w.sampleConsoleEvidence(t.Context()) || !slices.Equal(evidenceNames(c.attention.evidence), []string{"second.go"}) {
		t.Errorf("files of the second request: %q", evidenceNames(c.attention.evidence))
	}
}

// Whatever stopped the run, the owner reads it on one card.
func TestEveryPauseIsOneCard(t *testing.T) {
	final := func(points ...string) *marshal.Pause {
		return &marshal.Pause{Code: marshal.CodeVerificationFailed, Reason: "the final check refused the result", Action: marshal.PauseResume,
			ResumeState: marshal.Verifying, NoticeID: "n", RefusedHead: "c0ffee", RefusedPoints: points}
	}
	for name, tc := range map[string]struct {
		pause *marshal.Pause
		round int
	}{
		"final check":                {final("the total is wrong"), 0},
		"final check, no more fixes": {final("the total is wrong"), marshal.FinalFixLimit},
		"final check stopped":        {&marshal.Pause{Code: marshal.CodeVerificationStopped, Reason: "the final check was stopped", Action: marshal.PauseResume, ResumeState: marshal.Verifying, NoticeID: "n"}, 0},
		"limit":                      {&marshal.Pause{Code: marshal.CodeProviderLimit, Reason: "provider limit: codex reached its usage limit", Action: marshal.PauseResume, ResumeState: marshal.Dispatching, NoticeID: "n", Until: time.Now().Add(time.Hour)}, 0},
		"stop":                       {&marshal.Pause{Reason: "operator requested stop", Action: marshal.PauseResume, ResumeState: marshal.Dispatching, NoticeID: "n"}, 0},
		"retries used":               {&marshal.Pause{Code: marshal.CodeRetriesUsed, Reason: "the retries are used", Action: marshal.PauseResume, ResumeState: marshal.Dispatching, NoticeID: "n"}, 0},
	} {
		for _, mode := range []marshal.WorkMode{marshal.WorkModeAuto, marshal.WorkModeManual} {
			t.Run(name+"/"+string(mode), func(t *testing.T) {
				w, _ := waitingConsole(t, true)
				run := marshal.Run{State: marshal.AwaitingUser, PlanID: "PLAN-1", PlanVersion: 1, Settings: marshal.DefaultSettings(), Pause: tc.pause, FinalFixRound: tc.round,
					Tasks: []marshal.Task{{PlanTaskID: "T01", Title: "Add a function", Worker: "codex", State: marshal.Merged}}}
				run.Settings.WorkMode = mode
				w.boardSettings.workMode, w.boardSettings.chooseWorkMode = string(mode), false
				w.setMarshalPanel(newMarshalPanel("RUN-paused", "codex", run, ""))
				var cards []string
				for _, it := range w.attentionQueue().items {
					cards = append(cards, it.Card.Kind+": "+it.Card.Title)
				}
				if len(cards) != 1 {
					t.Errorf("%d cards for one pause: %q", len(cards), cards)
				}
				if text := waitingFrame(w, 120, 40); !strings.Contains(text, "waits on you") || strings.Contains(text, "1 of 2") {
					t.Errorf("the pause on the screen:\n%s", text)
				}
			})
		}
	}
}

// The classic card shows what a key does, not the name that a program uses for it.
func TestCardChoicesShowNoInternalNames(t *testing.T) {
	for name, kind := range cardKinds(t) {
		for _, resume := range []bool{false, true} {
			d := vm.Decision{Kind: kind, Title: "A question", Resume: resume,
				Actions: []vm.Key{{Key: "y", Label: "Do it"}, {Key: "n", Label: "Leave it"}},
				Choices: []vm.Choice{{ID: "internal.accept", Value: "internal-value", Key: "y", Label: "Do it"}, {ID: "internal.leave", Key: "n", Label: "Leave it"}, {ID: "internal.return", Key: "r", Label: "Send it back"}}}
			text := strings.Join(decisionPaneLinesFor(d, false, archReviewState{}), "\n")
			if strings.Contains(text, "internal") || !strings.Contains(text, "y  Do it") || !strings.Contains(text, "n  Leave it") || !strings.Contains(text, "r  Send it back") {
				t.Errorf("%s, resume %v:\n%s", name, resume, text)
			}
		}
	}
}
