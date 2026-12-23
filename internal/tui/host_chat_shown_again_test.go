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
// turn ends. Every message is there once, whichever of the two comes first.
func TestLongConversationShownAgainWhileATurnEnds(t *testing.T) {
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

	sent := 0
	send := func(text string) chattransport.Turn {
		t.Helper()
		order := chattransport.NewTurn(text)
		order.Owner = true
		if receipt := w.sendMarshalChat(t.Context(), view(), order); receipt.Err != nil {
			t.Fatal(receipt.Err)
		}
		sent++
		chatWaitFor(t, text+" at the provider", func() bool { return len(fake.sentTurns()) == sent })
		write(time.Now(), order.ID, "user", order.Text) // the provider keeps the ID it was given
		return order
	}
	answer := func(order chattransport.Turn, text string) {
		fake.events <- chattransport.Event{Kind: chattransport.EventText, MessageID: order.ID + "-answer", Text: text}
		fake.events <- chattransport.Event{Kind: chattransport.EventResult}
	}
	once := func(text string) {
		t.Helper()
		if n := len(chatRoles(w, text)); n != 1 {
			t.Errorf("%q is on the screen %d times", text, n)
		}
	}
	const rounds = 8
	for round := range rounds {
		order, text := send(fmt.Sprintf("order <%d>", round)), fmt.Sprintf("result <%d>", round)
		write(time.Now(), order.ID+"-answer", "assistant", text)
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			answer(order, text)
		}()
		if err := launchHostedFake(t, w); err != nil {
			t.Fatal(err)
		}
		<-ended
		// What this window shows of the next turn comes after all of the last one.
		next, reply := send(fmt.Sprintf("next <%d>", round)), fmt.Sprintf("reply <%d>", round)
		write(time.Now(), next.ID+"-answer", "assistant", reply)
		answer(next, reply)
		chatWaitFor(t, reply, func() bool { return len(chatRoles(w, reply)) > 0 })
		for _, text := range []string{order.Text, text, reply} {
			once(text)
		}
	}
	for i := range earlier {
		once(fmt.Sprintf("message <%d>", i))
		once(fmt.Sprintf("answer <%d>", i))
	}
}
