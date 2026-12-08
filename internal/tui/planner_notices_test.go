//go:build linux

package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
	"github.com/Zen1th53/marshal/internal/usage"
)

func TestPlannerNoticeGuardIgnoresGeneratedFiles(t *testing.T) {
	repo := testgit.New(t)
	write := func(path, content string) {
		t.Helper()
		path = filepath.Join(repo.Path(), path)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "local-output.txt\n")
	status := func() guardSnapshot {
		t.Helper()
		snapshot, err := guardStatusAt(t.Context(), repo.Path())
		if err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	base := status()
	for _, path := range []string{"__pycache__/test.cpython-313.pyc", "src/.pytest_cache/lastfailed", "node_modules/lib/index.js", "local-output.txt", "planner-edit.py"} {
		write(path, path)
	}
	if got := guardChanged(base.files, status().files); !slices.Equal(got, []string{"planner-edit.py"}) {
		t.Fatalf("guard paths = %q", got)
	}
}

func TestPlannerNoticeShowsLiveCLIError(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.setMarshalPanel(&MarshalPanel{RunID: "draft", State: marshal.Drafting})
	probedProvidersReady(w, "opencode", "opencode", "codex")
	w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{paneID: "%80", provider: "opencode", state: "working"}
	w.observeChatInput("%80", "opencode", "Error: invalid_request_error: This model is hosted outside Europe.\nSelect Global in provider settings.\n\nBuild · DeepSeek\n")
	b := w.boardV2()
	if b.Top.State != "YOUR TURN" || b.Chat.Stage != "provider error" || !strings.Contains(b.Chat.Error, "Select Global") || !strings.Contains(b.NowLine.FromYou, "Select Global") || !strings.Contains(b.NowLine.FromYou, "(m)") {
		t.Fatalf("state = %q, now = %+v", b.Top.State, b.NowLine)
	}
	w.observeChatInput("%80", "opencode", "Here is the drafted architecture.\n")
	if b := w.boardV2(); strings.Contains(b.NowLine.FromYou, "Select Global") {
		t.Fatalf("recovered chat still shows error: %+v", b.NowLine)
	}
}

func TestPlannerNoticeVitalsUsePlannerFamily(t *testing.T) {
	v := vitalsFixture(NewTheme(ThemeNoColor, false, false))
	v.vitals.quotas[2] = usage.Quota{Provider: "agy", Known: true, AsOf: v.now, Windows: []usage.Window{
		{Label: "Claude and GPT weekly", LeftPercent: 0, ResetsAt: v.now.Add(time.Hour)},
		{Label: "Gemini weekly", LeftPercent: 69, ResetsAt: v.now.Add(time.Hour)},
	}}
	got, _ := v.vitalsLine(200)
	if !strings.Contains(got, "Gemini weekly 69% left") || strings.Contains(got, " 0% left") {
		t.Fatal(got)
	}
}
