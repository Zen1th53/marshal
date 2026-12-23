package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

// The answer box draws plain text. A command that colours its own words shows
// the words there and never their codes.
func TestAnswersOfCommandsHaveNoColourCodes(t *testing.T) {
	_, w, _ := newControlWorkspace(t)
	w.workDir = t.TempDir()
	w.theme = NewTheme(ThemeDefault, true, true)
	if _, err := w.store.ImportTasks(t.Context(), []model.Task{{ID: "TASK-001", Title: "Synthetic task", Status: model.TaskReady, Risk: model.R1}}); err != nil {
		t.Fatal(err)
	}
	for cmd, says := range map[string]string{
		"/doctor":           "SYSTEM DIAGNOSTICS [Verdict: ",
		"/doctor --verbose": "SYSTEM DIAGNOSTICS [Verdict: ",
		"/tasks":            "Synthetic task",
	} {
		resp, err := w.ExecuteCommand(t.Context(), cmd)
		if err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
		if !strings.Contains(resp, "\x1b[") {
			t.Fatalf("%s colours nothing, so this test proves nothing: %q", cmd, resp)
		}
		w.recordCommandResult(cmd, resp, nil)
		got := w.boardAnswerText()
		if !strings.Contains(got, says) || strings.Contains(got, "\x1b") || strings.Contains(got, "[38;5;") {
			t.Errorf("%s: %q", cmd, got)
		}
	}
	coloured := w.theme.Colorize(w.theme.Danger, "first") + "\nsecond"
	w.setOutput(coloured, false)
	if got := w.boardAnswerText(); got != "first\nsecond" {
		t.Errorf("a text of Marshal: %q", got)
	}
	w.recordCommandResult("/tasks", coloured, errors.New("synthetic"))
	if got := w.boardAnswerText(); !strings.Contains(got, "first\nsecond") || strings.Contains(got, "\x1b") {
		t.Errorf("a failed command: %q", got)
	}
}
