//go:build linux

package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// An open conversation with a long history is shown again at the moment its
// turn ends. Every message is there once, and the question that the turn ended
// with waits for the owner.
func TestQuestionWaitsWhenItsConversationIsShownAgain(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-shown-again", false)
	w.screen = NewScreen(nil)
	withChatHost(t, w)
	fake := hostedFake(t, w)
	dir := t.TempDir()
	nativeChatHistoryDir = func(string) (string, error) { return dir, nil }
	const session = "synthetic-session"
	history, err := os.Create(filepath.Join(dir, session+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer history.Close()
	// The provider writes a message down before it tells about it.
	write := func(at time.Time, id, role, text string) {
		t.Helper()
		line, _ := json.Marshal(map[string]any{"type": role, "uuid": id, "sessionId": session,
			"timestamp": at.UTC().Format(time.RFC3339Nano),
			"message":   map[string]any{"role": role, "content": []map[string]any{{"type": "text", "text": text}}}})
		if _, err := history.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	const earlier = 60
	for i := range earlier {
		at := time.Now().Add(-time.Hour + time.Duration(i)*time.Second)
		write(at, fmt.Sprintf("message-%d", i), "user", fmt.Sprintf("message <%d>", i))
		write(at, fmt.Sprintf("answer-%d", i), "assistant", fmt.Sprintf("answer <%d>", i))
	}
	if err := launchHostedFake(t, w); err != nil {
		t.Fatal(err)
	}
	fake.events <- chattransport.Event{Kind: chattransport.EventSession, SessionID: session}
	view := func() *hostChatView {
		w.chat.mu.Lock()
		defer w.chat.mu.Unlock()
		v, _ := w.chat.tr.(*hostChatView)
		return v
	}
	chatWaitFor(t, "the session", func() bool { return view().SessionID() == session })

	for round := range 8 {
		order := chattransport.NewTurn(fmt.Sprintf("order <%d>", round))
		order.Owner = true
		if receipt := w.sendMarshalChat(t.Context(), view(), order); receipt.Err != nil {
			t.Fatal(receipt.Err)
		}
		chatWaitFor(t, "the order at the provider", func() bool { return len(fake.sentTurns()) == round+1 })
		write(time.Now(), order.ID, "user", order.Text) // the provider keeps the ID it was given
		answer := fmt.Sprintf("Which one do you want in round <%d>?", round)
		write(time.Now(), order.ID+"-answer", "assistant", answer)
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			fake.events <- chattransport.Event{Kind: chattransport.EventText, Text: answer}
			fake.events <- chattransport.Event{Kind: chattransport.EventResult}
		}()
		if err := launchHostedFake(t, w); err != nil {
			t.Fatal(err)
		}
		<-ended
		chatWaitFor(t, fmt.Sprintf("the question of round %d", round), w.nativeChatAsked)
		if n := len(chatRoles(w, answer)); n != 1 {
			t.Errorf("round %d: the answer is on the screen %d times", round, n)
		}
		if n := len(chatRoles(w, order.Text)); n != 1 {
			t.Errorf("round %d: the order is on the screen %d times", round, n)
		}
	}
	for i := range earlier {
		for _, text := range []string{fmt.Sprintf("message <%d>", i), fmt.Sprintf("answer <%d>", i)} {
			if n := len(chatRoles(w, text)); n != 1 {
				t.Errorf("%q is on the screen %d times", text, n)
			}
		}
	}
}
