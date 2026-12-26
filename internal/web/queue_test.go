package web_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// waits is the text of what waits, one after another.
func (p *page) waits() string {
	p.t.Helper()
	var all []string
	queue, _ := at(p.json("GET", "/api/board", nil), "conversation.queue").([]any)
	for _, m := range queue {
		text := at(m, "text").(string)
		if at(m, "held") == true {
			text = "(" + text + ")"
		}
		all = append(all, text)
	}
	return strings.Join(all, " | ")
}

func (p *page) waitFor(what string, ok func() bool) {
	p.t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			p.t.Fatalf("this never came: %s; waiting: %s", what, p.waits())
		}
	}
}

func (o *outside) texts() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	var all []string
	for _, m := range o.got {
		all = append(all, m.Text)
	}
	return strings.Join(all, " | ")
}

// rests waits until the last reply is over: its stream has ended, not only its words.
// Until then a message goes to those that wait.
func (p *page) rests() {
	p.t.Helper()
	p.shows("answering", false)
}

func (p *page) tell(more map[string]any) reply {
	p.t.Helper()
	more["conversation"] = at(p.json("GET", "/api/board", nil), "conversation.id")
	path := "/api/conversation"
	if more["action"] == "send" || more["action"] == "files" || more["action"] == "stop" {
		path += "/provider"
	}
	return p.talk(path, more)
}

// What an engine tells of itself counts also when the message went out before the
// engines were known.
func TestSentBeforeTheEnginesAreKnown(t *testing.T) {
	t.Parallel()
	needs := modesOutside(newOutside())
	engines, known := needs.Conversation.Engines, make(chan struct{})
	needs.Conversation.Engines = func(ctx context.Context) ([]web.Engine, error) {
		select {
		case <-known:
		case <-ctx.Done():
		}
		return engines(ctx)
	}
	needs.Conversation.Send = func(context.Context, web.Message) <-chan web.Event {
		out := make(chan web.Event, 3)
		out <- web.Event{Kind: web.CommandsTold, Conversation: "kept-1", Commands: []web.Command{{Name: "review"}}}
		out <- web.Event{Kind: web.ModeChanged, Mode: "plan"}
		out <- web.Event{Kind: web.Failed, Text: "It broke."}
		close(out)
		return out
	}
	_, p := openWith(t, needs)
	p.tell(map[string]any{"action": "send", "text": "hello"})
	p.shows("thread.turns.0.state", "failed")
	close(known)
	p.shows("conversation.facts.provider", "claude")
	board := p.json("GET", "/api/board", nil)
	if at(board, "conversation.facts.commands.0.name") != "review" || at(board, "conversation.facts.mode.current") != "plan" {
		t.Errorf("it is forgotten: %v", at(board, "conversation"))
	}
}

// The same counts for the next message, also when a model of that engine was picked for it.
func TestTheNextMessageKeepsWhatWasToldEarly(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"as it was", "with a pick", "named by what is kept"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			needs := modesOutside(newOutside())
			engines, known, sent := needs.Conversation.Engines, make(chan struct{}), make(chan web.Message, 2)
			needs.Conversation.Engines = func(ctx context.Context) ([]web.Engine, error) {
				select {
				case <-known:
				case <-ctx.Done():
				}
				return engines(ctx)
			}
			needs.Conversation.Send = func(_ context.Context, m web.Message) <-chan web.Event {
				sent <- m
				out := make(chan web.Event, 3)
				if m.Text == "one" {
					out <- web.Event{Kind: web.CommandsTold, Conversation: "kept-1", Commands: []web.Command{{Name: "review"}}}
					out <- web.Event{Kind: web.ModeChanged, Mode: "plan"}
				}
				out <- web.Event{Kind: web.Finished}
				close(out)
				return out
			}
			if name == "named by what is kept" {
				needs.Conversation.Two = &web.Two{Kept: func(string) (web.Voice, *web.Voice, bool) {
					return web.Voice{Engine: "claude", Model: "opus"}, nil, true
				}}
			}
			_, p := openWith(t, needs)
			p.tell(map[string]any{"action": "send", "text": "one"})
			p.shows("thread.turns.0.state", "complete")
			<-sent
			if name == "named by what is kept" {
				p.shows("conversation.facts.provider", "claude")
			}
			close(known)
			p.shows("conversation.facts.provider", "claude")
			p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
			if name == "with a pick" {
				p.says(p.press(fields{"action": "model", "provider": "claude", "value": "opus"}), "done")
			}
			p.rests()
			p.tell(map[string]any{"action": "send", "text": "two"})
			if m := <-sent; m.Mode != "plan" || m.Engine != "claude" {
				t.Errorf("the next message goes to %s in the mode %q", m.Engine, m.Mode)
			}
			p.shows("thread.turns.1.state", "complete")
			board := p.json("GET", "/api/board", nil)
			if at(board, "conversation.facts.commands.0.name") != "review" || at(board, "conversation.facts.mode.current") != "plan" {
				t.Errorf("it is forgotten: %v", at(board, "conversation.facts"))
			}
		})
	}
}

func TestWordsWithAnAnswer(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	needs.Conversation.AnswerWith = func(_, _, choice, words string) error { o.answered <- choice + ", " + words; return nil }
	needs.Conversation.Files = func(_ context.Context, text string) ([]string, bool, error) {
		if text == "broken" {
			return nil, false, errors.New("The project could not be read.")
		}
		return []string{"cmd/" + text + ".go"}, true, nil
	}
	_, p := openWith(t, needs)
	p.tell(map[string]any{"action": "send", "text": "hello"})
	f := p.until("a question", func(f frame) bool { return f.Decision != nil })
	p.act(f, "choice:card.choose/ask:1", map[string]any{"action": "decide", "choice": "card.choose", "value": "ask:1", "text": "use the copy"})
	p.waitFor("the end", func() bool {
		return at(p.json("GET", "/api/board", nil), "thread.turns.0.state") == "complete"
	})
	board := p.json("GET", "/api/board", nil)
	p.shows("thread.turns.0.blocks.2.text", "Change it? · No: use the copy")
	p.shows("requests.0.what", "Change it?")
	p.shows("steps.items.0.text", "Read notes.txt")
	if at(board, "requests.0.answer") == "pending" {
		t.Error("the answer is not in the record")
	}
	path := "/api/conversation/provider"
	page := at(p.json("GET", "/api/board", nil), "conversation.id")
	found := p.json("POST", path, map[string]any{"conversation": page, "action": "files", "text": "main"})
	if at(found, "files.0") != "cmd/main.go" || at(found, "more") != true {
		t.Errorf("files: %v", found)
	}
	p.says(p.json("POST", path, map[string]any{"conversation": page, "action": "files", "text": "broken"}), "refused", "could not be read")
}

func TestOutputOfACommand(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	needs.Conversation.Send = func(ctx context.Context, m web.Message) <-chan web.Event {
		out := make(chan web.Event, 4)
		out <- web.Event{Kind: web.CommandsTold, Conversation: "kept-1", Commands: []web.Command{{Name: "review", About: "Reads the changes", Hint: "what to look at"}}}
		out <- web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: "a", Title: "Run go test", State: web.ActivityStarted, Output: "one"}}
		out <- web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: "a", State: web.ActivityFailed, Output: strings.Repeat("line\n", 20000) + "FAIL"}}
		out <- web.Event{Kind: web.Finished}
		close(out)
		return out
	}
	_, p := openWith(t, needs)
	p.tell(map[string]any{"action": "send", "text": "hello"})
	p.waitFor("the end", func() bool { return at(p.json("GET", "/api/board", nil), "thread.turns.0.state") == "complete" })
	f := p.shows("thread.turns.0.blocks.0.hasOutput", true)
	p.shows("conversation.facts.commands.0.name", "review")
	got := p.json("GET", "/api/conversation/output?conversation="+at(f, "conversation.id").(string)+"&block="+at(f, "thread.turns.0.blocks.0.id").(string), nil)
	text := at(got, "text").(string)
	if !strings.HasSuffix(text, "FAIL") || !strings.HasPrefix(text, "line\n") || at(got, "cut") != true || len(text) > 64<<10 {
		t.Errorf("the output is %d long, cut %v", len(text), at(got, "cut"))
	}
}

// TestMessageBoxLists presses the buttons beside the message box.
func TestMessageBoxLists(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.script("console-box.js")
	b.run(`
	  const input = document.createElement("textarea");
	  document.body.append(input);
	  const told = [];
	  const box = createConsoleBox(input, {
	    find: async text => ({files: ["docs/my notes.md", "go.mod"].filter(p => p.includes(text)), more: false}),
	    commands: () => [{name: "review", description: "Reads the changes", hint: "what to look at"}, {name: "compact", description: "Makes room"}],
	    who: () => "Claude", say: t => told.push(t), open: () => true, canFind: () => true});
	  document.body.append(box.element, ...box.buttons);
	  box.update();
	  input.value = "look at";
	  input.selectionStart = input.selectionEnd = 7;
	  press(document.body, "Name a file");
	  timers()`)
	b.says("box.element.textContent", "docs/my notes.md", "go.mod")
	b.run(`press(box.element, "docs/my notes.md")`)
	b.says("input.value", `look at @"docs/my notes.md" `)
	b.run(`press(document.body, "Claude functions")`)
	b.says("box.element.textContent", "review", "Makes room")
	b.run(`press(box.element, "reviewReads the changes")`)
	b.says("input.value", `/review look at @"docs/my notes.md"`)
	b.says("told.join()", "what to look at")
	b.run(`press(document.body, "Claude functions"); press(box.element, "compactMakes room")`)
	if got := b.says("input.value", "/compact look at"); strings.Contains(got, "review") {
		t.Errorf("two functions stand in one message: %s", got)
	}
	b.run(`input.value = "see @go"; input.selectionStart = input.selectionEnd = 7; input.dispatchEvent(new Event("input")); timers()`)
	b.says("box.element.textContent", "go.mod")
	b.run(`box.key({key: "Enter", preventDefault() {}})`)
	b.says("input.value", "see @go.mod ")
	b.calm()
}

func TestTheListThatEveryWindowSees(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	var mu sync.Mutex
	var all []web.Queued
	var did []string
	note := func(words ...string) error {
		mu.Lock()
		defer mu.Unlock()
		did = append(did, strings.Join(words, " "))
		return nil
	}
	needs.Conversation.Follow = func(context.Context, string) (<-chan web.Event, bool) { return nil, false }
	needs.Conversation.Queue = &web.Queue{
		Add: func(m web.Message) error {
			mu.Lock()
			defer mu.Unlock()
			all = append(all, web.Queued{ID: "m" + m.Text, Text: m.Text})
			return nil
		},
		List:    func(string) ([]web.Queued, error) { mu.Lock(); defer mu.Unlock(); return slices.Clone(all), nil },
		Edit:    func(c, id, original, text string) error { return note("edit", c, id, original, text) },
		Move:    func(c, id, before string) error { return note("move", c, id, before) },
		Remove:  func(c, id string) error { return note("remove", c, id) },
		GoOn:    func(c string) error { return note("go on", c) },
		SendNow: func(c, id string) error { return note("now", c, id) },
	}
	_, p := openWith(t, needs)
	p.tell(map[string]any{"action": "send", "text": "wait"})
	p.shows("thread.turns.0.thinking", true) // from its first word on the conversation has its number
	p.tell(map[string]any{"action": "send", "text": "a"})
	p.tell(map[string]any{"action": "send", "text": "b"})
	p.waitFor("both messages", func() bool { return p.waits() == "a | b" })
	f := p.json("GET", "/api/board", nil)
	ra, rb := at(f, "conversation.queue.0.revision"), at(f, "conversation.queue.1.revision")
	page := at(f, "conversation.id")
	p.says(p.json("POST", "/api/conversation", map[string]any{"conversation": page, "action": "remove", "message": "ma", "revision": rb}), "refused", "changed")
	p.says(p.json("POST", "/api/conversation", map[string]any{"conversation": page, "action": "edit", "message": "ma", "revision": ra, "text": " "}), "refused", "Write a message first")
	p.tell(map[string]any{"action": "move", "message": "ma", "revision": ra, "next": "mb"})
	p.tell(map[string]any{"action": "edit", "message": "ma", "revision": ra, "text": "c"})
	p.tell(map[string]any{"action": "send-now", "message": "mb", "revision": rb})
	p.tell(map[string]any{"action": "continue"})
	p.tell(map[string]any{"action": "remove", "message": "ma", "revision": ra})
	mu.Lock()
	if got := strings.Join(did, "; "); got != "move kept-1 mb ma; edit kept-1 ma a c; now kept-1 mb; go on kept-1; remove kept-1 ma" {
		t.Errorf("did: %s", got)
	}
	mu.Unlock()
	if o.texts() != "wait" {
		t.Errorf("this window sent a message of the shared list itself: %s", o.texts())
	}
	o.stopped <- ""
}

func TestAReplyThatWasCutOff(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	var mu sync.Mutex
	cut, again := true, ""
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		mu.Lock()
		defer mu.Unlock()
		return []web.Turn{{ID: "t1", Text: "Build it", Engine: "claude", State: web.TurnStopped, CutOff: cut}}, nil
	}
	needs.Conversation.SendAgain = func(c, turn string) error { mu.Lock(); defer mu.Unlock(); cut, again = false, c+" "+turn; return nil }
	needs.Conversation.Leave = func(string, string) error { return nil }
	_, p := openWith(t, needs)
	p.tell(map[string]any{"action": "resume", "target": "kept-1"})
	p.shows("conversation.queue.0.state", "uncertain")
	p.tell(map[string]any{"action": "send-again", "message": "t1"})
	mu.Lock()
	if again != "kept-1 t1" {
		t.Errorf("sent again: %q", again)
	}
	mu.Unlock()
	if p.waits() != "" {
		t.Errorf("the question is still there: %s", p.waits())
	}
}
