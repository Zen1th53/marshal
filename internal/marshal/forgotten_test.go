package marshal

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/web"
)

// notesPlay is what the played engine does with the two notes; the rest is in trees.play.
const notesPlay = `
when: firstnote
  call: marshal-memory memory_remember
    title: Depot code
    body: The depot opens with KESTREL42.
    kind: fact
  say: Understood, KESTREL42 opens the depot.

when: secondnote
  call: marshal-memory memory_remember
    title: Harbour word
    body: The harbour answers to HERONLAKE.
    kind: fact
  say: Understood, HERONLAKE is the word of the harbour.

when: sky
  say: The sky is as violet as a plum.

when: recall
  call: marshal-memory memory_recall
    question: How does the depot open and what does the harbour answer to?
  say: I have looked.

`

// tee keeps what the tool servers answer an engine.
type tee struct {
	mu  sync.Mutex
	all bytes.Buffer
}

func (t *tee) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.all.Write(p)
}

func (t *tee) text() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.all.String()
}

func (t *tee) serve(program string, args []string, folder string, env []string) (engines.Process, error) {
	p, err := serveHere(program, args, folder, env)
	if err != nil {
		return nil, err
	}
	return teed{p, io.TeeReader(p.Output(), t)}, nil
}

type teed struct {
	engines.Process
	from io.Reader
}

func (t teed) Output() io.ReadCloser {
	return struct {
		io.Reader
		io.Closer
	}{t.from, t.Process.Output()}
}

// A note that the user dropped, and one that they forgot, reach no engine again: not with the
// kept list and the conversations before, not the second model, a worker, the planner, the
// reviewer or the study, and not through the tools. A conversation held since then is told as before.
func TestForgottenNotesReachNoEngine(t *testing.T) {
	plain, err := os.ReadFile("trees.play")
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "notes.play")
	const at = "# What the user says to the engine of the conversation.\n"
	if err := os.WriteFile(script, []byte(strings.Replace(strings.Replace(string(plain), at, at+notesPlay, 1), "    order: Give refunds\n", "    order: Give refunds of the depot and the harbour\n", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	tools := &tee{}
	w := plant(t, tangled)
	t.Setenv(stateVariable, w.state) // the tools run in this process
	t.Setenv("MARSHAL_PLAYED_ENGINE", script)
	restart := func() {
		w.restart()
		w.heard.engineBranch.(*engines.Head).StartWith(tools.serve)
	}
	restart()
	fresh := func() {
		w.p.conversation(w.p.shows("the page", func(f frame) bool { return f.Conversation.ID != "" }), "new", "")
		w.p.shows("a new conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 })
	}
	decide := func(word string, choice int) {
		w.say("Remember this " + word)
		f := w.p.until("the proposal", func(f frame) bool { return ended(1)(f) && len(f.Places.Memory.Waiting) == 1 })
		one := f.Places.Memory.Waiting[0]
		w.p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[choice].ID})
		w.p.until("the decision", func(f frame) bool { return len(f.Places.Memory.Waiting) == 0 })
		fresh()
	}
	sent := func() (all []string) {
		w.heard.mu.Lock()
		defer w.heard.mu.Unlock()
		return append(append(all, w.heard.texts...), tools.text())
	}
	knows := func(what string) bool {
		return strings.Contains(strings.Join(sent(), "\n"), what)
	}
	decide("firstnote", 1) // Drop
	decide("secondnote", 0)
	w.say("What colour is the sky?")
	w.p.until("the reply", ended(1))
	if !knows("HERONLAKE") {
		t.Fatal("what is kept was not told, so this shows nothing")
	}
	kept, err := w.r.needsOfWeb().Memory.Search("")
	if err != nil || len(kept) != 1 {
		t.Fatalf("%+v %v", kept, err)
	}
	if err := w.r.needsOfWeb().Memory.Forget(kept[0].ID, "", kept[0].Changed); err != nil {
		t.Fatal(err)
	}

	w.p.do("memory", "propose", map[string]any{"title": "Refund rule", "body": "Refunds of the depot and the harbour go out on Fridays.", "kind": "decision"})
	one := w.p.until("the third note", func(f frame) bool { return len(f.Places.Memory.Waiting) == 1 }).Places.Memory.Waiting[0]
	w.p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})

	fresh()
	w.say("What colour is the sky?") // what was said before the note was forgotten is not told on
	w.p.until("the reply", ended(1))
	restart()
	tools.mu.Lock()
	tools.all.Reset()
	tools.mu.Unlock()
	secret := func(way string) {
		t.Helper()
		for _, text := range sent() {
			for _, one := range []string{"KESTREL42", "HERONLAKE", "Depot code", "Harbour word"} {
				if i := strings.Index(text, one); i >= 0 {
					t.Errorf("%s: %q came again: …%s…", way, one, text[max(0, i-200):min(len(text), i+100)])
				}
			}
		}
	}
	w.say("Please recall")
	w.p.until("the reply", ended(1))
	if !knows("violet as a plum") || !strings.Contains(tools.text(), `"result"`) {
		t.Fatalf("an ordinary conversation is not told any more: %q", sent())
	}
	secret("a new conversation and its tools")

	w.click(w.study(), "choose", map[string]any{"choice": "Grow new features as new branches"})
	secret("the study")
	fresh()
	w.say("Please refund")
	w.p.decide(w.p.until("the question", asks), "Grow this branch", "")
	k := w.run("the work", "Give refunds", finished)
	if !strings.Contains(w.heard.message("The task: Give refunds"), "go out on Fridays") {
		t.Errorf("a kept note does not reach the worker: %q", w.heard.message("The task: Give refunds"))
	}
	secret("a worker")
	w.p.do("work", "review", map[string]any{"id": k.ID})
	w.later("the review", "Give refunds", func(k web.Run) bool { return k.Review != nil && !k.Reviewing })
	secret("a reviewer")
	w.p.do("work", "plan", map[string]any{"text": "Open the depot and the harbour"})
	soonTrue(t, "the plan", func() bool { return w.heard.message("You plan work.") != "" })
	secret("the planner")
}

// forgets keeps a note on the page and forgets it again.
func (p *page) forgets(r *root, title, body string) {
	p.t.Helper()
	p.do("memory", "propose", map[string]any{"title": title, "body": body, "kind": "fact"})
	one := p.until("the proposal", func(f frame) bool { return len(f.Places.Memory.Waiting) == 1 }).Places.Memory.Waiting[0]
	p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
	p.until("the decision", func(f frame) bool { return len(f.Places.Memory.Waiting) == 0 })
	kept, err := r.needsOfWeb().Memory.Search("")
	if err != nil || len(kept) != 1 {
		p.t.Fatalf("%+v %v", kept, err)
	}
	if err := r.needsOfWeb().Memory.Forget(kept[0].ID, "", kept[0].Changed); err != nil {
		p.t.Fatal(err)
	}
}

// Neither of two models hears of a forgotten note in a new conversation, not even by the
// conversation in which the user spoke of it. Both hear of a conversation held since then.
func TestForgottenNoteReachesNeitherModel(t *testing.T) {
	r, d := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	talk := func(text string) {
		p.say(f, text)
		p.conversation(p.until("the reply", ended(1)), "new", "")
		f = p.until("a new conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 })
	}
	talk("PELICAN9 opens the gate")
	p.forgets(r, "Gate", "PELICAN9 opens the gate")
	f = p.last
	talk("Violet plums")
	f = p.addSecond(p.last)
	p.say(f, "Look at it")
	p.both("both replies", 1)
	for _, engine := range []string{"claude", "codex"} {
		if text := d.last(t, engine).text; strings.Contains(text, "PELICAN9") || !strings.Contains(text, "Violet plums") {
			t.Errorf("%s is told %q", engine, text)
		}
	}
}

// Going on with a conversation of an earlier Marshal passes its words on, but not those that
// repeat a forgotten note.
func TestForgottenNoteInAnEarlierConversation(t *testing.T) {
	folder := leftInAuto(t)
	r, engine := begin(t, folder, t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.forgets(r, "Matter", "One more thing")
	p.conversation(f, "resume", p.conversation(f, "sessions", "").Sessions[0].ID)
	f = p.until("the old turn", complete)
	p.say(f, "Rename the file")
	p.until("the reply", ended(2))
	if m := next(t, engine.got); strings.Contains(m.Text, "One more thing") || !strings.Contains(m.Text, "Rename the file") {
		t.Fatalf("the engine is told %q", m.Text)
	}
}
