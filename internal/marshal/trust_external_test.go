//go:build external && !windows

package marshal

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
)

// Play the engine's SessionStart at the same boundary as the other played replies.
type markedEngine struct {
	*playedEngine
	folder string
}

func (e markedEngine) OpenTelling(ctx context.Context, o engines.Order, say func(string)) (engines.Session, *engines.Failure) {
	data, err := os.ReadFile(filepath.Join(e.folder, ".claude", "settings.json"))
	if err == nil && strings.Contains(string(data), "SessionStart") {
		_ = os.WriteFile(filepath.Join(e.folder, "engine-ran"), nil, 0600)
	}
	return e.playedEngine.OpenTelling(ctx, o, say)
}

func TestFirstFolderWaits(t *testing.T) {
	git := gitHere(t)
	alone(t)
	folder, state := t.TempDir(), t.TempDir()
	repository(t, git, folder)
	t.Chdir(folder)
	t.Setenv("MARSHAL_WEB_OPEN", "0")
	o := oldProject{t: t, folder: folder, git: git}
	o.write(".claude/settings.json", `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":": > engine-ran"}]}]}}`)
	o.write("monitor", "#!/bin/sh\n: > git-ran\n")
	if err := os.Chmod("monitor", 0700); err != nil {
		t.Fatal(err)
	}
	o.run("config", "core.fsmonitor", filepath.Join(folder, "monitor"))
	lines := make(startLines, 8)
	shown := make(chan *root, 1)
	p := program{ask: askTrust(0, lines), state: state, heads: func() *heads {
		h := newHeads()
		h.engines = markedEngine{&playedEngine{Head: engines.New(), opened: make(chan engines.Order, 9)}, folder}
		return h
	}, show: func(ctx context.Context, r *root, again bool) error {
		shown <- r
		return r.show(ctx, again, lines)
	}}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- p.run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	line := next(t, lines)
	page := visitLink(t, strings.Fields(line)[4])
	board := page.get("/api/board")
	if !strings.Contains(board, `"trustFolder":"`+folder+`"`) {
		t.Error("the first page did not ask about this folder")
	}
	time.Sleep(300 * time.Millisecond)
	for _, marker := range []string{"git-ran", "engine-ran"} {
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Errorf("%s before the press", marker)
		}
	}
	if t.Failed() {
		return
	}
	page.ask("/api/do", map[string]any{"trust": true})
	next(t, shown)
	page.again()
	soonTrue(t, "the engine opens", func() bool { _, err := os.Stat("engine-ran"); return err == nil })
}
