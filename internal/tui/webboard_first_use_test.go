package tui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/setup"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestWebFirstUseClients(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("unsupported installer platform")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	defer setup.Publish(setup.Current())
	add := func(names ...string) {
		for _, name := range names {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("not a program"), 0755); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("brew", "node", "npm")
	w := new(Workspace)
	w.v2m.at = time.Now()
	w.v2m.probe.Installed = map[string]bool{}
	b := vm.Board{Screen: vm.ScreenReady, Limits: []vm.ProviderLimits{
		{Provider: "codex", Dispatch: true, State: vm.LimitNotInstalled, Account: "private", Reason: "private"},
		{Provider: "opencode", Dispatch: true, State: vm.LimitNotChecked},
	}}
	var card console.FirstUseCard
	check := func(want string) {
		t.Helper()
		f := webboard.FromBoard(b)
		if f.FirstUse == nil {
			t.Fatal("missing first use")
		}
		card.Update(b, setup.Current())
		text := strings.Join(card.Render(console.FirstUseView{Cols: 80, Rows: 21, Plain: true, Light: true}, console.FirstUseActions{}), "\n")
		if strings.Contains(text, "private") || !strings.Contains(text, "OpenCode (worker only)") {
			t.Fatal(text)
		}
		g := f.FirstUse.Guidance
		if want == "" {
			if g != nil || strings.Contains(text, "$ ") {
				t.Fatal(g, text)
			}
			return
		}
		if g == nil || g.CopyCommand != want || g.Reason == "" || strings.Count(text, g.Reason) != 1 || strings.Count(text, "$ ") != 1 || !strings.Contains(text, "$ "+want) {
			t.Fatal(g, text)
		}
	}
	setup.Publish(setup.Check())
	check("brew install git")
	add("git")
	check("brew install git") // Painting alone must not probe.
	recheck := func() {
		t.Helper()
		if err := w.recheckFirstUse(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	recheck()
	check("brew install tmux")
	add("tmux")
	recheck()
	check("npm i -g @openai/codex")
	add("codex")
	recheck()
	if !w.v2m.probe.Installed["codex"] {
		t.Fatal("installation cache did not change")
	}
	check("") // Even a delayed missing row cannot keep old guidance.
	b.Limits[0].State = vm.LimitNotSignedIn
	check("")
	if got := webboard.FromBoard(b).FirstUse.Engines[0].State; got != "unknown" {
		t.Fatal(got)
	}
}

func TestWebFirstUseRecheckBusy(t *testing.T) {
	w := new(Workspace)
	w.v2m.running = true
	w.v2m.at = time.Now()
	before := setup.Current()
	if err := w.recheckFirstUse(t.Context()); err == nil || !w.v2m.running || before != setup.Current() {
		t.Fatal("overlapped running probe")
	}
}
