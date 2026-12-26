package marshal

import (
	"net/url"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/memory"
)

// What the user keeps is told to the lead's open session with the next message, and only
// once; one that goes on after a restart is told it too. The played engine says so when a
// message begins with the news.
func TestKeptIsKnownInTheOpenConversation(t *testing.T) {
	script := walk(t, "# What Marshal itself writes to an engine.\n", `remembers

when it begins: The memory of this project was changed since you last heard of it
  say: I have heard the news.

when it begins: This is how the memory of this project stands now
  say: I have heard it all.
`)
	folder, state := t.TempDir(), t.TempDir()
	begins := func() (*root, *page, frame) {
		alone(t)
		t.Setenv("MARSHAL_PLAYED_ENGINE", script)
		e := engines.New()
		e.StartWith(serveHere)
		r := beginWith(t, e, folder, state)
		p := visit(t, r)
		return r, p, p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
	}
	heard := func(p *page, f frame, turns int, want string) frame {
		t.Helper()
		p.say(f, "Hello again")
		f = p.until("the reply", ended(turns))
		all := ""
		for _, b := range f.Thread.Turns[turns-1].Blocks {
			all += b.Text
		}
		if want == "" && strings.Contains(all, "I have heard") || !strings.Contains(all, want) {
			t.Errorf("reply %d is %q instead of %q", turns, all, want)
		}
		return f
	}
	t.Setenv(stateVariable, state) // the tools run in this process
	r, p, f := begins()
	p.say(f, "remember")
	f = p.until("the proposal", func(f frame) bool { return ended(1)(f) && len(f.Places.Memory.Waiting) == 1 })
	f = heard(p, f, 2, "") // what still waits is no news
	one := f.Places.Memory.Waiting[0]
	p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
	f = heard(p, f, 3, "I have heard the news.")
	heard(p, f, 4, "")
	r.close()

	r, p, f = begins()
	defer r.close()
	p.conversation(f, "resume", p.conversation(f, "sessions", "").Sessions[0].ID)
	f = p.until("the conversation", func(f frame) bool { return len(f.Thread.Turns) == 4 })
	f = heard(p, f, 5, "I have heard it all.")
	heard(p, f, 6, "")
}

// Both models of a conversation are told, in front of the user's words; and nothing is told
// while Settings say that nothing is remembered.
func TestKeptIsKnownToBothModels(t *testing.T) {
	r, d := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	f = p.addSecond(f)
	turns := 0
	both := func(told bool, title string) {
		t.Helper()
		turns++
		p.say(f, "Look at it")
		f, _ = p.both("both replies", turns)
		for _, engine := range []string{"claude", "codex"} {
			text := d.last(t, engine).text
			if strings.Contains(text, "Kept now, because the user confirmed it") != told || strings.Contains(text, title) != told || !strings.HasSuffix(text, "Look at it") {
				t.Errorf("message %d to %s: %q", turns, engine, text)
			}
		}
	}
	keep := func(title string) {
		t.Helper()
		p.do("memory", "propose", map[string]any{"title": title, "body": "Everywhere.", "kind": "preference"})
		one := p.until("the proposal", func(f frame) bool { return len(f.Places.Memory.Waiting) == 1 }).Places.Memory.Waiting[0]
		p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
		p.until("the decision", func(f frame) bool { return len(f.Places.Memory.Waiting) == 0 })
	}
	both(false, "Use tabs")
	keep("Use tabs")
	both(true, "Use tabs")
	both(false, "Use tabs")
	p.do("settings", "set", map[string]any{"id": "memory", "option": "off"})
	keep("Short lines")
	both(false, "Short lines")
	p.do("settings", "set", map[string]any{"id": "memory", "option": "on"})
	both(true, "Short lines")
	// A new conversation is told once what is kept, with its introduction.
	p.conversation(f, "new", "")
	f = p.until("a new conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 })
	p.say(f, "Look at it")
	p.both("the first reply", 1)
	if text := d.last(t, "claude").text; strings.Count(text, "Use tabs") != 1 || strings.Contains(text, "This is how the memory of this project stands now") {
		t.Errorf("not told once: %q", text)
	}
}

// A memory that has changed since the page showed it is not written over; what it was
// before can be read.
func TestStaleMemoryIsNotWrittenOver(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, _ := startPage(t, r)
	p.do("memory", "propose", map[string]any{"title": "Deploy day", "body": "Monday", "kind": "decision"})
	kept := r.needsOfWeb().Memory
	all, err := kept.Search("")
	if waits, _ := kept.Waiting(); err == nil && len(all) == 0 && len(waits) == 1 {
		p.do("memory", "choose", map[string]any{"id": waits[0].ID, "choice": waits[0].Choices[0].ID, "seen": waits[0].Changed})
		all, err = kept.Search("")
	}
	if err != nil || len(all) != 1 {
		t.Fatalf("not kept: %+v %v", all, err)
	}
	edit := func(body string) map[string]any {
		return p.ask("/api/do", map[string]any{"section": "memory", "action": "edit", "id": all[0].ID, "title": "Deploy day", "body": body, "kind": "decision", "seen": all[0].Changed})
	}
	if got := edit("Tuesday"); got["status"] != "done" {
		t.Fatalf("not changed: %v", got)
	}
	if got := edit("Friday"); got["status"] != "refused" || got["text"] == "" {
		t.Fatalf("written over: %v", got)
	}
	if past := p.get("/api/places/memory?what=history&id=" + url.QueryEscape(all[0].ID)); !strings.Contains(past, "Monday") || strings.Contains(past, "Friday") {
		t.Fatalf("not its history: %s", past)
	}
}

// What the engine proposes waits on the page, is kept with one press, and is what
// the engine of the next new conversation is told.
func TestMemoryIsKeptAndTold(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	t.Setenv(stateVariable, state) // the played engine starts the tool server in this process
	r, engine := begin(t, folder, state)
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Please remember")
	f = p.until("the proposal", func(f frame) bool { return complete(f) && len(f.Places.Memory.Waiting) == 1 })
	if m := next(t, engine.got); strings.Contains(m.Text, "Deploy on Mondays") {
		t.Fatalf("told too early: %s", m.Text)
	}
	one := f.Places.Memory.Waiting[0]
	if one.Title != "Deploy on Mondays" || one.Conversation == "" || len(one.Choices) != 2 {
		t.Fatalf("not the proposal: %+v", one)
	}
	p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
	p.conversation(f, "new", "")
	f = p.until("an empty conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 && len(f.Places.Memory.Waiting) == 0 })
	p.say(f, "When do we deploy?")
	p.until("the reply", ended(1))
	if m := next(t, engine.got); !strings.Contains(m.Text, "Deploy on Mondays") || !strings.HasSuffix(m.Text, "When do we deploy?") {
		t.Fatalf("the new conversation does not know it: %s", m.Text)
	}
}

// The terminal hears that a memory waits, and that it was decided on the page.
func TestTerminalHearsOfMemories(t *testing.T) {
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	window := r.needsOfTerminal(nil)
	changed := window.Memory.WaitingChanged(t.Context())
	d := storeOfMemory(r.opened)
	other := memory.New() // as the tool server of an engine
	other.Connect(d)
	var told strings.Builder
	if err := other.ServeTools(t.Context(), "c1", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_remember",`+
		`"arguments":{"title":"Ship on Mondays","body":"The user wants it so.","kind":"decision"}}}`+"\n"), &told); err != nil {
		t.Fatal(err)
	}
	next(t, changed)
	all, err := window.Memory.Waiting()
	if err != nil || len(all) != 1 {
		t.Fatalf("nothing waits: %+v %v %s", all, err, told.String())
	}
	p := visit(t, r)
	f := p.until("the proposal", func(f frame) bool { return len(f.Places.Memory.Waiting) == 1 })
	one := f.Places.Memory.Waiting[0]
	p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
	next(t, changed)
	if all, _ = window.Memory.Waiting(); len(all) != 0 {
		t.Fatalf("it still waits: %+v", all)
	}
}
