//go:build linux

package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
)

func TestPaletteChoosesMarshalModel(t *testing.T) {
	marshalSwitchEnvironment(t)
	w, _ := boardWorkspace(t)
	defer w.Close()
	commands := recordBoardRunCommand(t)
	seedMarshalCandidates(t, []pickerCand{
		{provider: "codex", left: 50, known: true},
		{provider: "claude", left: 90, known: true},
	})
	w.marshalSession().provider = "codex"
	if describeCompletion("/marshal") != "Marshal" {
		t.Fatalf("/marshal completion is described as %q", describeCompletion("/marshal"))
	}
	if got := w.completer.ctx.Subcommands["/marshal model"]; !slices.Equal(got, app.PlannerProviders()) || slices.Contains(got, "opencode") {
		t.Fatalf("/marshal model completion = %v", got)
	}

	var picks []PaletteAction
	w.palette.Open()
	for _, action := range w.palette.actions {
		if action.ID == "marshal.pick" {
			picks = append(picks, action)
		}
		if strings.HasPrefix(action.Command, "/marshal model ") {
			t.Fatalf("palette still offers a separate provider row: %+v", action)
		}
	}
	if len(picks) != 1 || picks[0].Title != "change the Marshal" || picks[0].Key == nil || picks[0].Key.Type != KeyRune || picks[0].Key.Rune != 'm' {
		t.Fatalf("Marshal picker actions = %+v", picks)
	}
	for _, r := range "change the marshal" {
		w.palette.HandleKey(KeyEvent{Type: KeyRune, Rune: r})
	}
	action, run := w.palette.HandleKey(KeyEvent{Type: KeyEnter})
	if !run || action == nil || action.ID != "marshal.pick" {
		t.Fatalf("palette selected %+v, run %v", action, run)
	}
	w.runPaletteAction(t.Context(), *action)
	if !w.marshalPickerOpen() || len(*commands) != 0 {
		t.Fatalf("selecting the palette row must open the picker, commands = %v", *commands)
	}
	w.handleMarshalPickerKey(t.Context(), KeyEvent{Type: KeyRune, Rune: '2'})
	if !slices.Equal(*commands, []string{"/marshal model claude"}) {
		t.Fatalf("picker applied the wrong model scope: %v", *commands)
	}
}
