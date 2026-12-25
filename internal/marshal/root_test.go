package marshal

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/settings"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// playedEngine stands in the place of the engines branch. A message with the
// word "ask" gets a question first; after one with "remember" it proposes a memory
// through the tool server that it was given.
type playedEngine struct {
	*engines.Head
	got     chan engines.Message
	opened  chan engines.Order
	answers chan string
	order   engines.Order // the last one
	stopped bool
	talks   []engines.Talk
	full    atomic.Bool  // its limit was reached once
	mode    atomic.Value // the permission mode it is in
}

func (p *playedEngine) Engines() []engines.Engine {
	return []engines.Engine{{Name: "codex", Title: "Codex"}, {Name: "claude", Title: "Claude Code", Found: true, Leads: true, Modes: playedModes("")}}
}

func playedModes(now string) engines.Modes {
	return engines.Modes{Usual: "asks", Now: now, Told: true, List: []engines.Mode{
		{ID: "asks", Name: "Asks", About: "Asks each time"}, {ID: "edits", Name: "Edits", About: "Edits files"}, {ID: "plans", Name: "Plans"}}}
}

func (p *playedEngine) Modes(engines.Session) engines.Modes {
	return playedModes(p.mode.Load().(string))
}

func (p *playedEngine) SetMode(_ context.Context, _ engines.Session, mode string) (engines.Modes, *engines.Failure) {
	p.mode.Store(mode)
	return playedModes(mode), nil
}

func (p *playedEngine) ModelsOf(_ context.Context, engine, _ string) (engines.Models, *engines.Failure) {
	if engine != "claude" {
		return engines.Models{}, &engines.Failure{Text: "It is not here."}
	}
	levels := []engines.Effort{{ID: "low", Name: "Low"}, {ID: "high", Name: "High"}}
	return engines.Models{Usual: "opus", List: []engines.Model{{ID: "opus", Name: "Opus", Efforts: levels, UsualEffort: "low"}}}, nil
}

func (p *playedEngine) Open(_ context.Context, o engines.Order) (engines.Session, *engines.Failure) {
	p.opened <- o
	p.order = o
	p.mode.Store(cmp.Or(o.Mode, "asks"))
	return "session-1", nil
}

// Nothing of the real branch may start here, so all ways to an engine are played.
func (p *playedEngine) OpenTelling(ctx context.Context, o engines.Order, _ func(string)) (engines.Session, *engines.Failure) {
	return p.Open(ctx, o)
}

func (p *playedEngine) Alive(engines.Session) bool { return true }

func (p *playedEngine) Send(_ context.Context, _ engines.Session, m engines.Message) <-chan engines.Event {
	p.got <- m
	out := make(chan engines.Event)
	go func() {
		defer close(out)
		out <- engines.Event{Kind: engines.KindThinking, Thinking: engines.Thinking{On: true, Text: "Hm"}}
		out <- engines.Event{Kind: engines.KindActivity, Activity: engines.Activity{ID: "1", Title: "Read notes.txt", State: engines.Started}}
		out <- engines.Event{Kind: engines.KindActivity, Activity: engines.Activity{ID: "1", Title: "Read notes.txt", State: engines.Done, Output: "three lines of notes"}}
		if strings.HasSuffix(m.Text, "too much") && !p.full.Swap(true) {
			out <- engines.Event{Kind: engines.KindFailed, Failed: engines.Failed{Text: "The 5h limit is reached.",
				Limit: engines.LimitReached{Reached: true, Engine: "claude", Resets: time.Now().Add(time.Hour)}}}
			return
		}
		if strings.HasSuffix(m.Text, "ask") {
			out <- engines.Event{Kind: engines.KindQuestion, Question: engines.Question{ID: "q", Text: "Change it?",
				Choices: []engines.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
			out <- engines.Event{Kind: engines.KindText, Text: "You chose " + <-p.answers + "."}
		}
		if strings.HasPrefix(m.Text, "You do one task") {
			_ = os.WriteFile(filepath.Join(p.order.Folder, "made.txt"), []byte("made\n"), 0o600)
		}
		if strings.HasSuffix(m.Text, "remember") {
			var told bytes.Buffer
			_, _ = serveTools(p.order.Tools[0].Args, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_remember",`+
				`"arguments":{"title":"Deploy on Mondays","body":"The user wants it so.","kind":"decision"}}}`+"\n"), &told)
		}
		if m.Context {
			out <- engines.Event{Kind: engines.KindContext, Context: engines.Context{Used: 250, Size: 1000}}
		}
		out <- engines.Event{Kind: engines.KindText, Text: "All "}
		out <- engines.Event{Kind: engines.KindText, Text: "done."}
		out <- engines.Event{Kind: engines.KindFinished, Finished: engines.Finished{
			Engine: "Claude Code", Model: "Opus", TokensIn: 900, TokensOut: 40, Duration: 3 * time.Second}}
	}()
	return out
}

func (p *playedEngine) Answer(s engines.Session, question, choice string) *engines.Failure {
	if s != "session-1" || question != "q" {
		return &engines.Failure{Text: "Not this question."}
	}
	p.answers <- choice
	return nil
}

// The rest of the real branch starts programs too. The page of the engines gets this.
func (p *playedEngine) Accounts() []engines.Account {
	limit := engines.Limit{Engine: "claude", Title: "Claude Code", Name: "5h limit", Used: 42, Window: 5 * time.Hour, Source: "Told by Claude Code"}
	return []engines.Account{{Engine: "codex", Title: "Codex", Usual: true, NoLimits: "Not asked yet."},
		{Engine: "claude", Title: "Claude Code", Usual: true, SignIn: engines.SignedIn, Email: "a…@example.org", Plan: "Max", Limits: []engines.Limit{limit}}}
}

func (p *playedEngine) Limits(context.Context) []engines.Limit { return p.Accounts()[1].Limits }

func (p *playedEngine) Check(_ context.Context, engine, _ string, _ func(string)) (engines.Account, *engines.Failure) {
	for _, a := range p.Accounts() {
		if a.Engine == engine {
			return a, nil
		}
	}
	return engines.Account{}, &engines.Failure{Text: "It is not here."}
}

func (p *playedEngine) SignIn(ctx context.Context, engine, account string) (engines.Account, *engines.Failure) {
	return p.Check(ctx, engine, account, nil)
}

func (p *playedEngine) Add(context.Context, engines.Session, engines.Message) *engines.Failure {
	return &engines.Failure{Text: "It takes nothing in between."}
}

func (p *playedEngine) EngineID(engines.Session) string { return "kept-1" }
func (p *playedEngine) EndLeftovers() int               { return 0 }

// Talks are what Claude tells that it has kept of the folder.
func (p *playedEngine) Talks(_ context.Context, engine, _, _ string) ([]engines.Talk, bool, *engines.Failure) {
	if engine != "claude" {
		return nil, false, &engines.Failure{Text: "It tells none."}
	}
	return p.talks, false, nil
}

func (p *playedEngine) RoomFor(engine, account, _ string) bool {
	return slices.ContainsFunc(p.Accounts(), func(a engines.Account) bool { return a.Engine == engine && !a.Full })
}

func (p *playedEngine) Functions(engines.Session) []engines.Function {
	return []engines.Function{{Name: "compact", About: "Makes its memory shorter", Asks: "what to keep", Text: "/compact"}}
}

func (p *playedEngine) Close(engines.Session) *engines.Failure { return nil }
func (p *playedEngine) Stop()                                  { p.stopped = true }

// begin builds the real root with only the engines branch played.
func begin(t *testing.T, folder, state string) (*root, *playedEngine) {
	t.Helper()
	alone(t)
	played := &playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9), answers: make(chan string)}
	return beginWith(t, played, folder, state), played
}

// alone sees to it that nothing outside is started, not even git, and nobody's own
// history is read. It returns the only folder in which programs are looked for.
func alone(t *testing.T) (programs string) {
	t.Helper()
	programs = t.TempDir()
	t.Setenv("PATH", programs)
	t.Setenv("MARSHAL_NO_UPDATE_CHECK", "1")
	t.Setenv("MARSHAL_PLAYED_ENGINE", "")
	for _, home := range []string{"HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "XDG_DATA_HOME"} {
		t.Setenv(home, t.TempDir())
	}
	return programs
}

func beginWith(t *testing.T, engine engineBranch, folder, state string) *root {
	t.Helper()
	h := newHeads()
	h.engines = engine
	r, err := open(h, folder, state, 0)
	if err != nil {
		t.Fatal(err)
	}
	<-r.before.over // it writes into the folders of the test
	return r
}

// page asks what the Web page asks.
type page struct {
	t            *testing.T
	base, bearer string
	key          any // what the browser keeps to open the page again
	browser      *http.Client
	frames       chan frame
}

type frame struct {
	raw string    // all that the page got
	at  time.Time // when it came, before it was read

	Act struct {
		Card   string
		Tokens map[string]string
	}
	Top     struct{ Project string }
	Marshal struct{ Provider string }
	Notices []string
	Told    []struct {
		Number, Text string
		Lines        []string
		Look         *struct{ Button, Section, Detail string }
	}
	Activity []struct{ Kind, Text string }
	Places   struct {
		Settings struct {
			Groups []struct {
				Settings []struct {
					ID    string
					Parts []struct {
						Title   string
						About   map[string]string
						Options []struct {
							ID, Name string
							Chosen   bool
						}
					}
				}
			}
		}
		Work struct {
			Functions []struct {
				Name  string
				Ready bool
			}
		}
		Memory struct {
			Waiting []struct {
				ID, Title, Conversation string
				Choices                 []struct{ ID, Label string }
			}
		}
	}
	Decision *struct {
		Revision string
		Choices  []struct{ ID, Value, Label string }
	}
	Thread struct {
		Turns []struct {
			ID, State, Prompt, Engine, Model string
			Does                             string // what stands beside the clock
			InputTokens, OutputTokens        int
			Blocks                           []struct{ ID, Kind, State, Text string }
		}
	}
	Conversation struct {
		ID    string
		Facts struct {
			Model struct{ Current string }
			Mode  struct {
				Current string
				Options []struct{ ID, Name, Meaning string }
			}
		}
	}
}

type answer struct {
	Status, Text, Session, Link string
	Again                       any
	Sessions                    []struct {
		ID, Title, Note, Excerpt string
		ReadOnly                 bool
		Pinned                   bool
	}
}

func (p *page) post(path string, body map[string]any) answer {
	p.t.Helper()
	data, _ := json.Marshal(body)
	q, _ := http.NewRequest("POST", p.base+path, bytes.NewReader(data))
	q.Header.Set("Authorization", "Bearer "+p.bearer)
	q.Header.Set("Origin", p.base)
	q.Header.Set("Content-Type", "application/json")
	reply, err := cmp.Or(p.browser, http.DefaultClient).Do(q)
	if err != nil {
		p.t.Fatal(err)
	}
	defer reply.Body.Close()
	var out answer
	_ = json.NewDecoder(reply.Body).Decode(&out)
	if reply.StatusCode != 200 || out.Status != "done" && out.Session == "" && out.Link == "" {
		p.t.Fatalf("%s %s: %d %+v", path, data, reply.StatusCode, out)
	}
	return out
}

func (p *page) conversation(f frame, action, target string) answer {
	p.t.Helper()
	return p.post("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": action, "target": target, "request": action + target})
}

func (p *page) act(f frame, button string, body map[string]any) {
	p.t.Helper()
	body["card"], body["token"] = f.Act.Card, f.Act.Tokens[button]
	p.post("/api/act", body)
}

// do is one press in a section.
func (p *page) do(section, action string, body map[string]any) {
	p.t.Helper()
	body["section"], body["action"] = section, action
	p.post("/api/do", body)
}

func (p *page) until(what string, ok func(frame) bool) frame {
	p.t.Helper()
	end, last := time.After(10*time.Second), frame{}
	for {
		select {
		case f, open := <-p.frames:
			if !open {
				p.t.Fatalf("the stream ended before: %s", what)
			}
			last = f
			if ok(f) {
				return f
			}
		case <-end:
			p.t.Fatalf("never came: %s; the last frame has %d bytes", what, len(last.raw))
		}
	}
}

func visit(t *testing.T, r *root) *page {
	t.Helper()
	return visitWindow(t, r.window)
}

func visitWindow(t *testing.T, w *web.Window) *page {
	t.Helper()
	link, err := w.Link()
	if err != nil {
		t.Fatal(err)
	}
	return visitLink(t, link)
}

func visitLink(t *testing.T, link string) *page {
	t.Helper()
	return visitWith(t, link, http.DefaultClient)
}

func visitWith(t *testing.T, link string, browser *http.Client) *page {
	t.Helper()
	base, secret, _ := strings.Cut(link, "/?t=")
	p := &page{t: t, base: base, bearer: secret, browser: browser, frames: make(chan frame, 256)}
	session := p.post("/api/session", nil)
	p.bearer, p.key = session.Session, session.Again
	q, _ := http.NewRequest("GET", base+"/api/events", nil)
	q.Header.Set("Authorization", "Bearer "+p.bearer)
	stream, err := browser.Do(q)
	if err != nil || stream.StatusCode != 200 {
		t.Fatalf("no stream: %v %v", stream, err)
	}
	go func() {
		defer close(p.frames)
		defer stream.Body.Close()
		lines := bufio.NewReader(stream.Body)
		for {
			line, err := lines.ReadBytes('\n')
			if err != nil {
				return
			}
			if data, ok := bytes.CutPrefix(line, []byte("data: ")); ok {
				f, at := frame{}, time.Now()
				if err := json.Unmarshal(data, &f); err != nil {
					t.Errorf("a frame does not fit: %v", err)
				}
				f.raw, f.at = string(data), at
				p.frames <- f
			}
		}
	}()
	return p
}

func complete(f frame) bool {
	return len(f.Thread.Turns) == 1 && f.Thread.Turns[0].State == "complete"
}

// said is all text of the first reply.
func said(f frame) string {
	var text string
	for _, b := range f.Thread.Turns[0].Blocks {
		if b.Kind == "text" {
			text += b.Text
		}
	}
	return text
}

func TestSavedOverARestart(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, engine := begin(t, folder, state)
	p := visit(t, r)
	f := p.until("the engines", func(f frame) bool { return f.Conversation.Facts.Model.Current == "opus" })
	if f.Top.Project != filepath.Base(folder) {
		t.Fatalf("the project is called %q", f.Top.Project)
	}
	p.act(f, "say", map[string]any{"action": "say", "text": "Look at the notes"})
	f = p.until("the end of the reply", complete)
	if said(f) != "All done." {
		t.Fatalf("not the reply: %+v", f.Thread)
	}
	if o := <-engine.opened; o.Engine != "claude" || o.Folder != r.opened.Folder {
		t.Fatalf("not the engine or not the folder: %+v", o)
	}
	if m := <-engine.got; !strings.HasSuffix(m.Text, "Look at the notes") {
		t.Fatalf("not the message: %q", m.Text)
	}
	list := p.conversation(f, "sessions", "")
	if len(list.Sessions) != 1 || list.Sessions[0].Title != "Look at the notes" {
		t.Fatalf("not in the list: %+v", list)
	}
	lines, err := r.opened.LastLines(9)
	if err != nil || len(lines) != 2 || lines[0].Text != "A turn with Claude Code started." || !strings.HasPrefix(lines[1].Text, "The turn finished after ") {
		t.Fatalf("not in the journal: %+v %v", lines, err)
	}
	r.close()
	if !engine.stopped {
		t.Fatal("the engines were not stopped")
	}

	r, _ = begin(t, folder, state)
	defer r.close()
	p = visit(t, r)
	f = p.until("an empty page", func(f frame) bool { return len(f.Thread.Turns) == 0 })
	list = p.conversation(f, "sessions", "")
	if len(list.Sessions) != 1 || list.Sessions[0].Title != "Look at the notes" {
		t.Fatalf("not in the list after the restart: %+v", list)
	}
	p.conversation(f, "resume", list.Sessions[0].ID)
	f = p.until("the kept turn", complete)
	turn := f.Thread.Turns[0]
	if turn.Prompt != "Look at the notes" || said(f) != "All done." || turn.Model != "Opus" || turn.InputTokens != 900 || turn.OutputTokens != 40 {
		t.Fatalf("not the kept turn: %+v", turn)
	}
}

func TestQuestionIsAnswered(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p := visit(t, r)
	f := p.until("the engines", func(f frame) bool { return f.Conversation.Facts.Model.Current == "opus" })
	p.act(f, "say", map[string]any{"action": "say", "text": "Please ask"})
	f = p.until("the question", func(f frame) bool { return f.Decision != nil })
	no := f.Decision.Choices[1]
	if no.Label != "No" {
		t.Fatalf("not the choices: %+v", f.Decision)
	}
	p.act(f, "choice:"+no.ID+"/"+no.Value, map[string]any{"action": "decide", "choice": no.ID, "value": no.Value})
	f = p.until("the end of the reply", complete)
	if said(f) != "You chose n.All done." || f.Decision != nil {
		t.Fatalf("not the reply to the answer: %+v", f.Thread)
	}
}

// The terminal window itself is not started: the test calls what it calls.
func TestTerminalGoesOnInItsConversation(t *testing.T) {
	r, engine := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	ctx, needs := t.Context(), r.needsOfTerminal(nil)
	send := func(m terminal.Message) (reply, conversation string) {
		var last terminal.Event
		for e := range needs.Send(ctx, m) {
			switch last = e; e.Kind {
			case terminal.TextPiece:
				reply += e.Text
			case terminal.Question:
				if err := needs.AnswerIn(ctx, e.Conversation, e.QuestionID, e.Choices[0].ID); err != nil {
					t.Fatal(err)
				}
			}
		}
		if last.Kind != terminal.Finished || last.Facts.TokensIn != 900 {
			t.Fatalf("not finished: %+v", last)
		}
		return reply, last.Conversation
	}
	// Before the list of engines was read, the leading engine takes the message.
	got, id := send(terminal.Message{Text: "Please ask"})
	if got != "You chose y.All done." {
		t.Fatalf("not the reply: %q", got)
	}
	if o := <-engine.opened; o.Engine != "claude" {
		t.Fatalf("not the engine: %+v", o)
	}
	list, _, err := needs.Engines(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "Claude Code" || list[0].Usual != "opus" || list[0].Models[0].UsualEffort != "low" {
		t.Fatalf("not the engines: %+v %v", list, err)
	}
	send(terminal.Message{Text: "Go on", Conversation: id, Engine: "claude", Model: "opus", Effort: list[0].Models[0].Levels[1].ID})
	if o := <-engine.opened; o.Model != "opus" || o.Effort != "high" {
		t.Fatalf("not the choice: %+v", o)
	}
	// A permission mode goes to the open session. What the engine changes between two
	// messages is told with the next reply and stays with the conversation.
	send(terminal.Message{Text: "Go on", Conversation: id, Engine: "claude", Permission: "edits"})
	if now := engine.mode.Load(); now != "edits" || len(engine.opened) != 0 {
		t.Fatalf("the open session is in %v, %d were opened", now, len(engine.opened))
	}
	engine.mode.Store("plans")
	var told []string
	for e := range needs.Send(ctx, terminal.Message{Text: "Go on", Conversation: id}) {
		if e.Kind == terminal.PermissionChanged {
			told = append(told, e.Permission)
		}
	}
	if len(told) != 1 || told[0] != "plans" || len(list[0].Permissions) != 3 || list[0].UsualPermission != "asks" {
		t.Fatalf("not the engine's modes: %q %+v", told, list[0])
	}
	if past, err := needs.OpenConversation(ctx, id); err != nil || past[len(past)-2].Choice.Permission != "plans" {
		t.Fatalf("the mode is not kept: %+v %v", past, err)
	}
	send(terminal.Message{Text: "Another matter"})
	all, err := needs.Conversations(ctx, "")
	found, err2 := needs.Conversations(ctx, "go on")
	if err != nil || err2 != nil || len(all) != 2 || len(found) != 1 || found[0].Title != "Please ask" {
		t.Fatalf("not the conversations: %+v %+v %v %v", all, found, err, err2)
	}
	past, err := needs.OpenConversation(ctx, found[0].ID)
	if err != nil || len(past) != 8 || past[2].Text != "Go on" || len(past[3].Pieces) != 3 || past[3].Pieces[2].Text != "All done." || past[2].Choice.Effort != "high" {
		t.Fatalf("not the earlier conversation: %+v %v", past, err)
	}
	// The first reply has everything in the order it came, with the answer.
	pieces := past[1].Pieces
	if len(pieces) != 4 || pieces[0].Thought != "Hm" || pieces[1].Activity == nil || pieces[2].Question == nil || pieces[3].Text != "You chose y.All done." ||
		*pieces[2].Question != (terminal.PastQuestion{Text: "Change it?", Answer: "Yes"}) {
		t.Fatalf("not in the order it came: %+v", pieces)
	}
}

// What was set is what a new conversation starts with, and the engine gets the
// two tool servers, which work on what this Marshal keeps.
func TestSettingsAndToolsReachTheEngine(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, engine := begin(t, folder, state)
	defer func() { r.close() }()
	ctx := t.Context()
	for _, name := range []string{"Claude Code", "Opus", "High"} {
		groups, err := r.settings.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.settings.Set(ctx, "start", optionNamed(groups, name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// The Web window asks for the start when it opens its empty conversation.
	r.close()
	r, engine = begin(t, folder, state)

	p := visit(t, r)
	f := p.until("the engines", func(f frame) bool { return f.Conversation.Facts.Model.Current == "opus" })
	for i, text := range []string{"Begin", "Go on"} {
		p.act(f, "say", map[string]any{"action": "say", "text": text})
		f = p.until("the end of the reply", func(f frame) bool {
			return len(f.Thread.Turns) == i+1 && f.Thread.Turns[i].State == "complete"
		})
	}
	o := <-engine.opened
	if o.Engine != "claude" || o.Model != "opus" || o.Effort != "high" {
		t.Fatalf("not what was set: %+v", o)
	}
	if len(engine.opened) != 0 {
		t.Fatalf("the second message opened another session: %+v", <-engine.opened)
	}
	if _, choice, err := r.needsOfTerminal(nil).Engines(ctx); err != nil || choice != (terminal.Choice{EngineID: "claude", ModelID: "opus", Effort: "high"}) {
		t.Fatalf("not what the terminal window begins with: %+v %v", choice, err)
	}

	if len(o.Tools) != 3 || o.Tools[0].Name != "marshal-memory" || o.Tools[1].Name != "marshal-lookup" || o.Tools[2].Name != "marshal-work" {
		t.Fatalf("not the tool servers: %+v", o.Tools)
	}
	for _, variable := range o.Tools[0].Env {
		name, value, _ := strings.Cut(variable, "=")
		t.Setenv(name, value)
	}
	ask := func(server engines.ToolServer, method, params string) string {
		t.Helper()
		var out bytes.Buffer
		asked, err := serveTools(server.Args, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+"}\n"), &out)
		if !asked || err != nil || strings.Contains(out.String(), `"error"`) {
			t.Fatalf("%s: %v %v %s", server.Name, asked, err, out.String())
		}
		return out.String()
	}
	ask(o.Tools[0], "tools/call", `{"name":"memory_remember","arguments":{"title":"Deploy on Mondays","body":"The user wants it so.","kind":"decision"}}`)
	waiting, err := r.memory.Waiting()
	if err != nil || len(waiting) != 1 || waiting[0].Title != "Deploy on Mondays" {
		t.Fatalf("the proposal does not wait here: %+v %v", waiting, err)
	}
	if err := r.memory.ChooseSeen(waiting[0].ID, "keep", waiting[0].Changed); err != nil {
		t.Fatal(err)
	}
	if got := ask(o.Tools[0], "tools/call", `{"name":"memory_recall","arguments":{"question":"When do we deploy?"}}`); !strings.Contains(got, "Deploy on Mondays") {
		t.Fatalf("not recalled: %s", got)
	}
	if got := ask(o.Tools[1], "tools/list", `{}`); !strings.Contains(got, "find_symbol") {
		t.Fatalf("not the lookup tools: %s", got)
	}
	if got := ask(o.Tools[2], "tools/list", `{}`); !strings.Contains(got, "work_status") {
		t.Fatalf("not the tools that order work: %s", got)
	}
	if got := ask(o.Tools[2], "tools/call", `{"name":"work_status","arguments":{}}`); strings.Contains(got, `"isError":true`) {
		t.Fatalf("the chat cannot see the work: %s", got)
	}
	if of := r.workTools(folder); slices.ContainsFunc(of, func(s engines.ToolServer) bool { return s.Name == "marshal-work" }) {
		t.Fatalf("a worker could order work: %+v", of)
	}
}

func optionNamed(groups []settings.Group, name string) string {
	for _, g := range groups {
		for _, s := range g.Settings {
			for _, part := range s.Parts {
				for _, o := range part.Options {
					if s.ID == "start" && o.Name == name {
						return o.ID
					}
				}
			}
		}
	}
	return ""
}
