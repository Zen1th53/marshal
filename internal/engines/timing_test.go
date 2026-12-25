package engines

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/adapters"
	"github.com/Zen1th53/marshal/internal/engines/session"
)

// tooLate is what a user begins to notice. In a bubble of synctest only a wait takes time,
// so there every delay is one that this branch has put in.
const tooLate = 250 * time.Millisecond

// at is an event with the time at which it came out.
type at struct {
	Event
	came time.Time
}

func timed(h *Head, s Session, m Message) (all []at) {
	for e := range h.Send(context.Background(), s, m) {
		all = append(all, at{e, time.Now()})
	}
	return all
}

// Every piece comes out by itself and at once, whatever stands before and behind it.
func TestEveryPieceComesAtOnce(t *testing.T) {
	gaps := []time.Duration{0, 0, 5, 40, 150, 260, 700, 1, 1, 3000, 90, 0, 400, 20, 1500, 0}
	try := func(t *testing.T, engine string, faster time.Duration) {
		var mu sync.Mutex
		sent := map[string]time.Time{}
		h, _ := headWith(t, engine, func(f *fake, _ <-chan struct{}) object {
			say := func(kind, id, text string) {
				mu.Lock()
				sent[text] = time.Now()
				mu.Unlock()
				f.text(kind, id, text)
			}
			for i, gap := range gaps {
				time.Sleep(gap * time.Millisecond / faster)
				say("agent_thought_chunk", "t1", fmt.Sprintf("thought%02d", i))
			}
			for i, gap := range gaps {
				time.Sleep(gap * time.Millisecond / faster)
				say("agent_message_chunk", "m1", fmt.Sprintf("word%02d ", i))
				if i == 7 {
					f.update("tool_call", object{"toolCallId": "c1", "kind": "execute", "title": "Run", "rawInput": object{"command": "ls"}})
					f.update("tool_call_update", object{"toolCallId": "c1", "status": "completed"})
				}
			}
			return object{"stopReason": "end_turn"}
		})
		s := start(t, h, engine)
		pieces := 0
		for _, e := range timed(h, s, Message{Text: "Go."}) {
			text := strings.TrimPrefix(e.Text+e.Thinking.Text, "\n\n")
			if text == "" {
				continue
			}
			pieces++
			mu.Lock()
			from, ok := sent[text]
			mu.Unlock()
			if !ok {
				t.Errorf("%s: %q was not sent so", engine, text)
			} else if late := e.came.Sub(from); late > tooLate {
				t.Errorf("%s: %q was %v late", engine, text, late)
			}
		}
		if pieces != 2*len(gaps) {
			t.Errorf("%s: %d pieces became %d", engine, 2*len(gaps), pieces)
		}
	}
	for _, engine := range []string{"claude", "codex", "antigravity"} {
		synctest.Test(t, func(t *testing.T) { try(t, engine, 1) })
	}
	try(t, "codex", 10) // by the clock on the wall
}

// While the engine is silent the user is told what is waited for, from the first moment.
func TestNeverNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
			time.Sleep(4 * time.Second)
			f.text("agent_thought_chunk", "t1", "Hm.")
			time.Sleep(3 * time.Second)
			f.update("tool_call", object{"toolCallId": "c1", "kind": "execute", "title": "Run", "rawInput": object{"command": "ls"}})
			time.Sleep(3 * time.Second)
			f.update("tool_call_update", object{"toolCallId": "c1", "status": "completed"})
			time.Sleep(3 * time.Second)
			f.text("agent_message_chunk", "m1", "One ")
			time.Sleep(500 * time.Millisecond)
			f.text("agent_message_chunk", "m1", "two.")
			time.Sleep(3 * time.Second)
			return object{"stopReason": "end_turn"}
		})
		s := start(t, h, "codex")
		began := time.Now()
		var got []string
		for _, e := range timed(h, s, Message{Text: "Go.", Waits: true}) {
			got = append(got, fmt.Sprintf("%v %s %s%s%s", e.came.Sub(began), e.Kind, e.Waits, e.Text, e.Activity.State))
		}
		same(t, got, "0s waits Waiting for the first word of Codex…", "4s thinking ", "7s thinking ", "7s activity started",
			"10s activity done", "10s waits Waiting for Codex to go on…", "13s text One ", "13.5s text two.",
			"14.5s waits Waiting for Codex to go on…", "16.5s finished ")
		for _, e := range timed(h, s, Message{Text: "Go."}) {
			if e.Kind == KindWaits {
				t.Error("it was told without being asked for")
			}
		}
	})
	synctest.Test(t, func(t *testing.T) { // a list is no word, and the silence goes on after it
		h, _ := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
			f.update("plan", object{"entries": []object{{"content": "Look", "status": "in_progress"}}})
			time.Sleep(3 * time.Second)
			return object{"stopReason": "end_turn"}
		})
		s := start(t, h, "codex")
		var got []string
		for _, e := range timed(h, s, Message{Text: "Go.", Steps: true, Waits: true}) {
			got = append(got, string(e.Kind)+" "+e.Waits)
		}
		same(t, got, "waits Waiting for the first word of Codex…", "todo ", "waits Waiting for the first word of Codex…", "finished ")
	})
	synctest.Test(t, func(t *testing.T) { // the end at a limit waits for the figures
		h, f := headWith(t, "codex", nil)
		f.refuse = map[string]object{"session/prompt": {"code": -32003, "message": "The limit is reached"}}
		s := start(t, h, "codex")
		var got []string
		for _, e := range timed(h, s, Message{Text: "Go.", Waits: true}) {
			got = append(got, string(e.Kind)+" "+e.Waits)
		}
		same(t, got, "waits Waiting for the first word of Codex…", "waits A limit is reached. Reading how much is left…", "failed ")
	})
}

// A click is followed by a word too: after an answer, and after a stop that the engine is
// slow to follow.
func TestAfterAClick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := headWith(t, "claude", func(f *fake, stop <-chan struct{}) object {
			f.ask("elicitation/create", object{"mode": "form", "message": "Sure?", "requestedSchema": object{"properties": object{"sure": object{"type": "boolean"}}}})
			<-stop
			time.Sleep(3 * time.Second)
			return object{"stopReason": "cancelled"}
		})
		s := start(t, h, "claude")
		began := time.Now()
		var got []string
		for e := range h.Send(context.Background(), s, Message{Text: "Go.", Waits: true}) {
			got = append(got, fmt.Sprintf("%v %s %s", time.Since(began), e.Kind, e.Waits))
			switch {
			case e.Kind == KindQuestion:
				time.Sleep(2 * time.Second)
				h.Answer(s, e.Question.ID, e.Question.Choices[0].ID)
			case strings.Contains(e.Waits, "go on"):
				time.Sleep(2 * time.Second)
				h.Cancel(s)
			}
		}
		same(t, got, "0s waits Waiting for the first word of Claude Code…", "0s question ", "2s waits Waiting for Claude Code to go on…",
			"4s waits Stopping Claude Code…", "7s failed ")
	})
}

// A step is shown at once, also when the engine has not said yet what it does. Its title
// gets better when that is known. Its time counts from when it was known what it does.
func TestStepComesAtOnce(t *testing.T) {
	here, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		h, _ := headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
			f.update("tool_call", object{"toolCallId": "c1", "name": "Read", "kind": "read", "title": "Read", "status": "pending"})
			time.Sleep(time.Second)
			f.update("tool_call_update", object{"toolCallId": "c1", "rawInput": object{"file_path": "/a"}})
			time.Sleep(time.Second)
			f.update("tool_call_update", object{"toolCallId": "c1", "status": "completed"})
			f.update("tool_call", object{"toolCallId": "c2", "name": "mcp__marshal_notes__remember", "kind": "other", "status": "pending", "rawInput": object{"kind": "fact"}})
			time.Sleep(time.Second)
			f.update("tool_call_update", object{"toolCallId": "c2", "rawInput": object{"kind": "fact", "title": "Schedule"}})
			time.Sleep(time.Second)
			f.update("tool_call_update", object{"toolCallId": "c2", "status": "completed"})
			return object{"stopReason": "end_turn"}
		})
		s, failed := h.OpenTelling(context.Background(), Order{Engine: "claude", Folder: t.TempDir(), ToolTitle: ourTitles,
			Tools: []ToolServer{{Name: "marshal notes", Command: here}}}, nil)

		if failed != nil {
			t.Fatal(failed.Text)
		}
		began, due := time.Now(), []time.Duration{0, 1, 2, 2, 3, 4}
		var got []string
		for _, e := range timed(h, s, Message{Text: "Go."}) {
			if e.Kind != KindActivity {
				continue
			}
			got = append(got, fmt.Sprintf("%s %s %v", e.Activity.State, e.Activity.Title, e.Activity.Took))
			if late := e.came.Sub(began) - due[len(got)-1]*time.Second; late > tooLate {
				t.Errorf("%q was %v late", got[len(got)-1], late)
			}
		}
		same(t, got, "started Read 0s", "started Read /a 0s", "done Read /a 1s", "started Remember 0s", "started Remember: Schedule 0s", "done Remember: Schedule 2s")
	})
}

// The words after a plan do not wait for the end of the reply, only for that of their
// sentence.
func TestWordsAfterAPlanComeAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := headWith(t, "antigravity", func(f *fake, _ <-chan struct{}) object {
			writes(f, "c1", filepath.Join(ownFolder(), "implementation_plan.md"), "write_file", object{"Content": agyPlan, "ArtifactMetadata": feedback(true)})
			for _, piece := range []string{"It has ", "one step. ", "It is small.\n\n", "Reply to approve. ", "- It is", " safe\n", "Bye"} {
				f.text("agent_message_chunk", "m1", piece)
				time.Sleep(time.Second)
			}
			return object{"stopReason": "end_turn"}
		})
		s := start(t, h, "antigravity")
		began := time.Now()
		var got []string
		for e := range h.Send(context.Background(), s, Message{Text: "Go."}) {
			switch e.Kind {
			case KindText:
				got = append(got, fmt.Sprintf("%v %q", time.Since(began), e.Text))
			case KindQuestion:
				h.Answer(s, e.Question.ID, e.Question.Choices[1].ID)
			}
		}
		same(t, got, `1s "It has one step."`, `2s " It is small."`, `5s "\n\n- It is safe"`, `7s "\nBye"`)
	})
}

// That the engine starts is said at once, and what is installed first does not wait for it.
func TestStartIsTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := headWith(t, "codex", nil)
		prepare := h.reach.prepare
		install := false
		h.reach.prepare = func(ctx context.Context, engine, without string, say func(string)) (*adapters.Launch, error) {
			if install {
				say("Installing")
				time.Sleep(5 * time.Second)
				say("Installing, 5 seconds so far.")
				time.Sleep(time.Second)
				say("Starting Codex…")
			}
			return prepare(ctx, engine, without, say)
		}
		h.reach.start = func(program string, args []string, folder string, env []string) (session.Process, error) {
			time.Sleep(3 * time.Second)
			f := newFake("codex", nil)
			go f.serve()
			return f, nil
		}
		open := func(tell bool) (said []string) {
			began := time.Now()
			_, failed := h.OpenTelling(t.Context(), Order{Engine: "codex", Folder: t.TempDir(), TellStart: tell}, func(line string) {
				said = append(said, time.Since(began).String()+" "+line)
			})
			if failed != nil {
				t.Error(failed.Text)
			}
			return said
		}
		same(t, open(true), "0s Starting Codex…")
		if said := open(false); len(said) != 0 {
			t.Errorf("without being asked for: %q", said)
		}
		install = true
		same(t, open(true), "0s Starting Codex…", "0s Installing", "5s Installing, 5 seconds so far.", "6s Starting Codex…")
	})
}

// What an open session is set to is known, also where nobody chose it.
func TestChosen(t *testing.T) {
	h, _ := headWith(t, "claude", nil)
	s, failed := h.OpenTelling(context.Background(), Order{Engine: "claude", Folder: t.TempDir(), Model: "opus"}, nil)
	if failed != nil {
		t.Fatal(failed.Text)
	}
	if model, effort := h.Chosen(s); !slices.Equal([]string{model, effort}, []string{"opus", "medium"}) {
		t.Errorf("%q, %q", model, effort)
	}
	h, _ = headWith(t, "codex", nil)
	s = start(t, h, "codex")
	if model, effort := h.Chosen(s); model != "opus" || effort != "medium" {
		t.Errorf("by itself: %q, %q", model, effort)
	}
	h.Close(s)
	if model, effort := h.Chosen(s); model+effort != "" {
		t.Errorf("closed: %q, %q", model, effort)
	}
}
