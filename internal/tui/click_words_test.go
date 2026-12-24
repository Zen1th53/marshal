//go:build linux

package tui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// clickLowest presses the left button on the lowest place of text in the frame, as
// a person would who sees it for after.
func clickLowest(t *testing.T, w *Workspace, text string, after time.Duration) (exit bool) {
	t.Helper()
	lines, _, _ := w.frameLines(120, 40)
	seen := time.Now()
	for row := len(lines) - 1; row >= 0; row-- {
		plain := StripANSI(lines[row])
		if at := strings.LastIndex(plain, text); at >= 0 {
			return w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: row + 1, MouseColumn: VisibleLen(plain[:at]) + 2, At: seen.Add(after)})
		}
	}
	t.Fatalf("%q is not on the screen:\n%s", text, StripANSI(strings.Join(lines, "\n")))
	return false
}

// recordCommands keeps the commands that ran.
func recordCommands(t *testing.T) *[]string {
	t.Helper()
	var ran []string
	old := commandSeen
	commandSeen = func(cmd string) { ran = append(ran, strings.TrimSpace(cmd)) }
	t.Cleanup(func() { commandSeen = old })
	return &ran
}

// One click on Yes stops the work, one on No keeps it. The second click of a
// double-click, or one on the words of the question, does neither.
func TestClickAnswersTheStopQuestion(t *testing.T) {
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	ran := recordCommands(t)
	ask := func() {
		t.Helper()
		w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyCtrlX, At: time.Now()})
		if !w.stopAsk.Load() {
			t.Fatal("no question")
		}
	}
	ask()
	clickLowest(t, w, yesWord, 10*time.Millisecond)
	clickLowest(t, w, "Worktrees, branches", time.Second)
	if !w.stopAsk.Load() || len(*ran) != 0 {
		t.Fatalf("the question is open: %v, ran %q", w.stopAsk.Load(), *ran)
	}
	clickLowest(t, w, noWord, time.Second)
	if w.stopAsk.Load() || len(*ran) != 0 {
		t.Fatalf("No: the question is open: %v, ran %q", w.stopAsk.Load(), *ran)
	}
	ask()
	clickLowest(t, w, yesWord, time.Second)
	if w.stopAsk.Load() || !slices.Equal(*ran, []string{"/stop"}) {
		t.Fatalf("Yes: the question is open: %v, ran %q", w.stopAsk.Load(), *ran)
	}
}

func TestClickAnswersAStepOfFunctions(t *testing.T) {
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	ran := recordCommands(t)
	step := PaletteAction{ID: "manual.merge/order-1", Command: "/marshal merge order-1"}
	choose := func() { w.askPaletteStop(KeyEvent{Type: KeyMouse, At: time.Now()}, step) }
	choose()
	clickLowest(t, w, yesWord, 10*time.Millisecond)
	if w.paletteStop.command == "" || len(*ran) != 0 {
		t.Fatal("a double-click answered the question")
	}
	clickLowest(t, w, noWord, time.Second)
	if w.paletteStop.command != "" || len(*ran) != 0 {
		t.Fatal("No did not end the question")
	}
	choose()
	clickLowest(t, w, yesWord, time.Second)
	if !slices.Equal(*ran, []string{"/marshal merge order-1"}) {
		t.Fatalf("ran %q", *ran)
	}
	done := false
	w.askKeyStep(KeyEvent{Type: KeyRune, Rune: 'y', At: time.Now()}, "merge order-2", func() { done = true })
	clickLowest(t, w, yesWord, time.Second)
	if !done || w.typing.ask != nil {
		t.Fatal("Yes did not do the step of a card")
	}
}

func TestClickAnswersTheLeaveQuestion(t *testing.T) {
	w := consoleStatusWorkspace(t)
	mountPanelConsole(t, w, "owner")
	w.requestQuit(t.Context())
	if clickLowest(t, w, leaveWord, 10*time.Millisecond) {
		t.Fatal("a double-click left the terminal")
	}
	if clickLowest(t, w, stayWord, time.Second) {
		t.Fatal("Stay left the terminal")
	}
	if kind, _ := w.quitAsking(); kind != quitAskNone {
		t.Fatal("Stay did not end the question")
	}
	w.requestQuit(t.Context())
	if !clickLowest(t, w, leaveWord, time.Second) {
		t.Fatal("Leave did not leave")
	}
}

// What the owner needs stands in the list before a word is typed.
func TestFunctionsListWorkersLimitsWebAndLeave(t *testing.T) {
	w := consoleStatusWorkspace(t)
	c := mountPanelConsole(t, w, "owner")
	all := append(w.registryPaletteActions(), PaletteAction{ID: "worker.pane/claude-1", Title: "Open worker claude-1"})
	var got []string
	for _, a := range w.consoleFunctions(c, all) {
		got = append(got, a.Title)
	}
	for _, want := range []string{"Open worker claude-1", "Limits and host", "Open the Web Board", "Leave this terminal"} {
		if !slices.Contains(got, want) {
			t.Errorf("%q is not in %q", want, got)
		}
	}
	run := marshal.Run{State: marshal.Verifying, Settings: marshal.Settings{WorkMode: marshal.WorkModeManual}}
	if p := (&MarshalPanel{run: run}); !p.finalCheckOpen() {
		t.Error("the check is not offered before the delivery")
	}
	run.State = marshal.Closed
	if p := (&MarshalPanel{run: run}); p.finalCheckOpen() {
		t.Error("the check is offered after the delivery")
	}
	statusPress(t, w, "\x0b")
	clickLowest(t, w, "Limits and host", time.Second)
	if !c.panels.Open() || !strings.Contains(waitingFrame(w, 120, 40), "Limits and host") {
		t.Fatal("a click did not open the limits")
	}
	w.consolePanelInput(context.Background(), KeyEvent{Type: KeyEsc})
	statusPress(t, w, "\x0b")
	clickLowest(t, w, "Leave this terminal", time.Second)
	if kind, _ := w.quitAsking(); kind == quitAskNone {
		t.Fatal("a click did not ask")
	}
}

// The note of a returned task is sent, or given up, by a click.
func TestClickSendsTheNoteOfAReturn(t *testing.T) {
	inChat := mountThreadChat(t, newFakeChatTransport())
	chooseWorkModeForTest(t, inChat)
	inChat.refreshBoardSettings(t.Context())
	inChat.endOpening()
	alone := consoleStatusWorkspace(t)
	mountPanelConsole(t, alone, "owner")
	ran := recordCommands(t)
	for name, w := range map[string]*Workspace{"with a conversation": inChat, "without one": alone} {
		t.Run(name, func(t *testing.T) {
			*ran = nil
			open := func() {
				w.runPaletteAction(t.Context(), PaletteAction{ID: "manual.return/order-1", Command: "/marshal return order-1 "})
			}
			open()
			clickLowest(t, w, sendWord, time.Second)
			if len(*ran) != 0 || w.composer.Text() == "" {
				t.Fatal("an empty note was sent")
			}
			w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: "use the other name"})
			clickLowest(t, w, sendWord, time.Second)
			if !slices.Equal(*ran, []string{"/marshal return order-1 use the other name"}) {
				t.Fatalf("ran %q", *ran)
			}
			open()
			clickLowest(t, w, cancelWord, time.Second)
			if w.composer.Text() != "" || w.composing() || len(*ran) != 1 {
				t.Fatalf("draft %q, ran %q", w.composer.Text(), *ran)
			}
		})
	}
}

// One click opens the list of the models, the levels or the modes of the Marshal's
// conversation, and a second one there chooses.
func TestClickChoosesModelLevelAndMode(t *testing.T) {
	options := func(label string) control.Choices {
		return control.Choices{Current: "first", Options: []control.Choice{{ID: "first"}, {ID: "second", Name: label}}}
	}
	w, h, _ := offeredComposer(t, control.SessionFacts{Provider: "claude", Model: options("New model"), Mode: options("New mode"), Level: options("New level")})
	chooseWorkModeForTest(t, w)
	w.refreshBoardSettings(t.Context())
	w.screen, w.homeBoard = NewScreen(nil), true
	consoleViewCommand(t, w, t.Context(), "/view console")
	w.endOpening()
	want := []control.SessionOperation{control.ChooseModel{Model: "second"}, control.ChooseLevel{Level: "second"}, control.ChooseMode{Mode: "second"}}
	for i, c := range [][2]string{{"Model: ", "New model"}, {"Thinking: ", "New level"}, {"Mode: ", "New mode"}} {
		w.focusNativeChat(i%2 == 0) // in TYPE and in KEYS
		clickLowest(t, w, c[0], 0)
		if len(h.operations()) != i {
			t.Fatal("the first click chose a value")
		}
		clickLowest(t, w, c[1], 0)
		chatWaitFor(t, c[1], func() bool {
			w.chatLine.mu.Lock()
			defer w.chatLine.mu.Unlock()
			return w.chatLine.setting == "" && len(h.operations()) == i+1
		})
	}
	if got := h.operations(); !slices.Equal(got, want) {
		t.Fatalf("chose %+v", got)
	}
}

// The waiting messages open, are chosen, changed and removed by clicks.
func TestClickTheWaitingMessagesAndTheHelpLine(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "hosted-clicks")
	t.Cleanup(w.Close)
	h := &journalHost{hub: control.NewHub("one", 32), epoch: "one"}
	h.turn(1)
	h.queue = []control.QueuedMessage{{ID: "m2", Revision: 1, State: "intent", Text: "first one"}, {ID: "m3", Revision: 1, State: "intent", Text: "second one"}}
	w.executionClient = h
	w.boardSettings.workMode = "manual"
	w.screen = NewScreen(nil)
	w.mu.Lock()
	w.homeBoard, w.state.Marshal = true, &MarshalPanel{RunID: "run"}
	w.mu.Unlock()
	w.chat.mu.Lock()
	w.chat.tr = journalChat{newFakeChatTransport()}
	w.chat.mu.Unlock()
	if _, err := w.handleCommand(t.Context(), "/view console"); err != nil {
		t.Fatal(err)
	}
	w.focusNativeChat(true)
	c := w.mountedConsole()
	chatWaitFor(t, "the line", func() bool { return strings.Contains(mountedThreadFrame(w), "2 messages wait.") })
	clickLowest(t, w, "Ctrl+F Find", 0)
	if !c.thread.nav.finding {
		t.Fatal("a click did not open the search")
	}
	clickLowest(t, w, "Ctrl+F close", 0)
	if c.thread.nav.finding {
		t.Fatal("a click did not close the search")
	}
	clickLowest(t, w, deliveryShow, 0)
	if !c.delivery.open || !c.keys {
		t.Fatal("a click did not open the messages")
	}
	clickLowest(t, w, "second one", 0)
	if c.delivery.at != "m3" {
		t.Fatalf("chosen %q", c.delivery.at)
	}
	clickLowest(t, w, "d remove", time.Second)
	if c.delivery.removing != "m3" {
		t.Fatal("remove did not ask")
	}
	clickLowest(t, w, "d remove for good", 10*time.Millisecond)
	if c.delivery.busy || c.delivery.removing != "m3" {
		t.Fatal("a double-click removed the message")
	}
	clickLowest(t, w, "Esc keep it", time.Second)
	if c.delivery.removing != "" || !c.delivery.open {
		t.Fatal("keep did not keep it")
	}
	clickLowest(t, w, "e edit", time.Second)
	chatWaitFor(t, "the editor", func() bool { return strings.Contains(mountedThreadFrame(w), deliverySave) })
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: " more"})
	clickLowest(t, w, deliverySave, time.Second)
	chatWaitFor(t, "Saved.", func() bool { return strings.Contains(mountedThreadFrame(w), "Saved.") })
	clickLowest(t, w, "u close", time.Second)
	if c.delivery.open {
		t.Fatal("a click did not close the messages")
	}
}
