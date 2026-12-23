//go:build linux

package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// openableChat is a window with a host of its own that can start Codex.
func openableChat(t *testing.T) (*Workspace, func() []*fakeChatTransport) {
	t.Helper()
	isolateRequiredFixtureProviders(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(roleCLI("codex-cli 0.159.2")+"exit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CODEX_HOME", t.TempDir())
	_, w, _ := acceptanceWorkspace(t)
	checkRoleFixture(t, w, "codex", "codex-cli 0.159.2")
	stopWorkspaceWatchers(t, w)
	started := drawnChats(t, w)
	if err := saveDefaultProvider(w.providerRoot(), "codex"); err != nil {
		t.Fatal(err)
	}
	return w, started
}

// Two terminals that open the conversation at the same moment get the same one,
// with one provider.
func TestTwoTerminalsOpenOneConversation(t *testing.T) {
	for _, tc := range []struct {
		name string
		last bool
	}{{"the last one", true}, {"a new one", false}} {
		t.Run(tc.name, func(t *testing.T) {
			w, started := openableChat(t)
			opened := make([]app.HostConversation, 2)
			errs := make([]error, 2)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range opened {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					opened[i], errs[i] = w.openChatForClient(t.Context(), "", tc.last)
				}()
			}
			close(start)
			wg.Wait()
			if err := errors.Join(errs...); err != nil {
				t.Fatal(err)
			}
			if opened[0].ID == "" || opened[0].ID != opened[1].ID || len(started()) != 1 {
				t.Fatalf("conversations %q and %q, %d providers", opened[0].ID, opened[1].ID, len(started()))
			}
		})
	}
}

// startRefuser is a provider that does not take the start of a conversation.
type startRefuser struct{ *fakeChatTransport }

func (startRefuser) Start(context.Context, chattransport.Session) error {
	return errors.New("no conversation found with that ID")
}

// At the start of a host the conversation that was open goes on by itself. When
// it cannot, the owner reads why, the conversation is kept, and only the owner's
// own wish tries a refused one again.
func TestHostStartSaysWhyTheConversationDoesNotGoOn(t *testing.T) {
	type fixture struct {
		w       *Workspace
		started func() []*fakeChatTransport
		id      string
	}
	open := func(t *testing.T) fixture {
		w, started := openableChat(t)
		if _, err := w.openChatForClient(t.Context(), "", true); err != nil {
			t.Fatal(err)
		}
		started()[0].events <- chattransport.Event{Kind: chattransport.EventSession, SessionID: "sess-1"}
		id := loadChatBinding(w.providerRoot()).Conversation
		chatWaitFor(t, "the provider's session", func() bool { return w.hostedView().SessionID() == "sess-1" })
		w.stopNativeChat()
		return fixture{w, started, id}
	}
	kept := func(t *testing.T, f fixture) {
		t.Helper()
		if b := loadChatBinding(f.w.providerRoot()); b.Conversation != f.id {
			t.Fatalf("the conversation is not kept: %+v", b)
		}
		if f.w.nativeChatActive() {
			t.Fatal("a conversation is open")
		}
	}

	t.Run("signed out", func(t *testing.T) {
		f := open(t)
		t.Cleanup(SetAuthPreflightForTest(func(context.Context, string, string, []string) error {
			return errors.New("codex is signed out")
		}))
		f.w.continueHostedChat(t.Context())
		t.Cleanup(func() {
			if t.Failed() {
				t.Logf("Activity:\n%s", ruleActivity(f.w))
			}
		})
		chatWaitFor(t, "the reason", func() bool {
			return strings.Contains(ruleActivity(f.w), "Marshal chat: Codex is not signed in")
		})
		kept(t, f)
		if n := len(f.started()); n != 1 {
			t.Fatalf("%d providers were started", n)
		}
	})
	t.Run("the program is missing", func(t *testing.T) {
		f := open(t)
		t.Setenv("PATH", t.TempDir())
		InvalidateProbeCache()
		f.w.continueHostedChat(t.Context())
		chatWaitFor(t, "the reason", func() bool { return strings.Contains(ruleActivity(f.w), "Marshal chat: ") })
		kept(t, f)
		if n := len(f.started()); n != 1 {
			t.Fatalf("%d providers were started", n)
		}
	})
	t.Run("the provider refuses it", func(t *testing.T) {
		f := open(t)
		tries := 0
		again := newFakeChatTransport()
		var mu sync.Mutex
		standInProvider(t, func(string) (chattransport.Transport, error) {
			mu.Lock()
			defer mu.Unlock()
			if tries++; tries == 1 {
				return startRefuser{newFakeChatTransport()}, nil
			}
			return again, nil
		})
		tried := func() int { mu.Lock(); defer mu.Unlock(); return tries }
		t.Cleanup(func() {
			if t.Failed() {
				t.Logf("tried %d times, a chat runs: %v, Activity:\n%s", tried(), f.w.nativeChatActive(), ruleActivity(f.w))
			}
		})
		f.w.continueHostedChat(t.Context())
		chatWaitFor(t, "the reason", func() bool {
			return strings.Contains(ruleActivity(f.w), "the earlier conversation was not continued")
		})
		kept(t, f)
		if err := f.w.startHostedChat(t.Context()); !errors.Is(err, app.ErrNotContinued) && (err == nil || !strings.Contains(err.Error(), "not continued")) || tried() != 1 {
			t.Fatalf("tried %d times without the owner: %v", tried(), err)
		}
		got, err := f.w.openChatForClient(t.Context(), "", true)
		if err != nil || got.ID != f.id || tried() != 2 {
			t.Fatalf("the owner's own try opened %q after %d tries: %v", got.ID, tried(), err)
		}
		if again.session.SessionID != "sess-1" {
			t.Fatalf("it goes on with session %q", again.session.SessionID)
		}
	})
}

// The provider names its session and the chat ends before this window has read
// it: the name is kept, so that the next start goes on with the conversation. A
// record that points at no conversation any more, as for a new chat, stays empty.
func TestSessionNamedAsTheChatEndsIsKept(t *testing.T) {
	for _, moved := range []bool{false, true} {
		w, started := openableChat(t)
		if _, err := w.openChatForClient(t.Context(), "", true); err != nil {
			t.Fatal(err)
		}
		started()[0].events <- chattransport.Event{Kind: chattransport.EventSession, SessionID: "sess-1"}
		root := w.providerRoot()
		chatWaitFor(t, "the saved session", func() bool { return loadChatBinding(root).SessionID == "sess-1" })
		// As if the window had not read it yet.
		saved := loadChatBinding(root)
		saved.SessionID = ""
		want := "sess-1"
		if moved {
			saved.Conversation, want = "", ""
		}
		if err := saveChatBinding(root, saved); err != nil {
			t.Fatal(err)
		}
		w.stopNativeChat()
		if got := loadChatBinding(root).SessionID; got != want {
			t.Fatalf("a new chat was chosen %v: session %q, want %q", moved, got, want)
		}
	}
}
