package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

func TestEscapeBeforeWord(t *testing.T) {
	for _, word := range []string{"merge order-1", "please", "build", "finish", "drop"} {
		key, n := ParseNextKey([]byte("\x1b" + word))
		if key.Type != KeyEsc || n != 1 {
			t.Errorf("%s lost its first letter", word)
		}
		term := Terminal{readBuf: []byte("\x1b" + word[:1])}
		if !unfinishedEscape(term.readBuf) {
			t.Errorf("split %s consumed as a shortcut", word)
		}
		if key, n = term.decideQuiet(); key.Type == KeyEsc || n != 2 {
			t.Errorf("lost Alt+%s", word[:1])
		}
	}
}

func TestTabDuringConsoleOpening(t *testing.T) {
	w := consoleStatusWorkspace(t)
	consoleViewCommand(t, w, t.Context(), "/view console")
	w.frameLinesFull(120, 40)
	w.opening.mu.Lock()
	w.opening.active, w.opening.done = true, false
	w.opening.mu.Unlock()
	statusPress(t, w, "\t")
	if w.completionOpen || !w.consoleMount.keys || w.openingAnimating() {
		t.Fatal("Tab did not go to KEYS")
	}
}

func TestSpeedWhenModelChoiceReturns(t *testing.T) {
	var log consoleThreadLog
	facts := func(id string) *control.SessionFacts {
		return &control.SessionFacts{Model: control.Choices{Current: control.Ref(id)}}
	}
	log.know(facts("old"))
	log.speed.replies = []replyUsage{{100, time.Second}}
	log.know(facts("old"))
	if _, ok := log.speed.rate(); !ok {
		t.Fatal("same model lost speed")
	}
	log.know(facts("new"))
	if _, ok := log.speed.rate(); ok {
		t.Fatal("still showing the old speed")
	}
}

func TestPermissionWordsStayOnCard(t *testing.T) {
	w := consoleStatusWorkspace(t)
	dvInbox(w, "one.example")
	w.v2m.running = true
	if q := w.attentionQueue(); len(q.items) == 0 || !strings.Contains(q.items[0].Where, "Typing yes") {
		t.Fatalf("missing guidance: %+v", q.items)
	}
	for _, word := range []string{"yes", " No ", "YES.", "allow", "deny"} {
		if reply, ok := w.ownerDecisionReply(word); !ok || !strings.Contains(reply, "click") {
			t.Errorf("%q: %q", word, reply)
		}
	}
	if _, ok := w.ownerDecisionReply("yes please explain"); ok {
		t.Fatal("swallowed a message")
	}
	if len(w.boardInbox()) != 1 {
		t.Fatal("answered permission")
	}
	dvInbox(w)
	if _, ok := w.ownerDecisionReply("yes"); ok {
		t.Fatal("swallowed ordinary yes")
	}
}

func TestSettingsExplainWorkerZeroAndModelStart(t *testing.T) {
	for _, key := range []string{"claude-limit", "global-cap"} {
		if text := settingSentence(settingscatalog.Row{Key: key, Scope: "project"}); !strings.Contains(text, "0 uses") {
			t.Error(text)
		}
	}
	if text := settingRow(settingscatalog.Row{Key: marshalChoiceRow}, "").cells.text; !strings.Contains(text, "next start") {
		t.Error(text)
	}
}

func TestModelRestartNeedsSameIdleChat(t *testing.T) {
	st, w := marshalOwnWorkspace(t, "claude")
	ctx := t.Context()
	tr := newFakeChatTransport()
	w.chat.mu.Lock()
	w.chat.tr, w.chat.launch, w.chat.provider = tr, "first", "claude"
	w.chat.mu.Unlock()
	w.openPickerFor(w.marshalPickerConfig(ctx, []pickerCand{{provider: "claude"}}))
	w.cycleMarshalOwn(ctx, false)
	view := w.marshalPickerPaint()
	if view.own == nil || view.own.restartTarget == "" || view.own.model != "fable" {
		t.Fatalf("missing choice: %+v", view.own)
	}
	w.chat.mu.Lock()
	w.chat.launch = "other"
	w.chat.mu.Unlock()
	w.clickMarshalPicker(ctx, restartPickerRow)
	if got := marshalOwnStored(t, st, w); got.MarshalModel != "fable" || !strings.Contains(w.GetUIState().LastOutput, "next start") {
		t.Fatalf("save: %q, %q", got.MarshalModel, w.GetUIState().LastOutput)
	}
	w.chat.mu.Lock()
	if w.chat.tr != tr {
		w.chat.mu.Unlock()
		t.Fatal("restarted a different chat")
	}
	w.chat.turnRunning = true
	w.chat.mu.Unlock()
	if w.modelRestartTarget("claude") != "" {
		t.Fatal("offered a restart during a turn")
	}
}

func TestModelRestartKeepsChatForUncheckedChoice(t *testing.T) {
	_, w := marshalOwnWorkspace(t, "claude")
	tr := newFakeChatTransport()
	w.chat.mu.Lock()
	w.chat.tr, w.chat.launch, w.chat.provider = tr, "first", "claude"
	w.chat.mu.Unlock()
	ctx := t.Context()
	w.openPickerFor(w.marshalPickerConfig(ctx, []pickerCand{{provider: "claude"}}))
	w.cycleMarshalOwn(ctx, false)
	w.clickMarshalPicker(ctx, restartPickerRow)
	if w.chatNow() != tr || !strings.Contains(w.GetUIState().LastOutput, "checked model") {
		t.Fatalf("unchecked choice closed the chat or gave no guidance: %s", w.GetUIState().LastOutput)
	}
}
