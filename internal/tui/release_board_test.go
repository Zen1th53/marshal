package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/usage"
)

func TestReleaseRestartAutomaticallyReplacesUnavailablePlanner(t *testing.T) {
	for _, previousInstalled := range []bool{true, false} {
		name := "out of limit"
		if !previousInstalled {
			name = "missing"
		}
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			providers := []string{"claude"}
			if previousInstalled {
				providers = append(providers, "codex")
			}
			for _, provider := range providers {
				if err := os.WriteFile(filepath.Join(bin, provider), []byte("#!/bin/sh\n"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin)
			w := &Workspace{workDir: t.TempDir()}
			w.usage.readFn = func(now time.Time) []usage.Quota {
				reset := now.Add(time.Hour)
				return []usage.Quota{
					{Provider: "codex", Known: true, Windows: []usage.Window{{Label: "5h", LeftPercent: 0, ResetsAt: reset}}},
					{Provider: "claude", Known: true, Windows: []usage.Window{{Label: "5h", LeftPercent: 90, ResetsAt: reset}}},
				}
			}
			if err := saveDefaultProvider(w.providerRoot(), "codex"); err != nil {
				t.Fatal(err)
			}
			if w.decideMarshalPicker(t.Context()) || w.pickerOpen() {
				t.Fatal("the launch screen opened although an engine is ready")
			}
			if got := loadDefaultProvider(w.providerRoot()); got != "codex" || w.plannerAsked().over != "codex" {
				t.Fatalf("the owner's engine was replaced without a question: %s", got)
			}
		})
	}
}

func TestReleaseProvidersHeaderShowsFinishedRun(t *testing.T) {
	w := emptyBoardWorkspace(t)
	w.provSource = &workspaceProviders{w}
	w.provView.Store(true)
	run := marshal.Run{State: marshal.Closed, GoalBinding: "Finished docs",
		Tasks: []marshal.Task{{PlanTaskID: "docs", State: marshal.Merged}}}
	w.lastRun.Store(&finishedRun{panel: newMarshalPanel("R-1", "codex", run, "")})
	lines, _, _ := w.frameLines(120, 40)
	frame := StripANSI(strings.Join(lines, "\n"))
	if strings.Contains(frame, "NO RUN YET") || !strings.Contains(frame, "done") {
		t.Fatalf("Providers header lost the finished run:\n%s", frame)
	}
}
