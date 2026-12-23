//go:build linux

package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

// The list of conversations begins with a new one, names the open one, says why
// one was not continued, and is searched by typing.
func TestConversationList(t *testing.T) {
	w := emptyBoardWorkspace(t)
	if err := saveChatBinding(w.providerRoot(), chatBinding{Provider: "codex", Conversation: "chat-open"}); err != nil {
		t.Fatal(err)
	}
	yes, no := true, false
	at := time.Now().Add(-time.Hour)
	entry := func(id, title string, open *bool, state, reason string) control.SessionEntry {
		e := control.SessionEntry{Session: control.Ref(id), Provider: "codex", Title: control.Text(title), Open: open, UpdatedAt: at}
		e.Recovery.State, e.Recovery.Reason = state, control.Text(reason)
		return e
	}
	rows := w.conversationRows(&control.SessionList{Sessions: []control.SessionEntry{
		entry("chat-open", "parser work", &yes, "", ""),
		entry("chat-refused", "old billing", &no, "refused", "no conversation found"),
		entry("chat-cut", "short one", &no, "cut-off", ""),
		entry("chat-lost", "at the crash", &no, "lost", ""),
	}})
	if rows[0].Title != "Start a new conversation" {
		t.Fatalf("the first row is %+v", rows[0])
	}
	byID := map[string]PaletteAction{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	for id, want := range map[string][2]string{
		"chat-open":    {"open now", ""},
		"chat-refused": {"not continued", "Not continued: no conversation found"},
		"chat-cut":     {"not continued", "It was not continued. Enter tries again."},
		"chat-lost":    {"interrupted", "Marshal ended while it was open. Enter continues it."},
	} {
		if r := byID["sessions.open/"+id]; r.Shortcut != want[0] || r.Reason != want[1] || r.Run == nil || r.Disabled {
			t.Errorf("%s: %q, %q", id, r.Shortcut, r.Reason)
		}
	}

	p := NewCommandPalette(w.theme, nil)
	p.OpenList(paletteList{title: "CONVERSATIONS", empty: "no such conversation"}, rows)
	for _, r := range "billing" {
		p.HandleKey(KeyEvent{Type: KeyRune, Rune: r})
	}
	if got, _ := p.HandleKey(KeyEvent{Type: KeyEnter}); got == nil || got.ID != "sessions.open/chat-refused" {
		t.Fatalf("the search chose %+v", got)
	}
}

// After a conversation was opened from the list the owner types into it, unless
// something else was begun meanwhile.
func TestKeyboardAfterAConversationWasOpened(t *testing.T) {
	for _, began := range []bool{false, true} {
		w := emptyBoardWorkspace(t)
		w.homeBoard = true
		w.uiEvents = make(chan func(), 8)
		withDrawnChat(t, w)
		w.focusNativeChat(false)
		if began {
			w.openSay()
			w.composer.SetText("another thought")
		}
		w.focusOpened(t.Context())
		for len(w.uiEvents) > 0 {
			(<-w.uiEvents)()
		}
		w.chat.mu.Lock()
		inChat := w.chat.view.Focused()
		w.chat.mu.Unlock()
		if inChat == began {
			t.Fatalf("with something begun %v the keyboard is in the chat: %v", began, inChat)
		}
	}
}

// When the provider does not continue the conversation that was chosen, the one
// that was open comes back, and no new one takes its place.
func TestRefusedConversationGivesBackTheEarlierOne(t *testing.T) {
	w, started := openableChat(t)
	named := func(session string) string {
		t.Helper()
		all := started()
		all[len(all)-1].events <- chattransport.Event{Kind: chattransport.EventSession, SessionID: session}
		chatWaitFor(t, session, func() bool { v := w.hostedView(); return v != nil && v.SessionID() == session })
		return w.hostedView().ConversationID()
	}
	if _, err := w.openChatForClient(t.Context(), "", true); err != nil {
		t.Fatal(err)
	}
	first := named("sess-1")
	// A conversation without a message counts as a new one and would be given again.
	if err := w.hostedView().Send(t.Context(), chattransport.NewTurn("hello")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.openChatForClient(t.Context(), "", false); err != nil {
		t.Fatal(err)
	}
	second := named("sess-2")
	if first == second {
		t.Fatal("no second conversation was opened")
	}

	var back *fakeChatTransport
	tries := 0
	standInProvider(t, func(string) (chattransport.Transport, error) {
		if tries++; tries == 1 {
			return startRefuser{newFakeChatTransport()}, nil
		}
		back = newFakeChatTransport()
		return back, nil
	})
	_, err := w.openChatForClient(t.Context(), first, true)
	if err == nil || !strings.Contains(err.Error(), "this conversation could not be opened") || errors.Is(err, context.Canceled) {
		t.Fatalf("the owner reads %v", err)
	}
	view := w.hostedView()
	if view == nil || view.ConversationID() != second || loadChatBinding(w.providerRoot()).Conversation != second {
		t.Fatalf("open is %v, saved %q, want %q", view, loadChatBinding(w.providerRoot()).Conversation, second)
	}
	if tries != 2 || back.session.SessionID != "sess-2" {
		t.Fatalf("after %d starts the provider continues %+v", tries, back)
	}
}
