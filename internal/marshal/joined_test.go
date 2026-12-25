package marshal

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// What a user meets first of the eighth join, through the requests of the Web page.

// ask posts what may be refused, and gives the whole answer.
func (p *page) ask(path string, body map[string]any) map[string]any {
	p.t.Helper()
	data, _ := json.Marshal(body)
	q, _ := http.NewRequest("POST", p.base+path, bytes.NewReader(data))
	q.Header.Set("Authorization", "Bearer "+p.bearer)
	q.Header.Set("Origin", p.base)
	q.Header.Set("Content-Type", "application/json")
	reply, err := http.DefaultClient.Do(q)
	if err != nil {
		p.t.Fatal(err)
	}
	defer reply.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(reply.Body).Decode(&out); err != nil {
		p.t.Fatalf("%s %s: %v", path, data, err)
	}
	return out
}

func rawHas(parts ...string) func(frame) bool {
	return func(f frame) bool {
		for _, one := range parts {
			if !strings.Contains(f.raw, one) {
				return false
			}
		}
		return true
	}
}

// stepping is an engine that tells its list, that it tries again and that a command is
// quiet, before it says the rest.
type stepping struct {
	*playedEngine
	goOn chan struct{}
}

func (s stepping) Send(ctx context.Context, to engines.Session, m engines.Message) <-chan engines.Event {
	out := make(chan engines.Event)
	go func() {
		defer close(out)
		if m.Steps {
			out <- engines.Event{Kind: engines.KindTodo, Todo: []engines.TodoStep{{Text: "Look", State: engines.Done}, {Text: "Change", State: engines.Waiting}}}
			out <- engines.Event{Kind: engines.KindRetry, Retry: "The service is busy. It tries again."}
			<-s.goOn
			out <- engines.Event{Kind: engines.KindActivity, Activity: engines.Activity{ID: "1", Title: "make all", State: engines.Started}}
			out <- engines.Event{Kind: engines.KindQuiet, Quiet: engines.Quiet{Activity: "1", Title: "make all", For: 2 * time.Minute}}
			<-s.goOn
		}
		for e := range s.playedEngine.Send(ctx, to, m) {
			out <- e
		}
	}()
	return out
}

// The list, the retry and the quiet command are shown and end nothing: the reply goes on.
func TestStepsDoNotEndTheReply(t *testing.T) {
	alone(t)
	engine := stepping{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9)}, make(chan struct{})}
	r := beginWith(t, engine, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Begin")
	p.until("the list and why it tries again", rawHas("The service is busy. It tries again.", `"Change"`))
	engine.goOn <- struct{}{}
	p.until("the quiet command", rawHas("This command has printed nothing for", "make all"))
	engine.goOn <- struct{}{}
	f = p.until("the reply", complete)
	if said(f) != "All done." || strings.Contains(f.raw, "has printed nothing") || strings.Contains(f.raw, "It tries again") {
		t.Fatalf("not only the reply: %+v", f.Thread)
	}

	var kinds []terminal.EventKind
	go func() { engine.goOn <- struct{}{}; engine.goOn <- struct{}{} }()
	for e := range r.needsOfTerminal(nil).Send(t.Context(), terminal.Message{Text: "Again"}) {
		kinds = append(kinds, e.Kind)
		if e.Kind == terminal.ToDo && (len(e.Steps) != 2 || e.Steps[1].Text != "Change") {
			t.Fatalf("not the list: %+v", e)
		}
	}
	has := map[terminal.EventKind]bool{}
	for _, k := range kinds {
		has[k] = true
	}
	if !has[terminal.ToDo] || !has[terminal.Retry] || !has[terminal.Quiet] || kinds[len(kinds)-1] != terminal.Finished {
		t.Fatalf("not in the terminal window: %v", kinds)
	}
}

// What Marshal has to say while the page is open comes to it, once.
func TestNoticeComesToTheOpenPage(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, _ := startPage(t, r)
	r.before.tell("Something has happened.")
	p.until("the notice", func(f frame) bool { return len(f.Notices) == 1 && f.Notices[0] == "Something has happened." })
	r.before.tell("And another thing.")
	p.until("both", func(f frame) bool { return len(f.Notices) == 2 })
}

// Going back to before a message makes a new conversation with what stood before it, and
// gives the message back. The old conversation stays.
func TestGoingBackMakesACopy(t *testing.T) {
	r, engine := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "The first matter")
	f = p.until("the first reply", ended(1))
	p.say(f, "The second matter")
	f = p.until("the second reply", ended(2))
	next(t, engine.got)
	next(t, engine.got)
	var turns struct {
		Thread struct{ Turns []struct{ ID string } }
	}
	if err := json.Unmarshal([]byte(f.raw), &turns); err != nil {
		t.Fatal(err)
	}
	got := p.ask("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "copy", "target": f.Conversation.ID,
		"turn": turns.Thread.Turns[1].ID, "request": "copy"})
	if got["status"] != "done" || got["message"] != "The second matter" {
		t.Fatalf("the message does not come back: %v", got)
	}
	f = p.until("the copy", complete)
	if f.Thread.Turns[0].Prompt != "The first matter" {
		t.Fatalf("not what stood before: %+v", f.Thread)
	}
	if all, _ := r.conversation.Conversations(); len(all) != 2 {
		t.Fatalf("not both conversations: %+v", all)
	}
	p.say(f, "Another way")
	p.until("the reply in the copy", ended(2))
	m := next(t, engine.got)
	if _, own, there := strings.Cut(m.Text, "What was said so far"); !there || !strings.Contains(own, "The first matter") || strings.Contains(m.Text, "The second matter") {
		t.Fatalf("the engine of the copy is not told what stood before: %q", m.Text)
	}
}

// A copy of the project's records is made with one press, stands in the list, can be
// checked, taken away as a file, brought in again and removed.
func TestSavedCopies(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Keep this")
	p.until("the reply", complete)
	p.do("copies", "save", map[string]any{})
	all, unreadable, err := r.needsOfWeb().Copies.List()
	if err != nil || unreadable != 0 || len(all) != 1 || !all[0].Same || all[0].Size == 0 {
		t.Fatalf("not one copy: %+v %d %v", all, unreadable, err)
	}
	p.until("the copy on the page, with a way to bring it back", rawHas(all[0].ID, `"restore":true`))
	p.do("copies", "check", map[string]any{"id": all[0].ID})
	file := p.get("/api/places/copies?what=file&id=" + url.QueryEscape(all[0].ID))
	if int64(len(file)) != all[0].Size {
		t.Fatalf("not the whole file: %d of %d bytes", len(file), all[0].Size)
	}
	p.do("copies", "remove", map[string]any{"id": all[0].ID})
	if err := r.needsOfWeb().Copies.Take(strings.NewReader(file)); err != nil {
		t.Fatal(err)
	}
	if again, _, _ := r.needsOfWeb().Copies.List(); len(again) != 1 || !again[0].Same {
		t.Fatalf("not taken in: %+v", again)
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

// The user adds a task and writes the command of the tests, and the page has both. The
// files of the project are found by name, and the changes since the last message are one
// of the things that can be reviewed. This test starts git, and only git, in a temporary
// folder of its own.
func TestTasksTestsAndSinceTheLastMessage(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("there is no git here")
	}
	folder := t.TempDir()
	r, _ := begin(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, f := startPage(t, r)
	p.do("work", "add", map[string]any{"title": "Make the page", "text": "Write page.html", "done": "It opens"})
	p.do("settings", "command", map[string]any{"text": "make proof"})
	p.do("work", "reload", map[string]any{})
	if got := p.ask("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "action": "here", "request": "here"}); got["status"] != "done" {
		t.Fatalf("the place is not told: %v", got)
	}
	p.until("the task and the command", rawHas("Make the page", `"command":"make proof"`, `"branch":"main"`))

	if got := p.ask("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "action": "files", "text": "main", "request": "files"}); !strings.Contains(strings.Join(texts(got["files"]), " "), "main.go") {
		t.Fatalf("the file is not found: %v", got)
	}

	p.say(f, "Begin")
	f = p.until("the reply", ended(1))
	list, _ := r.conversation.Conversations()
	marked := func() bool { // beside the reply the folder was looked at
		all, err := r.ownSources(t.Context(), list[0].ID)
		return err == nil && slices.ContainsFunc(all, func(s work.Source) bool { return s.Kind == "since" })
	}
	for end := time.Now().Add(10 * time.Second); !marked(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the folder was not remembered")
		}
	}
	if err := os.WriteFile(filepath.Join(folder, "later.txt"), []byte("later\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.do("work", "reload", map[string]any{})
	p.until("the changes since then", rawHas("Since the last message"))
	if got := p.get("/api/places/work?own=" + url.QueryEscape("since/"+list[0].ID)); !strings.Contains(got, "later.txt") {
		t.Fatalf("not what changed since then: %s", got)
	}
}

// A conversation that was held with an engine itself is found with one press and goes on
// in Marshal. One of Marshal's own sessions is not offered a second time.
func TestConversationHeldElsewhere(t *testing.T) {
	r, engine := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Our own words")
	f = p.until("the reply", complete)
	next(t, engine.got)

	folder := regexp.MustCompile("[^A-Za-z0-9]").ReplaceAllString(r.opened.Folder, "-")
	place := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "projects", folder)
	if err := os.MkdirAll(place, 0o700); err != nil {
		t.Fatal(err)
	}
	for session, words := range map[string]string{"kept-1": "Our own words", "other-1": "Words said elsewhere"} {
		line, _ := json.Marshal(object{"type": "user", "sessionId": session, "cwd": r.opened.Folder, "timestamp": time.Now(), "message": object{"content": words}})
		if err := os.WriteFile(filepath.Join(place, session+".jsonl"), append(line, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := p.conversation(f, "elsewhere", "")
	if len(got.Sessions) != 1 || got.Sessions[0].Title != "Words said elsewhere" || !got.Sessions[0].ReadOnly {
		t.Fatalf("not the one from elsewhere: %+v", got)
	}
	p.conversation(f, "resume", got.Sessions[0].ID)
	f = p.until("what was said there", func(f frame) bool {
		return len(f.Thread.Turns) == 1 && f.Thread.Turns[0].Prompt == "Words said elsewhere"
	})
	p.say(f, "Go on here")
	p.until("the reply", ended(2))
	if m := next(t, engine.got); !strings.Contains(m.Text, "Words said elsewhere") {
		t.Fatalf("the engine does not know what was said there: %q", m.Text)
	}
}

// What only the engine can read is listed too and goes on with that engine. What Marshal
// opened itself, and what it can read, is not told as such.
func TestConversationOnlyTheEngineReads(t *testing.T) {
	r, engine := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Our own words")
	f = p.until("the reply", complete)
	next(t, engine.got)
	next(t, engine.opened)
	if err := r.opened.OwnSession("claude", "review-1"); err != nil {
		t.Fatal(err)
	}
	engine.talks = []engines.Talk{{ID: "kept-1", Title: "Ours"}, {ID: "review-1", Title: "A review"}, {ID: "only-1", Title: "Held with Claude", At: time.Now()}}
	got := p.conversation(f, "elsewhere", "")
	if len(got.Sessions) != 1 || got.Sessions[0].Title != "Held with Claude" {
		t.Fatalf("not the one that only the engine reads: %+v", got)
	}
	p.conversation(f, "resume", got.Sessions[0].ID)
	f = p.until("what can be told of it", func(f frame) bool { return len(f.Thread.Turns) == 1 && f.Thread.Turns[0].Prompt == "" })
	p.say(f, "Go on here")
	next(t, engine.got)
	o := next(t, engine.opened)
	for o.Resume == "" { // one that was made ready for a new conversation
		o = next(t, engine.opened)
	}
	if o.Resume != "only-1" || !o.Copy || o.Engine != "claude" {
		t.Fatalf("the engine did not go on from it: %+v", o)
	}
}

func texts(list any) []string {
	var out []string
	all, _ := list.([]any)
	for _, one := range all {
		s, _ := one.(string)
		out = append(out, s)
	}
	return out
}
