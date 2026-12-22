package tui

import (
	"context"
	"strings"
	"testing"
)

// Exercise the single-line structured chat entry point without a provider.
// Use only existing workspace APIs so this file also runs on older releases.
func TestManualCompoundGoalReceipt(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "compound-goal")
	enableManualPlanningForTest(t, w)
	ctx := context.WithValue(t.Context(), chatTypedKey{}, true)
	const goalText = "a small text formatter. Use the standard library only. Make one single task for it and build it."
	const message = "Save the goal: " + goalText
	if reply, err, handled := w.terminalSentence(ctx, message); !handled || err != nil || reply != "" {
		t.Fatalf("terminal dispatch = %q, %v, handled %v", reply, err, handled)
	}
	state := w.GetUIState()
	goal, err := w.manualGoal(ctx)
	if err != nil || goal.ID == "" || goal.OriginalRequest != goalText {
		t.Fatalf("saved goal = %q, %v", goal.OriginalRequest, err)
	}
	for _, want := range []string{"Goal saved.", "goal text", "No task created or build started", "Request both in a new message"} {
		if state.LastOutputIsError || !strings.Contains(state.LastOutput, want) {
			t.Fatalf("missing %q in receipt %q", want, state.LastOutput)
		}
	}

	// A second dispatch after the save fails the capability check. A copy
	// already past that check must also fail at the command itself.
	if _, err, handled := w.terminalSentence(ctx, message); !handled || err == nil {
		t.Fatalf("duplicate dispatch = %v, handled %v", err, handled)
	}
	if reply, err := w.ExecuteCommand(ctx, state.LastCommand); err == nil || strings.Contains(reply, "Goal saved.") {
		t.Fatalf("queued duplicate = %q, %v", reply, err)
	}
	if after, err := w.manualGoal(ctx); err != nil || after.ID != goal.ID || after.Revision != goal.Revision {
		t.Fatalf("duplicate changed the goal, revision %d, %v", after.Revision, err)
	}
	if runs, err := w.store.MarshalRuns(ctx, rt.ProjectID()); err != nil || len(runs) != 0 {
		t.Fatalf("unexpected runs = %d, %v", len(runs), err)
	}
}

func TestManualCompoundGoalBoundaries(t *testing.T) {
	const tail = "Make one single task for it and build it."
	const receipt = "Goal saved. Use /marshal plan to draft requirements and design."
	for _, tc := range []struct {
		name string
		text string
	}{
		{"goal only", "Document the build and task commands."},
		{"quoted example", "Show the example “" + tail + "” in the help."},
		{"prose", "Describe onboarding. Make a task list and build examples."},
		{"negative", "Describe the parser. Do not create a task and build it."},
		{"embedded command", "Document /marshal build task-1 and /marshal merge task-1."},
		{"slash", "Write a converter. " + tail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, rt := receiptTestWorkspace(t, "goal-boundary")
			enableManualPlanningForTest(t, w)
			ctx := context.WithValue(t.Context(), chatTypedKey{}, true)
			if tc.name == "slash" {
				line := "/goal create " + tc.text
				if _, _, handled := w.terminalSentence(ctx, line); handled {
					t.Fatal("sentence router claimed an explicit command")
				}
				w.runCommand(ctx, line)
			} else if _, err, handled := w.terminalSentence(ctx, "Save the goal: "+tc.text); err != nil || !handled {
				t.Fatalf("dispatch = %v, handled %v", err, handled)
			}
			if got := w.GetUIState().LastOutput; got != receipt {
				t.Fatalf("receipt = %q", got)
			}
			if goal, err := w.manualGoal(ctx); err != nil || goal.OriginalRequest != tc.text {
				t.Fatalf("goal = %q, %v", goal.OriginalRequest, err)
			}
			if runs, err := w.store.MarshalRuns(ctx, rt.ProjectID()); err != nil || len(runs) != 0 {
				t.Fatalf("unexpected runs = %d, %v", len(runs), err)
			}
		})
	}
	t.Run("Auto", func(t *testing.T) {
		w, _ := receiptTestWorkspace(t, "auto-goal")
		ctx := context.WithValue(t.Context(), chatTypedKey{}, true)
		if _, err, handled := w.terminalSentence(ctx, "Save the goal: Write a converter. "+tail); handled || err != nil {
			t.Fatalf("Auto dispatch = %v, handled %v", err, handled)
		}
	})
}
