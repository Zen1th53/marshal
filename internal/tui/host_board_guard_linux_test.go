package tui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

// The windows leave the guard to their host, so the host must keep it.
func TestHostBoardGuardsTheProjectFiles(t *testing.T) {
	repo := testgit.New(t)
	if _, err := app.Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	runtime, err := app.OpenWithOptions(t.Context(), repo.Path(), app.Options{RequireLifecycleOwner: true})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Shutdown(context.Background())
	board, err := StartHostBoard(t.Context(), runtime, host)
	if err != nil {
		t.Fatal(err)
	}
	defer board.Close()
	w := board.workspace
	setChat := func(tr chattransport.Transport) {
		w.chat.mu.Lock()
		w.chat.tr = tr
		w.chat.mu.Unlock()
	}
	setChat(newFakeChatTransport())
	defer setChat(nil)
	wait := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("no " + what)
			}
		}
	}
	wait("first look at the files", func() bool {
		w.guard.mu.Lock()
		defer w.guard.mu.Unlock()
		return w.guard.baseOK
	})
	if err := os.WriteFile(filepath.Join(repo.Path(), "stray.txt"), []byte("stray\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wait("changed-files card", func() bool {
		return slices.ContainsFunc(w.hostViewNow().Cards, func(c hostedCard) bool { return c.Kind == decisionGuard })
	})
}
