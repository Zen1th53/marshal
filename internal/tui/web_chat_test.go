//go:build linux

package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestWebOffersWaysOnFromAChatThatDidNotOpen(t *testing.T) {
	_, w := engineProject(t)
	old := webViewChat
	t.Cleanup(func() { webViewChat = old })
	var opened []string
	webViewChat = func(_ *Workspace, _ context.Context, args []string) (string, error) {
		opened = append(opened, strings.Join(args, " "))
		return "", nil
	}
	if _, ok := teamCapability(w, webChatNew, webChatTarget); !ok {
		t.Fatal("a new conversation is not offered")
	}
	if _, ok := teamCapability(w, webChatRetry, webChatTarget); ok {
		t.Fatal("another try is offered though nothing failed")
	}
	w.chat.startFailed.Store(&chatStartFailure{errors.New("the earlier conversation was not continued; it stays readable. Press Enter to try again, or type /view chat new to begin a new one")})
	for _, op := range []string{webChatRetry, webChatNew} {
		c, ok := teamCapability(w, op, webChatTarget)
		if !ok || c.AttemptID == "" {
			t.Fatalf("%s is not offered: %+v", op, c)
		}
		if res, _ := w.webTeamEffect(t.Context(), store.WebIntent{Op: c.Op, Key: c.Target.ID, AttemptID: c.AttemptID}, webboard.SettingPayload{}); res.Status != "done" {
			t.Fatalf("%s: %+v", op, res)
		}
	}
	if !slices.Equal(opened, []string{"", "new"}) {
		t.Fatalf("opened %q", opened)
	}
	f := webboard.FromBoard(w.webBoardFrame())
	if strings.Contains(f.NowLine.FromYou+f.Chat.Error, "/view") || strings.Contains(f.NowLine.FromYou+f.Chat.Error, "Enter") {
		t.Fatalf("the page names keys or commands: %q, %q", f.NowLine.FromYou, f.Chat.Error)
	}
}

// resumeHost opens every conversation it is asked for.
type resumeHost struct {
	control.Client
	got chan control.SessionCommand
}

func (h *resumeHost) SessionOperation(_ context.Context, c control.SessionCommand) (control.SessionReply, error) {
	h.got <- c
	return control.SessionReply{State: control.Completed}, nil
}

// One press opens an earlier conversation of another engine and makes that engine
// the Marshal, once for one request, however often the page asks.
func TestWebOpensAConversationWithItsEngine(t *testing.T) {
	_, w := engineProject(t)
	host := &resumeHost{got: make(chan control.SessionCommand, 4)}
	w.executionClient = host
	shown := loadChatBinding(w.providerRoot()).Conversation
	if _, err := w.webResume(t.Context(), "another", "earlier", "codex", "request-0"); !webboard.ConversationRefused(err) || w.currentMarshalProvider() != "claude" {
		t.Fatalf("from an old page: %v", err)
	}
	for range 2 {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		reply, err := w.webResume(ctx, shown, "earlier", "codex", "request-1")
		cancel()
		if err != nil || reply.State != control.Completed {
			t.Fatalf("%+v, %v", reply, err)
		}
	}
	if w.currentMarshalProvider() != "codex" || len(host.got) != 1 {
		t.Fatalf("Marshal %q, %d openings", w.currentMarshalProvider(), len(host.got))
	}
	if got := <-host.got; got.Session != "earlier" {
		t.Fatalf("opened %+v", got)
	}
	if !w.webOpeningKnown(shown, "request-1") || w.webOpeningKnown(shown, "request-2") {
		t.Fatal("the page cannot ask for the answer of its own request only")
	}
}

func TestWebWordsNameNoCommand(t *testing.T) {
	for text, want := range map[string]string{
		manualNextStep: "the next step is yours",
		"an earlier version's Claude chat may still be open in its own window (process 7). Close it and type /view chat closed to continue the conversation here, or type /view chat new to begin a new one.": "an earlier version's Claude chat may still be open in its own window (process 7). Close it and try again, or begin a new conversation.",
		"it was refused. Choose Codex with /marshal model": "it was refused. Choose Codex as your Marshal",
	} {
		if got := webWords(text); got != want {
			t.Errorf("%q became %q", text, got)
		}
	}
}
