//go:build linux

package tui

import (
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// chatBoundTo waits until the chat that runs is recorded with its session.
func chatBoundTo(t *testing.T, root string, tr *fakeChatTransport, session string) {
	t.Helper()
	tr.events <- chattransport.Event{Kind: chattransport.EventSession, SessionID: session}
	chatWaitFor(t, "the record of "+session, func() bool { return loadChatBinding(root).SessionID == session })
}

func chatEnded(tr *fakeChatTransport) bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.closed
}

// A new choice of the Marshal is saved, and the open chat gives way to one with
// the new provider that does not go on in the other provider's conversation.
func TestModelSwitchIsSavedAndStartsItsOwnConversation(t *testing.T) {
	signedIn(t)
	marshalSwitchEnvironment(t)
	t.Setenv("HOME", t.TempDir())
	_, w, _ := acceptanceWorkspace(t)
	stubRoleModels(t, w, "claude", "codex")
	stopWorkspaceWatchers(t, w)
	root := w.providerRoot()
	started := drawnChats(t, w)
	if err := saveDefaultProvider(root, "codex"); err != nil {
		t.Fatal(err)
	}
	if err := w.startMarshalChat(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	chatBoundTo(t, root, started()[0], "codex-session")

	if msg, err := w.ExecuteCommand(t.Context(), "/marshal model claude"); err != nil || msg != "The Marshal is now Claude Code." {
		t.Fatalf("%q %v", msg, err)
	}
	if saved := loadDefaultProvider(root); saved != "claude" {
		t.Errorf("saved is %q", saved)
	}
	chats := started()
	if len(chats) != 2 || !chatEnded(chats[0]) || chatEnded(chats[1]) {
		t.Fatalf("%d chats were started; one, with the new provider, has to run", len(chats))
	}
	if provider, live := w.nativeChatDecisionTarget(); !live || provider != "claude" {
		t.Errorf("the open chat is one of %q", provider)
	}
	if s := chats[1].session; s.SessionID != "" || slices.Contains(s.Args, "codex-session") {
		t.Errorf("the new chat goes on in the other provider's conversation: %q %q", s.SessionID, s.Args)
	}
}

// In Manual the chat starts again with the permissions it had, in the same
// conversation. Only the default edition leaves them to the provider.
func TestManualChatKeepsItsPermissionsWhenItStartsAgain(t *testing.T) {
	signedIn(t)
	marshalSwitchEnvironment(t)
	t.Setenv("HOME", t.TempDir())
	_, w, _ := acceptanceWorkspace(t)
	stubRoleModels(t, w, "claude", "codex")
	stopWorkspaceWatchers(t, w)
	root := w.providerRoot()
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	started := drawnChats(t, w)
	if err := saveDefaultProvider(root, "claude"); err != nil {
		t.Fatal(err)
	}
	for i, session := range []string{"", "manual-session"} {
		if err := w.startMarshalChat(t.Context(), root); err != nil {
			t.Fatal(err)
		}
		chats := started()
		if len(chats) != i+1 {
			t.Fatalf("start %d: %d chats", i+1, len(chats))
		}
		s := chats[i].session
		if s.SessionID != session {
			t.Errorf("start %d: the conversation is %q, want %q", i+1, s.SessionID, session)
		}
		own := !slices.Contains(s.Args, "--restricted") && !slices.Contains(s.Args, "--tools") && !slices.Contains(s.Args, "--permission-mode")
		if own != editionExtreme {
			t.Errorf("start %d: the provider's own permissions: %v, want %v: %q", i+1, own, editionExtreme, s.Args)
		}
		if i == 0 {
			chatBoundTo(t, root, chats[0], "manual-session")
			w.stopNativeChat()
		}
	}
}

func TestModelRestartFromPicker(t *testing.T) {
	signedIn(t)
	marshalSwitchEnvironment(t)
	t.Setenv("HOME", t.TempDir())
	_, w, _ := acceptanceWorkspace(t)
	stubRoleModels(t, w, "claude")
	stopWorkspaceWatchers(t, w)
	seedMarshalOffer(t)
	root := w.providerRoot()
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	started := drawnChats(t, w)
	if err := saveDefaultProvider(root, "claude"); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := w.startMarshalChat(ctx, root); err != nil {
		t.Fatal(err)
	}
	chatBoundTo(t, root, started()[0], "manual-session")
	w.openPickerFor(w.marshalPickerConfig(ctx, []pickerCand{{provider: "claude"}}))
	w.cycleMarshalOwn(ctx, false)
	w.cycleMarshalOwn(ctx, false)
	w.screen, w.homeBoard = NewScreen(nil), true
	pressCell(t, w, "Save and restart chat now", 0)
	chats := started()
	if len(chats) != 2 || !chatEnded(chats[0]) || chats[1].session.SessionID != "manual-session" || !argPair(chats[1].session.Args, "--model", "opus") {
		t.Fatalf("%d launches, output %q, picker %+v", len(chats), w.GetUIState().LastOutput, w.marshalPickerPaint().own)
	}
	chatBoundTo(t, root, chats[1], "manual-session")
	r := webSetOwn(t, w, "00112233445566778899aabbccddee22", webboard.MarshalRestartKey, "sonnet low", nil)
	chats = started()
	if r.Status != "done" || len(chats) != 3 || !chatEnded(chats[1]) || !argPair(chats[2].session.Args, "--model", "sonnet") {
		t.Fatalf("web restart: %d launches, %+v", len(chats), r)
	}
}

func TestModelRestartFromAttachedWindow(t *testing.T) {
	signedIn(t)
	marshalSwitchEnvironment(t)
	pair := attachedWindows(t)
	host := pair.board.workspace
	stubRoleModels(t, host, "claude")
	seedMarshalOffer(t)
	setWorkModeQuietly(t, host, marshal.WorkModeManual)
	started := drawnChats(t, host)
	root := host.providerRoot()
	if err := saveDefaultProvider(root, "claude"); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := host.startHostedChat(ctx); err != nil {
		t.Fatal(err)
	}
	chatBoundTo(t, root, started()[0], "manual-session")
	window, client := pair.open(true)
	window.followHostedChat(client)
	chatWaitFor(t, "the idle chat", func() bool { return window.modelRestartTarget("claude") != "" })
	window.openPickerFor(window.marshalPickerConfig(ctx, []pickerCand{{provider: "claude"}}))
	window.cycleMarshalOwn(ctx, false)
	window.cycleMarshalOwn(ctx, false)
	window.handleMarshalPickerKey(ctx, KeyEvent{Type: KeyRune, Rune: 'r'})
	chats := started()
	if len(chats) != 2 || !chatEnded(chats[0]) || !argPair(chats[1].session.Args, "--model", "opus") {
		t.Fatalf("%d launches, output %q", len(chats), window.GetUIState().LastOutput)
	}
}
