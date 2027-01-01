package marshal

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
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

func (p *playedEngine) Check(_ context.Context, engine, _ string) (engines.Account, *engines.Failure) {
	for _, a := range p.Accounts() {
		if a.Engine == engine {
			return a, nil
		}
	}
	return engines.Account{}, &engines.Failure{Text: "It is not here."}
}

func (p *playedEngine) SignIn(ctx context.Context, engine, account string) (engines.Account, *engines.Failure) {
	return p.Check(ctx, engine, account)
}

func (p *playedEngine) Add(context.Context, engines.Session, engines.Message) *engines.Failure {
	return &engines.Failure{Text: "It takes nothing in between."}
}

func (p *playedEngine) EngineID(engines.Session) string { return "kept-1" }

func (p *playedEngine) EndLeftovers() int { return 0 }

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

func (p *playedEngine) Stop() { p.stopped = true }

// begin builds the real root with only the engines branch played.
func begin(t *testing.T, folder, state string) (*root, *playedEngine) {
	t.Helper()
	alone(t)
	played := &playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9), answers: make(chan string)}
	return beginWith(t, played, folder, state), played
}

// alone sees to it that nothing outside is started, not even git, and nobody's own
// history, settings or name in Git are read. It returns the only folder in which programs are looked for.
func alone(t *testing.T) (programs string) {
	t.Helper()
	programs = t.TempDir()
	t.Setenv("PATH", programs)
	t.Setenv("MARSHAL_NO_UPDATE_CHECK", "1")
	t.Setenv("MARSHAL_PLAYED_ENGINE", "")
	for _, home := range []string{"HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "XDG_DATA_HOME"} {
		t.Setenv(home, t.TempDir())
	}
	for _, home := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(home, "") // the folder is below HOME then
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	settingsOfGit(t, "")
	return programs
}

// settingsOfGit are all that Git finds of its settings outside of a repository. It may not
// guess a name from the account, so that a test which needs one fails on every computer.
func settingsOfGit(t *testing.T, more string) {
	t.Helper()
	if err := os.WriteFile(os.Getenv("GIT_CONFIG_GLOBAL"), []byte("[user]\n\tuseConfigOnly = true\n"+more), 0o600); err != nil {
		t.Fatal(err)
	}
}

// open is a first start.
func open(h *heads, folder, state string, port int) (*root, error) {
	return (program{state: state, port: port, ask: trustForTest}).openAfter(context.Background(), h, opening{folder: folder})
}

// beginWith opens a project that has code already: the first message in an empty folder is
// planned as a tree, see trees_test.go.
func beginWith(t *testing.T, engine engineBranch, folder, state string) *root {
	t.Helper()
	if all, err := os.ReadDir(folder); err == nil && len(all) == 0 {
		if err := os.WriteFile(filepath.Join(folder, "main.go"), []byte("package main\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return beginEmpty(t, engine, folder, state)
}

func beginEmpty(t *testing.T, engine engineBranch, folder, state string) *root {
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
	key          any          // what the browser keeps to open the page again
	browser      *http.Client // nil: one of its own from its first request on
	frames       chan frame
	last         frame // the last one that was taken from frames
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

// client is the browser of the page. Each page has its own: a Marshal that starts again has the
// address of the last one, and a connection that was kept from that one ends the first request.
func (p *page) client() *http.Client {
	if p.browser == nil {
		p.browser = &http.Client{Transport: &http.Transport{}}
		p.t.Cleanup(p.browser.CloseIdleConnections)
	}
	return p.browser
}

func (p *page) post(path string, body map[string]any) answer {
	p.t.Helper()
	data, _ := json.Marshal(body)
	q, _ := http.NewRequest("POST", p.base+path, bytes.NewReader(data))
	q.Header.Set("Authorization", "Bearer "+p.bearer)
	q.Header.Set("Origin", p.base)
	q.Header.Set("Content-Type", "application/json")
	reply, err := p.client().Do(q)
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

// presses gives every press a name of its own, as the page does.
var presses atomic.Int64

func (p *page) conversation(f frame, action, target string) answer {
	p.t.Helper()
	return p.post("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": action, "target": target, "request": fmt.Sprint(action, presses.Add(1))})
}

func (p *page) act(f frame, button string, body map[string]any) {
	p.t.Helper()
	body["card"], body["token"] = f.Act.Card, f.Act.Tokens[button]
	p.post("/api/act", body)
}

// do is one press in a section.
func (p *page) do(section, action string, body map[string]any) {
	p.t.Helper()
	if run, is := body["id"].(string); is && section == "work" && slices.Contains([]string{"goon", "accept", "decline", "reopen"}, action) {
		p.buttonsOn(run)
	}
	body["section"], body["action"] = section, action
	p.post("/api/do", body)
}

// buttonsOn waits until the page takes a click on work that is over. Its buttons are off while its
// worker is still ending, and on a busy disk that can take a moment.
func (p *page) buttonsOn(run string) {
	p.t.Helper()
	soonTrue(p.t, "the buttons of the work", func() bool {
		var d struct {
			Places struct {
				Work struct {
					Runs []struct {
						ID   string
						Busy bool
					}
				}
			}
		}
		if err := json.Unmarshal([]byte(p.get("/api/board")), &d); err != nil {
			p.t.Fatal(err)
		}
		for _, r := range d.Places.Work.Runs {
			if r.ID == run {
				return !r.Busy
			}
		}
		return true // the page does not name it, and says so itself when it is pressed
	})
}

// shows waits for what the page may show already in the last frame. It is for what comes
// from the same cause as what was waited for before: a frame comes only when something is new,
// and one can bring both. After something new is done, use until.
func (p *page) shows(what string, ok func(frame) bool) frame {
	p.t.Helper()
	if p.last.raw != "" && ok(p.last) {
		return p.last
	}
	return p.until(what, ok)
}

// until waits for a frame that was not taken yet.
func (p *page) until(what string, ok func(frame) bool) frame {
	p.t.Helper()
	end, last := time.After(patience), frame{}
	for {
		select {
		case f, open := <-p.frames:
			if !open {
				p.t.Fatalf("the stream ended before: %s", what)
			}
			last, p.last = f, f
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
	return visitWith(t, link, nil)
}

func visitWith(t *testing.T, link string, browser *http.Client) *page {
	t.Helper()
	base, secret, _ := strings.Cut(link, "/?t=")
	p := &page{t: t, base: base, bearer: secret, browser: browser, frames: make(chan frame, 256)}
	session := p.post("/api/session", nil)
	p.bearer, p.key = session.Session, session.Again
	q, _ := http.NewRequest("GET", base+"/api/events", nil)
	q.Header.Set("Authorization", "Bearer "+p.bearer)
	stream, err := p.client().Do(q)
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
	o := <-engine.opened
	if o.Model != "opus" || o.Effort != "high" {
		t.Fatalf("not the choice: %+v", o)
	}
	// A permission mode goes to the open session. What the engine changes between two
	// messages is told at once and stays with the conversation.
	send(terminal.Message{Text: "Go on", Conversation: id, Engine: "claude", Permission: "edits"})
	if now := engine.mode.Load(); now != "edits" || len(engine.opened) != 0 {
		t.Fatalf("the open session is in %v, %d were opened", now, len(engine.opened))
	}
	news := needs.News(ctx)
	engine.mode.Store("plans")
	o.ModesChanged(playedModes("plans"))
	told := next(t, news)
	for told.Kind != terminal.PermissionMoved {
		told = next(t, news)
	}
	send(terminal.Message{Text: "Go on", Conversation: id})
	if now := engine.mode.Load(); now != "plans" || told.Permission != "plans" || len(list[0].Permissions) != 3 || list[0].UsualPermission != "asks" {
		t.Fatalf("not the engine's modes: %v %+v %+v", now, told, list[0])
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

// ask posts what may be refused, and gives the whole answer.
func (p *page) ask(path string, body map[string]any) map[string]any {
	p.t.Helper()
	data, _ := json.Marshal(body)
	q, _ := http.NewRequest("POST", p.base+path, bytes.NewReader(data))
	q.Header.Set("Authorization", "Bearer "+p.bearer)
	q.Header.Set("Origin", p.base)
	q.Header.Set("Content-Type", "application/json")
	reply, err := p.client().Do(q)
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

func texts(list any) []string {
	var out []string
	all, _ := list.([]any)
	for _, one := range all {
		s, _ := one.(string)
		out = append(out, s)
	}
	return out
}

// walk writes the script of the played engine with one thing changed.
func walk(t *testing.T, old, new string) string {
	t.Helper()
	plain, err := os.ReadFile("../engines/played/walk.play")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(plain), old) != 1 {
		t.Fatalf("not once in the script: %q", old)
	}
	script := filepath.Join(t.TempDir(), "changed.play")
	if err := os.WriteFile(script, []byte(strings.Replace(string(plain), old, new, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	return script
}

// The temporary folders of the tests are made in one of their own, because a start of Marshal
// clears what a killed one left there. Its path is short, as that of a socket has to be. It is
// not in /tmp, where the sandbox of another program can put an empty .git for a moment.
func TestMain(m *testing.M) {
	folder, err := os.MkdirTemp("/var/tmp", "mr-")
	if err != nil {
		panic(err)
	}
	os.Setenv("TMPDIR", folder)
	code := m.Run()
	os.RemoveAll(folder)
	os.Exit(code)
}

// decide presses the choice with that label on the question of the page.
func (p *page) decide(f frame, label, words string) {
	p.t.Helper()
	for _, c := range f.Decision.Choices {
		if strings.HasPrefix(c.Label, label) {
			p.act(f, "choice:"+c.ID+"/"+c.Value, map[string]any{"action": "decide", "choice": c.ID, "value": c.Value, "text": words})
			return
		}
	}
	p.t.Fatalf("no choice %q: %+v", label, f.Decision)
}

func asks(f frame) bool { return f.Decision != nil }

// version is the version of a run that the page shows now. It goes with a click on its result.
func (p *page) version(run string) string {
	p.t.Helper()
	var d struct {
		Places struct {
			Work struct {
				Runs []struct{ ID, Decision string }
			}
		}
	}
	if err := json.Unmarshal([]byte(p.get("/api/board")), &d); err != nil {
		p.t.Fatal(err)
	}
	for _, k := range d.Places.Work.Runs {
		if k.ID == run {
			return k.Decision
		}
	}
	return ""
}

// versionIn is the same in the terminal window.
func versionIn(t *testing.T, w terminal.Work, run string) string {
	t.Helper()
	all, err := w.Runs()
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range all {
		if k.ID == run {
			return k.Decision
		}
	}
	return ""
}

// get reads what the page reads beside its stream.
func (p *page) get(path string) string {
	p.t.Helper()
	q, _ := http.NewRequest("GET", p.base+path, nil)
	q.Header.Set("Authorization", "Bearer "+p.bearer)
	reply, err := p.client().Do(q)
	if err != nil {
		p.t.Fatal(err)
	}
	defer reply.Body.Close()
	body, _ := io.ReadAll(reply.Body)
	return string(body)
}

func (p *page) say(f frame, text string) {
	p.t.Helper()
	p.act(f, "say", map[string]any{"action": "say", "text": text})
}

// ended is a conversation with so many turns, the last of which is complete.
func ended(turns int) func(frame) bool {
	return func(f frame) bool {
		return len(f.Thread.Turns) == turns && f.Thread.Turns[turns-1].State == "complete"
	}
}

// next does not wait for ever.
func next[A any](t *testing.T, from <-chan A) A {
	t.Helper()
	select {
	case a := <-from:
		return a
	case <-time.After(patience):
		t.Fatal("it never came")
		panic("not reached")
	}
}

// repository makes the folder a project with one commit. From here on Git has a name for its
// commits, which is not one of this computer.
func repository(t *testing.T, git, folder string) {
	t.Helper()
	onlyGit(t, git)
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "Test")
		t.Setenv("GIT_"+who+"_EMAIL", "test@example.org")
	}
	if err := os.WriteFile(filepath.Join(folder, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Marshal tries with a file of a moment whether it can write in the folder.
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "--", ".", ":!.marshal-check-*"}, {"commit", "-q", "-m", "Begin"}} {
		cmd := exec.Command(git, args...)
		cmd.Dir = folder
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

// onlyGit lets Git be found and nothing else: in its own folder there can be a real engine, and
// npm, with which Marshal would install what that engine needs.
func onlyGit(t *testing.T, git string) {
	t.Helper()
	programs := t.TempDir()
	if err := os.Symlink(git, filepath.Join(programs, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", programs)
}

func gitHere(t *testing.T) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("there is no git here")
	}
	// On a Mac this one only looks for the real one at each start, which takes longer than most
	// of what the tests ask of it.
	const direct = "/Library/Developer/CommandLineTools/usr/bin/git"
	if _, err := os.Stat(direct); err == nil && git == "/usr/bin/git" {
		return direct
	}
	return git
}
