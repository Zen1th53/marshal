//go:build !governed

package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
	"github.com/Zen1th53/marshal/internal/tmux"
)

type retryChatTransport struct {
	chattransport.Transport
	started bool
}

func (c *retryChatTransport) Start(context.Context, chattransport.Session) error {
	c.started = true
	return nil
}
func (*retryChatTransport) Events() <-chan chattransport.Event              { return nil }
func (*retryChatTransport) Permissions() <-chan chattransport.PermissionAsk { return nil }
func (*retryChatTransport) SessionID() string                               { return "codex-retry" }
func (*retryChatTransport) Close() error                                    { return nil }

func TestMarshalMStartsFreshCodexChatAfterMCPFailure(t *testing.T) {
	ctx := withAuthPreflightChecked(t.Context(), "codex")
	root := testgit.New(t).Path()
	for _, name := range []string{"CAPABILITIES.yaml", "PACK-VERSION.yaml", "RUNTIME-VERSION.yaml"} {
		data, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := app.Bootstrap(ctx, root); err != nil {
		t.Fatal(err)
	}
	rt, err := app.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	w := NewWorkspace(rt.Store(), rt.ProjectID(), "session")
	defer w.Close()
	w.workDir = root
	w.AttachRuntime(rt, projectid.ID(rt.ProjectIdentity()))
	if _, err := w.ExecuteCommand(t.Context(), "/marshal settings work-mode auto"); err != nil {
		t.Fatal(err)
	}
	w.marshalSession().provider = "codex"
	w.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
	w.homeBoard = true
	w.endOpening()
	w.chat.loaded.Store(true)
	w.chat.wanted.Store(true)

	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(roleCLI("codex-cli 0.159.2")+"exit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	checkRoleFixture(t, w, "codex", "codex-cli 0.159.2")
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("TMUX", "fixture")
	tmux.SetBinaryMissing(true)
	defer tmux.ResetBinaryPath()
	tr := &retryChatTransport{}
	oldProbe, oldTransport := nativeChatProbe, nativeChatTransport
	nativeChatProbe = func(context.Context, string, string) error { return nil }
	nativeChatTransport = func(string) (chattransport.Transport, error) { return tr, nil }
	defer func() { nativeChatProbe, nativeChatTransport = oldProbe, oldTransport }()

	w.planning.Store(true)
	w.marshalMCPLaunchFailed(t.Context(), "codex", projectcontext.ChangedBecause("planning file read", "project files changed while the planning context was being read"))
	if !w.handleShortcut(ctx, KeyEvent{Type: KeyRune, Rune: 'm'}) {
		t.Fatal("the Board did not handle m")
	}
	if !tr.started || !w.nativeChatActive() || w.marshalPickerOpen() || w.mcpFailure() != "" || w.nativeProposalLaunchID() == "" {
		diagnosis, _ := os.ReadFile(statepath.Path(root, "logs", "tui-errors.log"))
		t.Fatalf("retry did not open a freshly bound chat: %q\n%s", w.GetUIState().LastOutput, diagnosis)
	}
	m := w.marshalSession()
	m.mu.Lock()
	watching := m.draftDone != nil
	m.mu.Unlock()
	if !watching {
		t.Fatal("the restarted native chat has no watcher to import its plan")
	}
}
