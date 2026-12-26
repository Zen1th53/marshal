package engines

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestDamagedAnswer(t *testing.T) {
	for _, usage := range []object{{"inputTokens": "many"}, {"inputTokens": int64(1<<63 - 1), "cachedReadTokens": 1}} {
		h, _ := headWith(t, "codex", func(*fake, <-chan struct{}) object { return object{"stopReason": "end_turn", "usage": usage} })
		s := start(t, h, "codex")
		got := seen(t, h, s, h.Send(t.Context(), s, Message{Text: "Go"}), nil)
		if len(got) != 1 || !strings.HasPrefix(got[0], "failed false Codex ") {
			t.Error(got)
		}
	}
}

func TestStreamUnderLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("large stream")
	}
	const phrase = "O\u2018zbekcha \u040e\u0437\u0431\u0435\u043a\u0447\u0430 \u041f\u0440\u0438\u0432\u0435\u0442 \U0001f469\u200d\U0001f4bb\n"
	const count = 20000
	large := strings.Repeat(phrase, 100000)
	h, _ := headWith(t, "antigravity", func(f *fake, _ <-chan struct{}) object {
		f.text("agent_thought_chunk", "t", phrase+"\x00")
		f.text("agent_message_chunk", "m", large)
		for range count {
			f.text("agent_message_chunk", "m", phrase)
		}
		f.text("agent_message_chunk", "m", "\x1b\x7f\u202e")
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "antigravity")
	began := time.Now()
	n, ends := 0, 0
	for e := range h.Send(t.Context(), s, Message{Text: phrase}) {
		switch e.Kind {
		case KindText:
			want := phrase
			if n == 0 {
				want = large
				t.Log(len(large), "bytes in", time.Since(began))
			}
			if n == count+1 {
				want = "\u00b7\u00b7\u00b7"
			}
			if e.Text != want {
				t.Errorf("mismatch at %d (%d bytes)", n, len(e.Text))
			}
			n++
		case KindThinking:
			if e.Thinking.On && e.Thinking.Text != phrase+"\u00b7" {
				t.Error("unsafe thought")
			}
		case KindFinished:
			ends++
		case KindFailed:
			t.Fatal(e.Failed.Text)
		}
	}
	if n != count+2 || ends != 1 {
		t.Fatal(n, ends)
	}
	t.Log(n, "pieces in", time.Since(began))
}

func TestHungTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := headWith(t, "codex", nil)
		f.cancel = make(chan struct{})
		f.silent = "session/prompt"
		f.reached = make(chan struct{})
		s := start(t, h, "codex")
		reply := h.Send(context.Background(), s, Message{Text: "One"})
		<-f.reached
		time.Sleep(time.Hour)
		if got := seen(t, h, s, h.Send(t.Context(), s, Message{Text: "Two"}), nil); len(got) != 1 || !strings.Contains(got[0], "still answering") {
			t.Fatal(got)
		}
		h.Cancel(s)
		h.Cancel(s)
		same(t, seen(t, h, s, reply, nil), "failed true You stopped this answer.")
		if h.Alive(s) {
			t.Error("hung adapter still alive")
		}
	})
}

func TestOldProgram(t *testing.T) {
	for _, engine := range []string{"claude", "codex", "antigravity"} {
		for _, protocol := range []int{0, 1} {
			h, _ := headWith(t, engine, nil)
			anew(h, engine, func(f *fake) {
				f.protocol = protocol
				f.refuse = map[string]object{"session/new": {"code": -32603, "message": "This version is too old.\nTraceback (most recent call last):\n  File \"private\", line 1"}}
			})
			_, failed := h.OpenTelling(t.Context(), Order{Engine: engine, Folder: t.TempDir()}, nil)
			if failed == nil || failed.Button == nil || !strings.HasPrefix(failed.Button.Label, "Get ") || !strings.HasPrefix(failed.Button.Page, "https://") || strings.ContainsAny(failed.Text, "{}\n") || strings.Contains(failed.Text, "private") {
				t.Fatalf("%s: %+v", engine, failed)
			}
		}
	}
}

func TestLateState(t *testing.T) {
	h, f := headWith(t, "codex", nil)
	f.who = object{"state": "authenticated"}
	f.beforeStatus = object{"state": "unauthenticated"}
	f.afterChoice = "read-only"
	s := start(t, h, "codex")
	if _, failed := h.SetMode(t.Context(), s, "workspace-write"); failed != nil {
		t.Fatal(failed.Text)
	}
	a, failed := h.Check(t.Context(), "codex", "")
	if failed != nil || a.SignIn != SignedOut || len(a.Limits) > 0 || h.Modes(s).Now != "read-only" {
		t.Fatal(a, failed, h.Modes(s))
	}
}

func TestIndependentSessions(t *testing.T) {
	h, _ := headWith(t, "claude", nil)
	first := start(t, h, "claude")
	other, _ := headWith(t, "codex", nil)
	next := start(t, other, "codex")
	if first == next || other.Close(first) != nil || !other.Alive(next) {
		t.Fatal("a different session was closed")
	}
}

func TestRepeatedRequest(t *testing.T) {
	h, _ := headWith(t, "codex", func(f *fake, stop <-chan struct{}) object {
		f.mu.Lock()
		f.answers["same"] = make(chan json.RawMessage, 2)
		f.mu.Unlock()
		for range 2 {
			f.write(object{"id": "same", "method": "session/request_permission", "params": call(object{"toolCallId": "a", "kind": "execute", "title": "Check"})})
		}
		f.text("agent_message_chunk", "m", "Ready.")
		<-stop
		return object{"stopReason": "cancelled"}
	})
	s := start(t, h, "codex")
	questions := 0
	for e := range h.Send(t.Context(), s, Message{Text: "Go"}) {
		switch e.Kind {
		case KindQuestion:
			if !e.Question.Withdrawn {
				questions++
			}
		case KindText:
			h.Cancel(s)
		}
	}
	if questions != 1 {
		t.Fatal(questions)
	}
}

func TestAdviserModeLost(t *testing.T) {
	h, f := headWith(t, "codex", func(*fake, <-chan struct{}) object { return object{"stopReason": "end_turn"} })
	s, failed := h.OpenTelling(t.Context(), Order{Engine: "codex", Folder: t.TempDir(), Advises: true}, nil)
	if failed != nil {
		t.Fatal(failed.Text)
	}
	f.update("current_mode_update", object{"currentModeId": "workspace-write"})
	h.Limits(t.Context())
	got := seen(t, h, s, h.Send(t.Context(), s, Message{Text: "Go"}), nil)
	if len(got) != 1 || !strings.HasPrefix(got[0], "failed false") || len(f.told) != 0 {
		t.Fatal(got)
	}
}

func TestSignOutDuringReply(t *testing.T) {
	h, _ := headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
		f.write(object{"method": "auth/status_update", "params": object{"state": "unauthenticated"}})
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "claude")
	for range h.Send(t.Context(), s, Message{Text: "Go"}) {
	}
	if a := of(h, "claude")[0]; a.SignIn != SignedOut {
		t.Fatal(a)
	}
}

func TestPlayedEffort(t *testing.T) {
	h, _ := playedHead(t, "levels.play")
	const level = "\u045e\u0440\u0442\u0430"
	if err := os.WriteFile(os.Getenv(playedVariable), []byte("model: m | M | Model | "+level+"*, high\notherwise\n  say: Yes."), 0600); err != nil {
		t.Fatal(err)
	}
	list, failed := h.ModelsOf(t.Context(), playedEngine, "")
	if failed != nil || len(list.List) != 1 || len(list.List[0].Efforts) != 2 || list.List[0].Efforts[0].Name != "\u040e\u0440\u0442\u0430" {
		t.Fatal(list, failed)
	}
	s := start(t, h, playedEngine)
	if _, failed := h.SetModel(t.Context(), s, "m", "absent"); failed == nil || !strings.Contains(failed.Text, "effort") {
		t.Fatal(failed)
	}
}
