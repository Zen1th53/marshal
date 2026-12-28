package web_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// outside plays everything on the other side of the head.
type outside struct {
	mu       sync.Mutex
	got      []web.Message
	answered chan string
	stopped  chan string
	kept     map[string]string // conversation to title
}

func (o *outside) needs() web.Needs {
	return web.Needs{Conversation: web.ConversationNeeds{
		Queue: waitingList(),
		Send: func(ctx context.Context, m web.Message) <-chan web.Event {
			o.mu.Lock()
			o.got = append(o.got, m)
			o.kept["kept-1"] = "First words"
			o.mu.Unlock()
			out := make(chan web.Event)
			go func() {
				defer close(out)
				say := func(e web.Event) {
					e.Conversation = "kept-1"
					out <- e
				}
				say(web.Event{Kind: web.Thinking, On: true})
				if m.Text == "install" {
					for _, line := range []string{"Installing what Codex needs…", "Almost there…"} {
						say(web.Event{Kind: web.Progress, Text: line})
						<-o.answered
					}
					say(web.Event{Kind: web.Thinking, On: true})
					<-o.answered
					say(web.Event{Kind: web.TextPiece, Text: "Ready."})
					<-o.answered
					say(web.Event{Kind: web.FailedWithButton, Text: "Codex needs Node.js.",
						Button: web.Button{Title: "Get Node.js", Address: "https://nodejs.org/"}})
					return
				}
				if m.Text == "refused" {
					say(web.Event{Kind: web.ContextFigure, Facts: web.Facts{ContextUsed: 5, ContextSize: 10}})
					say(web.Event{Kind: web.Asked, Question: web.Question{ID: "q", Text: "Delete it?", Choices: []web.Choice{{ID: "n", Label: "No", No: true}}}})
					<-o.answered
					say(web.Event{Kind: web.Failed, Text: "The engine stopped"})
					return
				}
				if m.Text == "bad button" {
					say(web.Event{Kind: web.FailedWithButton, Text: "It failed.", Button: web.Button{Title: "Press", Address: "javascript:alert(1)"}})
					return
				}
				if m.Text == "wait" {
					select {
					case <-o.stopped:
					case <-ctx.Done():
					}
					say(web.Event{Kind: web.Finished, Stopped: true})
					return
				}
				say(web.Event{Kind: web.TextPiece, Text: "I will "})
				say(web.Event{Kind: web.TextPiece, Text: "look."})
				say(web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: "a", Title: "Read notes.txt", State: web.ActivityStarted}})
				say(web.Event{Kind: web.ActivityStep, Activity: web.Activity{ID: "a", State: web.ActivityDone}})
				say(web.Event{Kind: web.Asked, Question: web.Question{ID: "q", Text: "Change it?",
					Choices: []web.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No"}}}})
				choice := <-o.answered
				say(web.Event{Kind: web.TextPiece, Text: "You said " + choice + "."})
				say(web.Event{Kind: web.Finished, Facts: web.Facts{Engine: "claude", Model: "opus", TokensIn: 900, TokensOut: 40,
					Duration: 3 * time.Second, Sent: time.Now(), ContextUsed: 1000, ContextSize: 200000}})
			}()
			return out
		},
		Answer: func(conversation, question, choice string) error {
			if conversation != "kept-1" || question != "q" {
				return errors.New("this question is not known")
			}
			o.answered <- choice
			return nil
		},
		Stop: func(conversation string) { o.stopped <- conversation },
		Conversations: func() ([]web.Summary, error) {
			o.mu.Lock()
			defer o.mu.Unlock()
			var all []web.Summary
			for id, title := range o.kept {
				all = append(all, web.Summary{ID: id, Title: title, Last: time.Now()})
			}
			return all, nil
		},
		Open: func(conversation string) ([]web.Turn, error) {
			return []web.Turn{{ID: "1", Text: "Old words", Engine: "codex", Model: "gpt", State: web.TurnFinished,
				Reply: []web.Part{{Text: "Old reply"}}, Facts: web.Facts{Sent: time.Now(), Duration: time.Second}}}, nil
		},
		Search: func(_ context.Context, text string) ([]web.Found, error) {
			return []web.Found{{Conversation: "kept-2", Title: "Another", Excerpt: "with " + text}}, nil
		},
		Rename: func(conversation, title string) error {
			o.mu.Lock()
			defer o.mu.Unlock()
			o.kept[conversation] = title
			return nil
		},
		Delete: func(conversation string) error {
			o.mu.Lock()
			defer o.mu.Unlock()
			delete(o.kept, conversation)
			return nil
		},
		Engines: func(context.Context) ([]web.Engine, error) {
			levels := []web.Effort{{ID: "low", Name: "low"}, {ID: "high", Name: "high"}}
			return []web.Engine{
				{ID: "claude", Model: "opus", Models: []web.Model{{ID: "opus", Name: "Opus", Effort: "low", Efforts: levels}}},
				{ID: "codex", Model: "gpt", Models: []web.Model{{ID: "gpt", Name: "GPT", Efforts: levels}}},
			}, nil
		},
		Project: func() (web.Project, error) { return web.Project{Name: "notes", Folder: "/work/notes"}, nil },
	}}
}

// waitingList holds what waits. Nothing goes out of it by itself.
func waitingList() *web.Queue {
	var mu sync.Mutex
	var all []web.Queued
	n := 0
	place := func(id string) int { return slices.IndexFunc(all, func(q web.Queued) bool { return q.ID == id }) }
	return &web.Queue{
		Add: func(m web.Message) error {
			mu.Lock()
			defer mu.Unlock()
			n++
			all = append(all, web.Queued{ID: "m" + strconv.Itoa(n), Text: m.Text, Files: m.Files, About: m.AboutName, Who: m.Who, Discuss: m.Discuss})
			return nil
		},
		List: func(string) ([]web.Queued, error) { mu.Lock(); defer mu.Unlock(); return slices.Clone(all), nil },
		Edit: func(_, _, _, _ string) error { return nil },
		Move: func(_, id, before string) error {
			mu.Lock()
			defer mu.Unlock()
			one := all[place(id)]
			all = slices.Delete(all, place(id), place(id)+1)
			all = slices.Insert(all, place(before), one)
			return nil
		},
		Remove: func(_, id string) error {
			mu.Lock()
			defer mu.Unlock()
			all = slices.Delete(all, place(id), place(id)+1)
			return nil
		},
		GoOn:    func(string) error { return nil },
		SendNow: func(_, _ string) error { return nil },
	}
}

// page plays the requests of the page.
type page struct {
	t      *testing.T
	base   string // http://127.0.0.1:port
	bearer string
	key    string // of the browser
	frames chan frame
}

type frame struct {
	Closing bool
	Act     struct {
		Card   string
		Tokens map[string]string
	}
	Top      struct{ Project string }
	Decision *struct {
		Kind, Revision string
		Choices        []struct{ ID, Value, Label string }
	}
	Thread struct {
		Turns []struct {
			ID, State, Prompt, Engine, Model, StartedAt, FinishedAt, Cut string
			InputTokens, OutputTokens                                    int
			Advice                                                       string
			Button                                                       *struct{ Title, Address string }
			Blocks                                                       []struct{ Kind, State, Text string }
		}
	}
	Conversation struct {
		ID    string
		Facts struct {
			Provider           string
			Model, Level, Mode struct {
				Current string
				Options []struct{ ID string }
			}
			Context *struct{ Used, Size int }
			Turn    *struct{ ID string }
		}
	}
}

type reply struct {
	Status, Text, Current, File, Session, Message string
	Link                                          string
	Again                                         any // the key, or whether the one that was sent is still good
	Sessions                                      []struct{ ID, Title, Excerpt string }
	Place                                         struct{ Folder string }
}

func (p *page) ask(method, path, kind, body string, change func(*http.Request)) (int, reply) {
	p.t.Helper()
	q, _ := http.NewRequest(method, p.base+path, strings.NewReader(body))
	q.Header.Set("Authorization", "Bearer "+p.bearer)
	if method == http.MethodPost {
		q.Header.Set("Origin", p.base)
		q.Header.Set("Sec-Fetch-Site", "same-origin")
		q.Header.Set("Content-Type", kind)
	}
	if change != nil {
		change(q)
	}
	r, err := http.DefaultClient.Do(q)
	if err != nil {
		p.t.Fatal(err)
	}
	defer r.Body.Close()
	var out reply
	_ = json.NewDecoder(r.Body).Decode(&out)
	return r.StatusCode, out
}

// talk is a request to the conversation that has to be done.
func (p *page) talk(path string, body map[string]any) reply {
	p.t.Helper()
	body["request"] = "r" + time.Now().Format("150405.000000000")
	data, _ := json.Marshal(body)
	code, out := p.ask("POST", path, "application/json", string(data), nil)
	if code != 200 || out.Status != "done" {
		p.t.Fatalf("%s %s: %d %+v", path, data, code, out)
	}
	return out
}

func (p *page) act(f frame, name string, body map[string]any) (int, reply) {
	p.t.Helper()
	body["card"], body["token"] = f.Act.Card, f.Act.Tokens[name]
	data, _ := json.Marshal(body)
	return p.ask("POST", "/api/act", "application/json", string(data), nil)
}

func (p *page) until(what string, ok func(frame) bool) frame {
	p.t.Helper()
	end := time.After(5 * time.Second)
	for {
		select {
		case f, open := <-p.frames:
			if !open {
				p.t.Fatalf("the stream ended before: %s", what)
			}
			if ok(f) {
				return f
			}
		case <-end:
			p.t.Fatalf("never came: %s", what)
		}
	}
}

func open(t *testing.T, o *outside) (*web.Window, *page) {
	t.Helper()
	return openWith(t, o.needs())
}

func openWith(t *testing.T, needs web.Needs) (*web.Window, *page) {
	t.Helper()
	w, err := web.New().Serve(0, needs)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		closed := make(chan struct{})
		go func() { w.Close(); close(closed) }()
		if !t.Failed() {
			<-closed
			return
		}
		// A test that broke off leaves a reply without its end. It must not hide why.
		select {
		case <-closed:
		case <-time.After(2 * time.Second):
		}
	})
	link, err := w.Link()
	if err != nil {
		t.Fatal(err)
	}
	base, secret, _ := strings.Cut(link, "/?t=")
	p := &page{t: t, base: base, bearer: secret, frames: make(chan frame, 256)}
	if code, _ := p.ask("GET", "/?t="+secret, "", "", nil); code != 200 {
		t.Fatalf("the page answered %d", code)
	}
	code, session := p.ask("POST", "/api/session", "", "", nil)
	if code != 200 || session.Session == "" {
		t.Fatalf("no session: %d", code)
	}
	p.bearer = session.Session
	q, _ := http.NewRequest("GET", base+"/api/events", nil)
	q.Header.Set("Authorization", "Bearer "+p.bearer)
	r, err := http.DefaultClient.Do(q)
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("no stream: %v %v", r, err)
	}
	go func() {
		defer close(p.frames)
		defer r.Body.Close()
		lines := bufio.NewReader(r.Body)
		for {
			line, err := lines.ReadBytes('\n')
			if err != nil {
				return
			}
			if data, ok := bytes.CutPrefix(line, []byte("data: ")); ok {
				var f frame
				if err := json.Unmarshal(data, &f); err != nil {
					t.Errorf("a frame does not fit: %v", err)
				}
				p.frames <- f
			}
		}
	}()
	return w, p
}

func TestFirstPath(t *testing.T) {
	t.Parallel()
	o := &outside{answered: make(chan string), stopped: make(chan string, 1), kept: map[string]string{}}
	needs := o.needs()
	dir := t.TempDir()
	needs.Conversation.Uploads = func() (string, []string, error) { return dir, []string{}, nil }
	_, p := openWith(t, needs)

	f := p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	if f.Top.Project != "notes" || f.Conversation.Facts.Model.Current != "opus" || len(f.Thread.Turns) != 0 {
		t.Fatalf("not the empty page of the project: %+v", f)
	}
	chat := f.Conversation.ID
	if here := p.talk("/api/conversation/provider", map[string]any{"conversation": chat, "action": "here"}); here.Place.Folder != "/work/notes" {
		t.Fatalf("no folder: %+v", here)
	}

	// The model window: a model, and then its effort.
	p.talk("/api/conversation/provider", map[string]any{"conversation": chat, "action": "model", "value": "opus"})
	p.talk("/api/conversation/provider", map[string]any{"conversation": chat, "action": "level", "value": "high"})
	f = p.until("the effort", func(f frame) bool { return f.Conversation.Facts.Level.Current == "high" })

	// A message by the Send button, its reply, and a question answered by one press.
	if code, sent := p.act(f, "say", map[string]any{"action": "say", "text": "Look at the notes"}); code != 200 || sent.Status != "done" {
		t.Fatalf("not sent: %d %+v", code, sent)
	}
	if code, _ := p.act(f, "say", map[string]any{"action": "say", "text": "Look at the notes"}); code != http.StatusConflict {
		t.Fatalf("the same button worked twice: %d", code)
	}
	f = p.until("the question", func(f frame) bool { return f.Decision != nil })
	if f.Conversation.ID != chat || f.Conversation.Facts.Turn == nil || f.Thread.Turns[0].Blocks[0].Text != "I will look." || f.Thread.Turns[0].Blocks[1].State != "complete" {
		t.Fatalf("not the running reply: %+v", f)
	}
	no := f.Decision.Choices[1]
	if code, answered := p.act(f, "choice:"+no.ID+"/"+no.Value, map[string]any{"action": "decide", "choice": no.ID, "value": no.Value}); code != 200 || answered.Status != "done" {
		t.Fatalf("not answered: %d %+v", code, answered)
	}
	f = p.until("the end", func(f frame) bool { return len(f.Thread.Turns) == 1 && f.Thread.Turns[0].State == "complete" })
	turn := f.Thread.Turns[0]
	if last := turn.Blocks[len(turn.Blocks)-1]; last.Text != "You said n." || f.Decision != nil || f.Conversation.Facts.Turn != nil {
		t.Fatalf("not the end of the reply: %+v", f)
	}
	if turn.Engine != "claude" || turn.Model != "opus" || turn.InputTokens != 900 || turn.OutputTokens != 40 || turn.StartedAt == "" || turn.FinishedAt == "" {
		t.Fatalf("the facts are not there: %+v", turn)
	}
	if c := f.Conversation.Facts.Context; c == nil || c.Used != 1000 || c.Size != 200000 {
		t.Fatalf("no context: %+v", c)
	}
	if m := o.got[0]; m.Conversation != "" || m.Engine != "claude" || m.Model != "opus" || m.Effort != "high" {
		t.Fatalf("not the message that was sent: %+v", m)
	}

	// The conversation is in the list, under the number of the open page.
	list := p.talk("/api/conversation", map[string]any{"conversation": chat, "action": "sessions"})
	if len(list.Sessions) != 1 || list.Sessions[0].ID != chat || list.Sessions[0].Title != "First words" {
		t.Fatalf("not in the list: %+v", list)
	}
	p.talk("/api/conversation", map[string]any{"conversation": chat, "action": "rename", "target": chat, "text": "Notes"})
	if o.kept["kept-1"] != "Notes" {
		t.Fatal("not renamed")
	}
	found := p.talk("/api/conversation", map[string]any{"conversation": chat, "action": "sessions", "text": "milk"})
	if len(found.Sessions) != 1 || found.Sessions[0].Excerpt != "with milk" {
		t.Fatalf("not found: %+v", found)
	}

	// A message with a file goes on in the same conversation and is stopped.
	code, file := p.ask("POST", "/api/conversation/file?conversation="+chat+"&request=x&name=../plan.txt", "", "milk", nil)
	if code != 200 || file.File == "" {
		t.Fatalf("no file: %d %+v", code, file)
	}
	p.rests()
	p.talk("/api/conversation/provider", map[string]any{"conversation": chat, "action": "send", "text": "wait", "files": []string{file.File}})
	f = p.until("the second reply", func(f frame) bool { return len(f.Thread.Turns) == 2 && f.Conversation.Facts.Turn != nil })
	p.talk("/api/conversation/provider", map[string]any{"conversation": chat, "action": "stop", "turn": f.Conversation.Facts.Turn.ID})
	f = p.until("the stop", func(f frame) bool { return f.Conversation.Facts.Turn == nil })
	if f.Thread.Turns[1].Cut != "Stopped by you" {
		t.Fatalf("not stopped: %+v", f.Thread.Turns[1])
	}
	if m := o.got[1]; m.Conversation != "kept-1" || len(m.Files) != 1 || m.Files[0].Name != "plan.txt" || filepath.Base(m.Files[0].Path) != "plan.txt" {
		t.Fatalf("not the second message: %+v", m)
	}

	// Another conversation opens with its turns; a deleted one leaves an empty page.
	p.talk("/api/conversation", map[string]any{"conversation": chat, "action": "resume", "target": "kept-2"})
	f = p.until("the other conversation", func(f frame) bool { return f.Conversation.ID != chat })
	if len(f.Thread.Turns) != 1 || f.Thread.Turns[0].Prompt != "Old words" || f.Conversation.Facts.Provider != "codex" {
		t.Fatalf("not the kept conversation: %+v", f)
	}
	kept := f.Conversation.ID
	p.says(p.json("POST", "/api/conversation/provider", fields{"conversation": chat, "action": "send", "text": "stale"}), "refused", "Another conversation")
	p.talk("/api/conversation", map[string]any{"conversation": kept, "action": "delete", "target": kept})
	f = p.until("an empty page", func(f frame) bool { return len(f.Thread.Turns) == 0 })

	// A new conversation begins without a word.
	p.talk("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "resume", "target": "kept-2"})
	f = p.until("it again", func(f frame) bool { return len(f.Thread.Turns) == 1 })
	p.talk("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "new"})
	last := f.Conversation.ID
	p.until("a new conversation", func(f frame) bool { return f.Conversation.ID != last && len(f.Thread.Turns) == 0 })
}

func TestOnlyItsOwnPage(t *testing.T) {
	o := &outside{answered: make(chan string), stopped: make(chan string, 1), kept: map[string]string{}}
	w, p := open(t, o)
	f := p.until("a frame", func(frame) bool { return true })
	say, _ := json.Marshal(map[string]any{"action": "say", "text": "x", "card": f.Act.Card, "token": f.Act.Tokens["say"]})
	for name, c := range map[string]struct {
		method, path string
		change       func(*http.Request)
		want         int
	}{
		"another host":                {"GET", "/api/board", func(q *http.Request) { q.Host = "marshal.example" }, 421},
		"no session":                  {"GET", "/api/board", func(q *http.Request) { q.Header.Del("Authorization") }, 401},
		"another origin":              {"POST", "/api/act", func(q *http.Request) { q.Header.Set("Origin", "http://127.0.0.1:1") }, 403},
		"another site":                {"POST", "/api/act", func(q *http.Request) { q.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
		"a form":                      {"POST", "/api/act", func(q *http.Request) { q.Header.Set("Content-Type", "text/plain") }, 415},
		"a link as token":             {"POST", "/api/session", nil, 410},
		"no architecture":             {"GET", "/api/architecture", nil, 204},
		"no memories":                 {"GET", "/api/places/memory?find=", nil, 200},
		"a press from another origin": {"POST", "/api/do", func(q *http.Request) { q.Header.Set("Origin", "http://127.0.0.1:1") }, 403},
		"a press without a session":   {"POST", "/api/do", func(q *http.Request) { q.Header.Del("Authorization") }, 401},
	} {
		if code, _ := p.ask(c.method, c.path, "application/json", string(say), c.change); code != c.want {
			t.Errorf("%s: %d, not %d", name, code, c.want)
		}
	}
	// A link used a second time, and not by the browser that opened it, signs
	// out the page it opened.
	link, _ := w.Link()
	_, secret, _ := strings.Cut(link, "/?t=")
	second := &page{t: t, base: p.base, bearer: secret}
	if code, _ := second.ask("POST", "/api/session", "", "", nil); code != 200 {
		t.Fatalf("a fresh link answered %d", code)
	}
	if code, _ := second.ask("POST", "/api/session", "", "", nil); code != 410 {
		t.Fatalf("a used link answered %d", code)
	}
	if code, _ := p.ask("GET", "/api/board", "", "", nil); code != 401 {
		t.Fatalf("the page is still signed in: %d", code)
	}
}

// TestOpenAgain plays browsers: each has a key, and one bearer or link at a time.
func TestOpenAgain(t *testing.T) {
	o := &outside{answered: make(chan string), stopped: make(chan string, 1), kept: map[string]string{}}
	w, _ := open(t, o)
	link := func() string {
		address, err := w.Link()
		if err != nil {
			t.Fatal(err)
		}
		_, secret, _ := strings.Cut(address, "/?t=")
		return secret
	}
	address, _ := w.Link()
	base, _, _ := strings.Cut(address, "/?t=")
	// spend opens the page with a link and keeps what the browser gets.
	spend := func(b *page, secret string) (int, reply) {
		b.bearer = secret
		code, out := b.ask("POST", "/api/session", "", "", func(q *http.Request) { q.Header.Set("X-Marshal-Board-Key", b.key) })
		if key, ok := out.Again.(string); ok {
			b.key, b.bearer = key, out.Session
		}
		return code, out
	}
	again := func(key string, change func(*http.Request)) (int, reply) {
		return (&page{t: t, base: base, bearer: key}).ask("POST", "/api/again", "", "", change)
	}
	signedIn := func(b *page) bool {
		code, _ := b.ask("GET", "/api/board", "", "", nil)
		return code == 200
	}

	mine, first := &page{t: t, base: base}, link()
	if code, _ := spend(mine, first); code != 200 || mine.key == "" {
		t.Fatalf("no key: %d", code)
	}
	bearer, key := mine.bearer, mine.key

	// Only the key opens the page again, and only from Marshal's own page.
	for name, c := range map[string]struct {
		key    string
		change func(*http.Request)
		want   int
	}{
		"no key":         {"", nil, 401},
		"another key":    {"x" + key[1:] + "x", nil, 401},
		"the session":    {bearer, nil, 401},
		"another origin": {key, func(q *http.Request) { q.Header.Set("Origin", "http://127.0.0.1:1") }, 403},
		"another site":   {key, func(q *http.Request) { q.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
		"another host":   {key, func(q *http.Request) { q.Host = "marshal.example" }, 421},
	} {
		if code, out := again(c.key, c.change); code != c.want || out.Link != "" {
			t.Errorf("%s: %d %q, not %d", name, code, out.Link, c.want)
		}
	}

	// The same browser opens its used link: nothing is signed out, and the key
	// gives a link that opens a page.
	if code, _ := mine.ask("GET", "/?t="+first, "", "", nil); code != 410 {
		t.Fatalf("the page of a used link answered %d", code)
	}
	if code, out := spend(mine, first); code != 410 || out.Again != true {
		t.Fatalf("its own used link: %d %+v", code, out)
	}
	mine.bearer = bearer
	if !signedIn(mine) {
		t.Fatal("its own used link signed the browser out")
	}
	code, out := again(key, nil)
	fresh, ok := strings.CutPrefix(out.Link, "/?t=")
	if code != 200 || !ok {
		t.Fatalf("no fresh link: %d %+v", code, out)
	}
	if code, _ := spend(mine, fresh); code != 200 || !signedIn(mine) || mine.key != key {
		t.Fatalf("the fresh link did not open the page: %d", code)
	}

	// Another browser was the first to use a link. The one it was meant for
	// comes second, and has a good key of its own: everyone is signed out, no
	// key is good any more, and a link that a key gave before is not either.
	other, second := &page{t: t, base: base}, link()
	spend(other, second)
	_, early := again(other.key, nil)
	if code, out := spend(mine, second); code != 410 || out.Again != false {
		t.Fatalf("a link another browser used: %d %+v", code, out)
	}
	if signedIn(other) {
		t.Fatal("the other browser is still signed in")
	}
	for _, k := range []string{other.key, mine.key} {
		if code, _ := again(k, nil); code != 401 {
			t.Fatalf("a key is good after the link was used twice: %d", code)
		}
	}
	if code, _ := spend(other, strings.TrimPrefix(early.Link, "/?t=")); code != 410 {
		t.Fatalf("a link from before is still good: %d", code)
	}
	// Marshal itself can always give a link.
	if code, _ := spend(mine, link()); code != 200 || !signedIn(mine) {
		t.Fatalf("a new link of Marshal answered %d", code)
	}
}

func TestProgressAndButton(t *testing.T) {
	t.Parallel()
	o := &outside{answered: make(chan string), stopped: make(chan string, 1), kept: map[string]string{}}
	_, p := open(t, o)
	f := p.until("a frame", func(frame) bool { return true })
	send := func(text string) {
		t.Helper()
		p.talk("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "action": "send", "text": text})
	}
	send("install")
	only := func(kind, text string) {
		t.Helper()
		p.until(text, func(f frame) bool {
			return len(f.Thread.Turns) == 1 && len(f.Thread.Turns[0].Blocks) == 1 &&
				f.Thread.Turns[0].Blocks[0].Kind == kind && f.Thread.Turns[0].Blocks[0].Text == text
		})
		o.answered <- ""
	}
	only("note", "Installing what Codex needs…")
	only("note", "Almost there…")
	p.until("no line while the engine thinks", func(f frame) bool { return len(f.Thread.Turns[0].Blocks) == 0 })
	o.answered <- ""
	only("text", "Ready.")
	turn := p.until("the failure", func(f frame) bool { return f.Thread.Turns[0].State == "failed" }).Thread.Turns[0]
	if turn.Advice != "Codex needs Node.js. Send your message again." || turn.Button == nil || turn.Button.Title != "Get Node.js" || turn.Button.Address != "https://nodejs.org/" {
		t.Fatalf("not the failure with its button: %+v", turn)
	}
	p.rests()
	send("bad button")
	turn = p.until("the second failure", func(f frame) bool { return len(f.Thread.Turns) == 2 && f.Thread.Turns[1].State == "failed" }).Thread.Turns[1]
	if turn.Advice != "It failed. Send your message again." || turn.Button != nil {
		t.Fatalf("a button that opens no Web address is shown: %+v", turn)
	}
}

// TestNoIsAnAnswer: a No never marks the message as failed, even when the
// engine ends its reply because of it.
func TestNoIsAnAnswer(t *testing.T) {
	t.Parallel()
	o := &outside{answered: make(chan string), stopped: make(chan string, 1), kept: map[string]string{}}
	_, p := open(t, o)
	f := p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	p.act(f, "say", map[string]any{"action": "say", "text": "refused"})
	f = p.until("the question", func(f frame) bool { return f.Decision != nil })
	if c := f.Conversation.Facts.Context; c == nil || c.Used != 5 {
		t.Fatalf("no context during the reply: %+v", c)
	}
	no := f.Decision.Choices[0]
	p.act(f, "choice:"+no.ID+"/"+no.Value, map[string]any{"action": "decide", "choice": no.ID, "value": no.Value})
	turn := p.until("the end", func(f frame) bool { return f.Conversation.Facts.Turn == nil }).Thread.Turns[0]
	if turn.State != "interrupted" || turn.Cut != "Ended after your No" || turn.Advice != "The engine stopped." || turn.Blocks[0].Text != "Delete it? · No" {
		t.Fatalf("a No became a failure: %+v", turn)
	}
}
