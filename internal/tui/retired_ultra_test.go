package tui

import (
	"strings"
	"testing"
)

func TestRetiredUltraCommandsReturnOneLine(t *testing.T) {
	w := quitTestWorkspace(t)
	for _, command := range []string{"/ultra", "/ultra status", "/ultra start", "/ultra stop confirm", "/ultra request", "/mode ultra", "/marshal settings ultra-concurrency 1", "/marshal settings ultra-execution"} {
		t.Run(command, func(t *testing.T) {
			out, err := w.ExecuteCommand(t.Context(), command)
			if err != nil || out != retiredUltraNote || strings.ContainsAny(out, "\r\n") {
				t.Fatalf("%s = %q, %v", command, out, err)
			}
		})
	}
}

func TestModeLabelManualAndAuto(t *testing.T) {
	w := quitTestWorkspace(t)
	for _, mode := range []string{"auto", "manual"} {
		if _, err := w.ExecuteCommand(t.Context(), "/mode "+mode); err != nil {
			t.Fatal(err)
		}
		if got := w.GetUIState().SessionMode; got != strings.ToUpper(mode) {
			t.Fatalf("session label = %s, want %s", got, mode)
		}
	}
	if help, err := w.ExecuteCommand(t.Context(), "/help"); err != nil || strings.Contains(strings.ToLower(help), "ultra") {
		t.Fatalf("help advertises retired commands: %v", err)
	}
}
