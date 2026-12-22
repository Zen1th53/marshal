package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

const goalWithOrders = "Save the goal: a small Python command tide.py that prints the next high tide time from a start time HH:MM, 12 hours 25 minutes later, standard library only. Make one single task for it and build it."
const goalBeforeOrders = "a small Python command tide.py that prints the next high tide time from a start time HH:MM, 12 hours 25 minutes later, standard library only."

// manualChatWorkspace is a Manual project with a live structured chat that
// records what the Marshal is sent.
func manualChatWorkspace(t *testing.T) (*Workspace, *typedChatTransport) {
	t.Helper()
	w, _ := receiptTestWorkspace(t, "manual-orders")
	enableManualPlanningForTest(t, w)
	tr := &typedChatTransport{}
	w.chat.mu.Lock()
	w.chat.tr, w.chat.provider, w.chat.status = tr, "claude", "live"
	w.chat.view.SetFocused(true)
	w.chat.mu.Unlock()
	t.Cleanup(func() {
		w.commandWG.Wait()
		w.chat.mu.Lock()
		w.chat.tr = nil
		w.chat.mu.Unlock()
	})
	return w, tr
}

func (r *typedChatTransport) texts() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.sent)
}

// chatEntries is everything the docked chat shows from one speaker.
func chatEntries(w *Workspace, role chat.Role) string {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	var out []string
	for _, e := range w.chat.view.Entries() {
		if e.Role == role {
			out = append(out, e.Text)
		}
	}
	return strings.Join(out, "\n")
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func savedManualGoal(t *testing.T, w *Workspace) string {
	t.Helper()
	goal, err := w.manualGoal(t.Context())
	if errors.Is(err, model.ErrGoalNotFound) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return goal.DesiredOutcome
}

// The three places an owner can write a line to the Marshal.
var manualOrderEntries = map[string]func(t *testing.T, w *Workspace, text string){
	"structured chat": func(t *testing.T, w *Workspace, text string) {
		w.handleNativeChatKey(t.Context(), KeyEvent{Type: KeyPaste, Paste: text, At: time.Now()})
		if !w.handleNativeChatKey(t.Context(), KeyEvent{Type: KeyEnter}) {
			t.Fatal("the chat did not take Enter")
		}
	},
	"Board line": func(t *testing.T, w *Workspace, text string) {
		if _, err, handled := w.terminalSentence(t.Context(), text); err != nil {
			t.Fatal(err)
		} else if !handled {
			w.sayToMarshal(t.Context(), text)
		}
	},
	"Web chat box": func(t *testing.T, w *Workspace, text string) {
		if res := w.webSay(text); res.Status == "refused" {
			t.Fatalf("Web message refused: %s", res.Text)
		}
	},
}

// Orders after "save the goal: …" never become goal text and are never
// dropped: the goal is saved in the owner's words and the message reaches the
// Marshal, who carries out the rest.
func TestGoalSentenceWithOrdersSavesTheGoalAndReachesTheMarshal(t *testing.T) {
	for name, send := range manualOrderEntries {
		t.Run(name, func(t *testing.T) {
			w, tr := manualChatWorkspace(t)
			send(t, w, goalWithOrders)
			waitUntil(t, "the message at the Marshal chat", func() bool { return tr.count() > 0 })
			if got := tr.texts(); len(got) != 1 || got[0] != goalWithOrders {
				t.Fatalf("the Marshal was sent %q", got)
			}
			if got := savedManualGoal(t, w); got != goalBeforeOrders {
				t.Fatalf("saved goal = %q", got)
			}
			if notes := chatEntries(w, chat.Note); !strings.Contains(notes, "Goal saved: "+goalBeforeOrders) {
				t.Fatalf("the chat does not say what was saved: %q", notes)
			}
		})
	}
}

// A goal alone works as before, whatever its number of sentences: it is saved
// whole and nothing is sent to the chat.
func TestGoalSentenceAloneIsSavedWhole(t *testing.T) {
	for _, goal := range []string{
		"Document the interface",
		"a small text formatter. Use the standard library only. The output must be one line.",
		"Document the build and task commands.",
		"Show the example “Make one single task for it and build it.” in the help.",
		"a parser. It must refuse empty input, and then print the reason.",
	} {
		for name, send := range manualOrderEntries {
			t.Run(name, func(t *testing.T) {
				w, tr := manualChatWorkspace(t)
				send(t, w, "Save the goal: "+goal)
				waitUntil(t, "the saved goal", func() bool { return savedManualGoal(t, w) != "" })
				if got := savedManualGoal(t, w); got != goal {
					t.Fatalf("saved goal = %q, want %q", got, goal)
				}
				if got := tr.texts(); len(got) != 0 {
					t.Fatalf("a goal alone was also sent to the chat: %q", got)
				}
			})
		}
	}
}

// When goal and orders cannot be told apart with confidence, nothing is saved
// and the whole message goes to the Marshal unchanged.
func TestUnclearGoalAndOrdersGoWholeToTheMarshal(t *testing.T) {
	for _, text := range []string{
		"Save the goal: a tide command, then build it",
		"Save the goal: a tide command. Make one task for it and build it. The output must be HH:MM.",
		"Save the goal: a tide command. Have codex write it with two workers.",
		"Save the goal: a tide command. Do not build it yet.",
	} {
		w, tr := manualChatWorkspace(t)
		manualOrderEntries["structured chat"](t, w, text)
		waitUntil(t, "the message at the Marshal chat", func() bool { return tr.count() > 0 })
		if got := tr.texts(); len(got) != 1 || got[0] != text {
			t.Fatalf("the Marshal was sent %q, want %q", got, text)
		}
		if got := savedManualGoal(t, w); got != "" {
			t.Fatalf("%q saved the goal %q", text, got)
		}
	}
}

// With another goal already saved the orders would run under that goal, so the
// message is refused with the reason and nothing is sent.
func TestGoalSentenceWithOrdersRefusedWhenAnotherGoalIsSaved(t *testing.T) {
	w, tr := manualChatWorkspace(t)
	if _, err := w.ExecuteCommand(t.Context(), "/goal create Document the interface"); err != nil {
		t.Fatal(err)
	}
	manualOrderEntries["structured chat"](t, w, goalWithOrders)
	notes := chatEntries(w, chat.Note)
	if !strings.Contains(notes, "already has a goal") || !strings.Contains(notes, "were not sent") {
		t.Fatalf("no reason in the chat: %q", notes)
	}
	if res := w.webSay(goalWithOrders); res.Status != "refused" || !strings.Contains(res.Text, "were not sent") {
		t.Fatalf("Web answer = %+v", res)
	}
	if got := savedManualGoal(t, w); got != "Document the interface" || tr.count() != 0 {
		t.Fatalf("goal %q, sent %q", got, tr.texts())
	}
}

// commandsRun records the typed commands a sentence stands for.
func commandsRun(t *testing.T) func() []string {
	t.Helper()
	var mu sync.Mutex
	var got []string
	old := commandSeen
	commandSeen = func(cmd string) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, cmd)
	}
	t.Cleanup(func() { commandSeen = old })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

func manualOrdersRun(t *testing.T, w *Workspace) string {
	t.Helper()
	const runID = "RUN-orders"
	run := marshal.Run{State: marshal.Dispatching, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{
		{PlanTaskID: "order-5", State: marshal.HandedIn, ResultCommit: "result"},
		{PlanTaskID: "order-6", State: marshal.Dispatched},
		{PlanTaskID: "order-7", State: marshal.Queued},
	}}
	run.Settings.WorkMode = marshal.WorkModeManual
	service, _ := seedMarshalRunForReceiptTest(t, w, runID, run)
	// order-6 is being built by a worker now.
	t.Cleanup(w.trackManualBuild(w.marshalSession(), service, runID, "codex", "build", "order-6"))
	return runID
}

// While one task builds, a step said in the chat for another task is decided
// by the typed command it stands for, not refused because of the build.
func TestChatOrderForOneTaskIsNotHeldByAnotherBuild(t *testing.T) {
	for said, typed := range map[string]string{
		"merge order-5":  "/marshal merge RUN-orders/order-5",
		"Merge Order-5":  "/marshal merge RUN-orders/order-5",
		"review order-5": "/marshal review RUN-orders/order-5",
		"build order-7":  "/marshal build RUN-orders/order-7",
		"drop order-7":   "/marshal drop RUN-orders/order-7",

		"accept order-5 without review": "/marshal accept-unreviewed RUN-orders/order-5",
	} {
		t.Run(said, func(t *testing.T) {
			w, tr := manualChatWorkspace(t)
			manualOrdersRun(t, w)
			ran := commandsRun(t)
			manualOrderEntries["structured chat"](t, w, said)
			got := ran()
			// A step whose button is offered anyway names the task without its run.
			if len(got) != 1 || got[0] != typed && got[0] != strings.Replace(typed, "RUN-orders/", "", 1) {
				t.Fatalf("ran %q, want %q; the chat said %q", got, typed, chatEntries(w, chat.Note))
			}
			w.commandWG.Wait()
			if tr.count() != 0 || strings.Contains(chatEntries(w, chat.Note), "Not now") {
				t.Fatalf("sent %q, notes %q", tr.texts(), chatEntries(w, chat.Note))
			}
		})
	}
	t.Run("Web", func(t *testing.T) {
		for _, said := range []string{"merge order-5", "drop order-7", "accept order-5 without review"} {
			w, tr := manualChatWorkspace(t)
			manualOrdersRun(t, w)
			if res := w.webSay(said); strings.Contains(res.Text, "Not now") || tr.count() != 0 {
				t.Fatalf("Web %q = %+v, sent %q", said, res, tr.texts())
			}
			w.commandWG.Wait()
		}
	})
}

// A refusal of the chat order is the typed command's own: same words.
func TestChatOrderAndTypedCommandGiveTheSameReason(t *testing.T) {
	answer := func(line string) string {
		w, _ := manualChatWorkspace(t)
		manualOrdersRun(t, w)
		sentence, ok := parseManualSentence(line)
		if ok {
			var refusal string
			line, refusal, ok = w.terminalSentenceCommand(t.Context(), sentence)
			if !ok || line == "" {
				t.Fatalf("no command for %+v: %q", sentence, refusal)
			}
		}
		reply, err := w.ExecuteCommand(t.Context(), line)
		if err != nil {
			return err.Error()
		}
		return reply
	}
	// order-7 has not been built, so it cannot be merged.
	said, typed := answer("merge order-7"), answer("/marshal merge order-7")
	if said != typed || strings.Contains(said, "Not now") {
		t.Fatalf("chat order: %q\ntyped command: %q", said, typed)
	}
}

// A name no Manual run has is not a step: the words go to the Marshal.
func TestChatOrderForAnUnknownTaskGoesToTheMarshal(t *testing.T) {
	w, tr := manualChatWorkspace(t)
	manualOrdersRun(t, w)
	manualOrderEntries["structured chat"](t, w, "review dashboard")
	waitUntil(t, "the message at the Marshal chat", func() bool { return tr.count() == 1 })
}

// Words about stopping, quitting or the mode do none of it.
func TestTypedSentenceNeverStopsQuitsOrSwitchesMode(t *testing.T) {
	w, tr := manualChatWorkspace(t)
	ran := commandsRun(t)
	const text = "stop, quit and switch mode"
	manualOrderEntries["structured chat"](t, w, text)
	waitUntil(t, "the message at the Marshal chat", func() bool { return tr.count() == 1 })
	manual, err := w.manualMode(context.Background())
	if got := tr.texts(); got[0] != text || len(ran()) != 0 || w.commandExitRequested() || err != nil || !manual {
		t.Fatalf("sent %q, ran %q, exit %v, Manual %v, %v", got, ran(), w.commandExitRequested(), manual, err)
	}
}

// Esc closes an open answer; the line typed right after it arrives whole.
func TestLineAfterClosingAnAnswerKeepsItsFirstLetter(t *testing.T) {
	for _, line := range []string{"merge order-1", "build order-1", "Order one"} {
		w, _ := manualChatWorkspace(t)
		w.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
		w.homeBoard = true
		w.publishBoardAnswer("first line\nsecond line", false, nil)
		if !w.boardVisible() || w.boardAnswerText() == "" {
			t.Fatal("no answer is open over the Board")
		}
		for buf := []byte("\x1b" + line); len(buf) > 0; {
			event, n := ParseNextKey(buf)
			if n == 0 {
				t.Fatalf("the parser stopped at %q", buf)
			}
			w.handleNativeChatKey(t.Context(), event)
			buf = buf[n:]
		}
		w.chat.mu.Lock()
		got := w.chat.view.Text()
		w.chat.mu.Unlock()
		if got != line {
			t.Errorf("composer = %q, want %q", got, line)
		}
		if w.boardAnswerText() != "" {
			t.Error("Esc left the answer open")
		}
	}
}
