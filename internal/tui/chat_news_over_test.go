//go:build linux

package tui

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// The line under the card repeats the newest result only while it is true of its
// run. When it is over, the line is empty: the news before it is no truer.
func TestResultThatIsOverLeavesTheLineEmpty(t *testing.T) {
	built := marshal.Task{PlanTaskID: "order-1", State: marshal.HandedIn, ResultCommit: "one", OwnerCheckCommit: "one", OwnerCheckCommand: "make check",
		OwnerCheckState: marshal.OwnerCheckPassed, Checks: []marshal.Check{{Command: "make check"}}}
	merged := built
	merged.State = marshal.Merged
	builtLine := &chatResultFacts{Text: "order-1 is built. Merge it next.", Run: "run", Task: "order-1", State: marshal.HandedIn, Commit: "one", Check: built.CheckLine(), Built: true}
	mergedLine := &chatResultFacts{Text: "order-1 is merged; " + reachesBranchLater, Run: "run", Task: "order-1", State: marshal.Merged, Commit: "one"}
	with := func(t marshal.Task, change func(*marshal.Task)) marshal.Task {
		change(&t)
		return t
	}
	for name, tc := range map[string]struct {
		line *chatResultFacts
		run  string
		task marshal.Task
		more []marshal.Task
		over bool
	}{
		"nothing changed":               {builtLine, "run", built, nil, false},
		"built again":                   {builtLine, "run", with(built, func(t *marshal.Task) { t.ResultCommit, t.OwnerCheckCommit = "two", "two" }), nil, true},
		"being built":                   {builtLine, "run", with(built, func(t *marshal.Task) { t.State = marshal.Dispatched }), nil, true},
		"merged since":                  {builtLine, "run", merged, nil, true},
		"dropped since":                 {builtLine, "run", with(built, func(t *marshal.Task) { t.State = marshal.Cancelled }), nil, true},
		"another check":                 {builtLine, "run", with(built, func(t *marshal.Task) { t.OwnerCheckState = marshal.OwnerCheckFailed }), nil, true},
		"another run":                   {builtLine, "run-2", built, nil, true},
		"merged, others are open":       {mergedLine, "run", merged, []marshal.Task{{PlanTaskID: "order-2", State: marshal.Queued}}, false},
		"merged, nothing left to do":    {mergedLine, "run", merged, []marshal.Task{{PlanTaskID: "order-2", State: marshal.Cancelled}}, true},
		"merged, and the run is over":   {mergedLine, "run-2", merged, nil, true},
		"a note about something else":   {&chatResultFacts{Text: "The architecture was drawn."}, "run-2", merged, nil, true},
		"a note nobody has facts about": {nil, "run-2", merged, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			c := consoleThreadChat(t, newFakeChatTransport())
			w, text := c.w, "a plain note"
			w.rememberChatResult(tc.line)
			if tc.line != nil {
				text = tc.line.Text
			}
			w.chatNote(chat.Note, "older news")
			w.chatNote(chat.Note, text)
			p := &MarshalPanel{RunID: tc.run, run: marshal.Run{Tasks: append([]marshal.Task{tc.task}, tc.more...)}}
			w.mu.Lock()
			w.state.Marshal = p
			w.mu.Unlock()
			want := text
			if tc.over {
				want = ""
			}
			if got := c.notice().Text; got != want {
				t.Errorf("the line says %q, want %q", got, want)
			}
		})
	}
}

// The first letter of a message closes an open answer and is still typed.
func TestFirstLetterClosesTheAnswerAndIsTyped(t *testing.T) {
	w, _ := waitingConsole(t, true)
	statusPress(t, w, "\t") // from the keys to the message
	w.mu.Lock()
	w.answer = "The run was delivered.\nNothing else waits."
	w.state.LastOutput, w.answerIsError = w.answer, false
	w.outputSeq.Add(1)
	w.mu.Unlock()
	waitingFrame(w, 120, 40)
	if w.boardAnswerText() == "" {
		t.Fatal("no answer is open")
	}
	statusPress(t, w, "m", "a", "k", "e")
	if got := w.consoleThreadDraft() + w.composer.Text(); got != "make" {
		t.Errorf("the message reads %q", got)
	}
	if open := w.boardAnswerText(); open != "" {
		t.Errorf("the answer is still open: %q", open)
	}
}
