package marshal

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// Clicks on what has changed meanwhile, and small things that both windows must do alike.

// remarks are the lines that the page draws below each message of the open conversation.
func remarks(f frame) (all [][]string) {
	var d struct {
		Thread struct{ Turns []struct{ After []string } }
	}
	_ = json.Unmarshal([]byte(f.raw), &d)
	for _, turn := range d.Thread.Turns {
		all = append(all, turn.After)
	}
	return all
}

// A merge is one lasting line in the conversation from which it was accepted. Both
// windows show it at once, also the one in which nobody clicked.
func TestMergeIsALineInItsConversation(t *testing.T) {
	for _, from := range []string{"page", "terminal"} {
		t.Run(from, func(t *testing.T) {
			w := plant(t, tangled)
			w.say("Hello")
			w.p.until("the reply", ended(1))
			all, err := w.r.conversation.Conversations()
			if err != nil || len(all) != 1 {
				t.Fatalf("%+v %v", all, err)
			}
			w.p.do("work", "build", map[string]any{"text": "Add a greeting"})
			k := w.run("the work", "greeting", finished)
			news := w.r.needsOfTerminal(nil).News(t.Context())
			accept := func() {
				t.Helper()
				if from == "page" {
					w.p.ask("/api/do", map[string]any{"section": "work", "action": "accept", "id": k.ID, "decision": k.Decision, "conversation": all[0].ID})
				} else {
					_, _ = w.r.needsOfTerminal(nil).Work.Accept(t.Context(), k.ID, k.Decision, all[0].ID)
				}
			}
			line := "The work of “" + k.Task.Title + "” was accepted into main."
			once := func(f frame) bool {
				below := remarks(f)
				return len(below) == 1 && slices.Equal(below[0], []string{line})
			}
			holds := func(when string) {
				t.Helper()
				past, err := w.r.needsOfTerminal(nil).OpenConversation(t.Context(), all[0].ID)
				if err != nil || len(past) != 2 || len(past[0].After) != 0 || !slices.Equal(past[1].After, []string{line}) {
					t.Fatalf("%s, in the terminal: %+v %v", when, past, err)
				}
			}
			accept()
			holds("after the merge")
			for n := next(t, news); n.Kind != terminal.Remarked; n = next(t, news) {
			}
			w.p.shows("the line below the message", once)
			w.run("the merged work", "greeting", func(k web.Run) bool { return k.State == web.RunAccepted })
			accept() // it is merged already
			holds("after a second click")
			w.restart()
			accept()
			holds("after a restart")
			f := w.p.shows("the page", func(f frame) bool { return f.Conversation.ID != "" })
			w.p.conversation(f, "resume", all[0].ID)
			w.p.shows("the line after a restart", once)
		})
	}
}

// A folder without a repository, on a computer where Git knows nobody: one click gives the
// name and prepares the folder. Both windows have two fields, the terminal two names to choose too.
func TestNameForGitIsOneClick(t *testing.T) {
	for _, from := range []string{"page", "terminal", "terminal, written"} {
		t.Run(from, func(t *testing.T) {
			git, folder := gitHere(t), t.TempDir()
			r, _ := begin(t, folder, t.TempDir())
			defer r.close()
			onlyGit(t, git)
			nobody(t)
			window := r.needsOfTerminal(nil).Work
			want := "Ann Smith <ann@example.org>"
			if from == "page" {
				p := visit(t, r)
				var offer struct{ Button, Does string }
				p.do("work", "reload", map[string]any{})
				p.until("the offer with two fields", func(f frame) bool {
					var d struct {
						Places struct {
							Work struct {
								Functions []struct {
									Prepare *struct {
										Button, Does  string
										NeedsIdentity bool
									}
								}
							}
						}
					}
					_ = json.Unmarshal([]byte(f.raw), &d)
					for _, one := range d.Places.Work.Functions {
						if one.Prepare != nil && one.Prepare.NeedsIdentity {
							offer.Button, offer.Does = one.Prepare.Button, one.Prepare.Does
							return true
						}
					}
					return false
				})
				p.do("work", "prepareAs", map[string]any{"id": offer.Button, "text": offer.Does, "name": "Ann Smith", "email": "ann@example.org"})
			} else if from == "terminal, written" {
				if all := window.Functions(t.Context()); !slices.ContainsFunc(all, func(f terminal.Function) bool { return f.NeedsIdentity && f.Prepare != nil }) {
					t.Fatalf("no name is asked for: %+v", all)
				}
				if err := window.PrepareWithIdentity(t.Context(), "Ann Smith", "ann@example.org"); err != nil {
					t.Fatal(err)
				}
			} else {
				all := window.Functions(t.Context())
				at := slices.IndexFunc(all, func(f terminal.Function) bool { return len(f.GitNames) > 0 })
				if at < 0 {
					t.Fatalf("no name is offered: %+v", all)
				}
				name := all[at].GitNames[len(all[at].GitNames)-1]
				if want = name.Label; !strings.HasSuffix(want, "@localhost>") {
					t.Fatalf("not a name of this computer: %+v", all[at].GitNames)
				}
				if err := window.PrepareAs(t.Context(), "another"); err == nil {
					t.Fatal("a name that was not offered was taken")
				}
				if err := window.PrepareAs(t.Context(), name.ID); err != nil {
					t.Fatal(err)
				}
			}
			o := oldProject{t: t, git: git, folder: folder}
			if got := strings.TrimSpace(o.says("log", "-1", "--format=%an <%ae>")); got != want {
				t.Errorf("the commit is by %q instead of %q", got, want)
			}
			if got, err := os.ReadFile(os.Getenv("GIT_CONFIG_GLOBAL")); err != nil || strings.Contains(string(got), "name") {
				t.Errorf("the settings of Git for the whole computer were changed: %s %v", got, err)
			}
			if all := window.Functions(t.Context()); slices.ContainsFunc(all, func(f terminal.Function) bool { return f.Prepare != nil }) {
				t.Errorf("still not prepared: %+v", all)
			}
		})
	}
}

// The card that asks whether a worker may start has its engine, model, effort and mode in the
// terminal too, and one click takes others.
func TestStartCardInTheTerminal(t *testing.T) {
	r, e := orders(t)
	defer r.close()
	p := visit(t, r)
	f := p.until("the played engine", func(f frame) bool { return usesModel("large")(f) && f.Conversation.Facts.Mode.Current == "careful" })
	had := len(e.workers(r.opened.Folder))
	p.say(f, "builder")
	job, question, _ := p.card()
	_ = question
	window := r.needsOfTerminal(nil).Work
	jobs := window.Jobs()
	if len(jobs) != 1 || jobs[0].Asks == "" {
		t.Fatalf("%+v for %q", jobs, job)
	}
	events, runs := window.Watch(t.Context(), jobs[0].Run)
	if !runs {
		t.Fatal("it cannot be followed")
	}
	var card terminal.Event
	for card = range events {
		if card.Kind == terminal.Question {
			break
		}
	}
	if card.StartID == "" || card.StartWith != (terminal.Choice{EngineID: "played", ModelID: "large", Effort: "high", Permission: "careful"}) {
		t.Fatalf("the card has %+v", card)
	}
	if err := window.AnswerJobWith(card.Job, card.QuestionID, card.StartID, terminal.Choice{EngineID: "played", ModelID: "middle", Effort: "low", Permission: "free"}); err != nil {
		t.Fatal(err)
	}
	soonTrue(t, "the worker", func() bool { return len(e.workers(r.opened.Folder)) > had })
	if o := e.workers(r.opened.Folder)[had]; o.Model != "middle" || o.Effort != "low" || o.Mode != "free" {
		t.Fatalf("not as it was chosen: %+v", o)
	}
}

// A list of tasks that another window has changed is not written over, in both directions.
func TestStaleTaskListIsRefused(t *testing.T) {
	w := plant(t, tangled)
	window := w.r.needsOfTerminal(nil).Work
	_, first, err := window.TasksText()
	if err != nil {
		t.Fatal(err)
	}
	const mine, theirs = "Task: Mine\nDo: This\n", "Task: Theirs\nDo: That\n"
	page := func(text, revision string) map[string]any {
		return w.p.ask("/api/do", map[string]any{"section": "work", "action": "text", "text": text, "revision": revision})
	}
	if got := page(mine, first); got["status"] != "done" {
		t.Fatalf("%v", got)
	}
	if _, err := window.SaveTasks(theirs, first); err == nil {
		t.Fatal("the terminal wrote over the page")
	}
	text, second, err := window.TasksText()
	if err != nil || !strings.Contains(text, "Mine") || strings.Contains(text, "Theirs") {
		t.Fatalf("%q %v", text, err)
	}
	if _, err := window.SaveTasks(theirs, second); err != nil {
		t.Fatal(err)
	}
	if got := page(mine, second); got["status"] != "refused" || got["text"] == "" {
		t.Fatalf("the page wrote over the terminal: %v", got)
	}
	if text, _, err = window.TasksText(); err != nil || !strings.Contains(text, "Theirs") || strings.Contains(text, "Mine") {
		t.Fatalf("%q %v", text, err)
	}
}

// waits gives the messages that wait, as the page shows them.
func waitsShown(f frame) (all []struct {
	ID, Text, State string
	Revision        int64
	Held            bool
}) {
	var d struct {
		Conversation struct {
			Queue []struct {
				ID, Text, State string
				Revision        int64
				Held            bool
			}
		}
	}
	_ = json.Unmarshal([]byte(f.raw), &d)
	return d.Conversation.Queue
}

// lossy does not say whether added words reached it.
type lossy struct {
	*duo
	added atomic.Int64
}

func (l *lossy) Add(context.Context, engines.Session, engines.Message) *engines.Failure {
	l.added.Add(1)
	return &engines.Failure{Text: "No answer.", Uncertain: true}
}

func (l *lossy) Chosen(s engines.Session) (model, effort string) {
	o := l.of(s).order
	return o.Model, o.Effort
}

// A message that waits is changed in one window only as that window showed it. One of which
// the engine did not say whether it has it stays, held, and is never sent again by itself.
func TestWaitingMessages(t *testing.T) {
	alone(t)
	e := &lossy{duo: &duo{playedEngine: &playedEngine{Head: engines.New()}}}
	r := beginWith(t, e, t.TempDir(), t.TempDir())
	defer r.close()
	p, _ := startPage(t, r)
	f := p.shows("the permissions in Settings", func(f frame) bool { return f.has("permissions", "Edits") })
	p.do("settings", "set", map[string]any{"id": "permissions", "option": f.partOption(t, "permissions", "Claude Code", "Edits")})
	p.say(f, "First wait")
	f = p.until("the first words", func(f frame) bool { return len(f.Thread.Turns) == 1 && f.Thread.Turns[0].State == "streaming" }) // before them a second message can be refused
	p.say(f, "The second")
	f = p.until("the waiting message", func(f frame) bool { return len(waitsShown(f)) == 1 })
	list, err := r.conversation.Conversations()
	if err != nil || len(list) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	id, queue := list[0].ID, r.needsOfTerminal(nil).Queue
	shown := waitsShown(f)[0]
	change := func(revision int64, text string) map[string]any {
		return p.ask("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "edit", "message": shown.ID, "revision": revision, "text": text, "request": fmt.Sprint("edit", presses.Add(1))})
	}
	if err := queue.Change(t.Context(), id, shown.ID, "The second", "From the terminal"); err != nil {
		t.Fatal(err)
	}
	if got := change(shown.Revision, "From the page"); got["status"] == "done" {
		t.Fatalf("an old page wrote over it: %v", got)
	}
	f = p.shows("the text of the terminal", func(f frame) bool { all := waitsShown(f); return len(all) == 1 && all[0].Text == "From the terminal" })
	if got := change(waitsShown(f)[0].Revision, "From the page"); got["status"] != "done" {
		t.Fatalf("%v", got)
	}
	if err := queue.Change(t.Context(), id, shown.ID, "From the terminal", "Old"); err == nil {
		t.Fatal("an old terminal wrote over it")
	}

	if err := queue.SendNow(t.Context(), id, shown.ID); err == nil || !strings.Contains(err.Error(), "It is not known whether the engine got this message.") {
		t.Fatalf("%v", err)
	}
	f = p.shows("that it is held", func(f frame) bool { all := waitsShown(f); return len(all) == 1 && all[0].Held })
	e.Cancel(e.sessions("claude")[0].key) // the reply ends
	p.until("the end of the reply", func(f frame) bool { return strings.Contains(f.raw, `"run":"ready"`) })
	all, err := queue.List(t.Context(), id)
	if err != nil || len(all) != 1 || !all[0].Held || all[0].Text != "From the page" || e.added.Load() != 1 || e.count("claude") != 1 {
		t.Fatalf("%+v %v, tried %d times, %d messages", all, err, e.added.Load(), e.count("claude"))
	}
}

// A page that slept while Marshal started anew is told so, and nobody else is; a page that is
// open when Marshal is closed hears that it is closed.
func TestOldPageHearsWhatHappened(t *testing.T) {
	starts := living(t, t.TempDir(), t.TempDir())
	r := next(t, starts)
	p, _ := startPage(t, r)
	p.do("copies", "save", map[string]any{})
	all, _, err := r.opened.Copies()
	if err != nil || len(all) != 1 {
		t.Fatalf("%+v %v", all, err)
	}
	p.do("copies", "restore", map[string]any{"id": all[0].ID})
	old := p.bearer
	r = next(t, starts)
	fresh := visit(t, r)
	for _, bearer := range []string{old, "somebody"} {
		q, _ := http.NewRequest("GET", fresh.base+"/api/events", nil)
		q.Header.Set("Authorization", "Bearer "+bearer)
		reply, err := fresh.client().Do(q)
		if err != nil {
			t.Fatal(err)
		}
		reply.Body.Close()
		if reply.StatusCode != 401 || (reply.Header.Get("X-Marshal-Restart") == "1") != (bearer == old) {
			t.Errorf("%d %v", reply.StatusCode, reply.Header)
		}
	}
	for f := range p.frames {
		if strings.Contains(f.raw, `"closing":true`) {
			t.Fatal("a restart was called the end")
		}
	}
	fresh.shows("the page", func(f frame) bool { return f.Conversation.ID != "" })
	r.leave()
	fresh.until("that Marshal is closed", rawHas(`"closing":true`))
}

// The contact goes with a report from both windows, and only where the user wrote one.
func TestContactInAReport(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, _ := startPage(t, r)
	got := p.ask("/api/do", map[string]any{"section": "install", "action": "prepare", "words": "The list jumps", "contact": "ann@example.org"})
	if text := fmt.Sprint(got["report"]); !strings.Contains(text, "ann@example.org") {
		t.Errorf("not on the page: %s", text)
	}
	window := r.needsOfTerminal(nil).Install
	with, err := window.PrepareReport("The list jumps", "ann@example.org")
	without, bad := window.PrepareReport("The list jumps", "")
	if err != nil || bad != nil || !strings.Contains(fmt.Sprint(with.Fields), "ann@example.org") || strings.Contains(fmt.Sprint(without.Fields), "ann@example.org") {
		t.Errorf("in the terminal: %+v %v %+v %v", with, err, without, bad)
	}
}

// Beside the box stand the limits of the model that the page names.
func TestLimitsOfTheChosenModel(t *testing.T) {
	alone(t)
	r := beginWith(t, grouped{twoEngines{&playedEngine{Head: engines.New(), opened: make(chan engines.Order, 9)}}}, t.TempDir(), t.TempDir())
	defer r.close()
	for model, group := range map[string]string{"gemini-4-neon-high": "Gemini 5h", "claude-opus-5-6": "Claude and GPT wk", "gpt-oss-120b": "Claude and GPT wk"} {
		all, err := r.needsOfWeb().Limits.LimitsFor(t.Context(), "agy", model)
		at := slices.IndexFunc(all, func(a web.Account) bool { return a.Engine == "agy" })
		if err != nil || at < 0 {
			t.Fatalf("%+v %v", all, err)
		}
		for _, s := range all[at].Spans {
			if counts := s.Model == ""; counts != (s.Name == group) {
				t.Errorf("%s: %+v", model, all[at].Spans)
			}
		}
	}
}

// Two Marshals, each in a project of its own, change the settings of the engines at the same
// time. They are one record for the whole computer, and no change is lost.
func TestTwoMarshalsChangeTheSettings(t *testing.T) {
	state := t.TempDir()
	first, _ := beginDuo(t, t.TempDir(), state)
	defer first.close()
	h := newHeads()
	h.engines = &duo{playedEngine: &playedEngine{Head: engines.New()}}
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := open(h, folder, state, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer second.close()
	for n := range 12 {
		var both sync.WaitGroup
		for engine, r := range map[string]*root{"claude": first, "codex": second} {
			both.Go(func() {
				if err := r.settings.Set(t.Context(), "workers-of-engine", fmt.Sprintf("workers-of-engine/%s/%d", engine, n%3+1)); err != nil {
					t.Error(err)
				}
			})
		}
		both.Wait()
		for _, r := range []*root{first, second} {
			now, err := r.settings.Values()
			if err != nil || now.Workers.OfEngine["claude"] != n%3+1 || now.Workers.OfEngine["codex"] != n%3+1 {
				t.Fatalf("round %d: %+v %v", n, now.Workers, err)
			}
		}
	}
}

// A new conversation takes the account of Settings and says so from its first message on: the
// next one goes to the same session. An open conversation stays with its own account.
func TestAccountOfSettingsIsUsed(t *testing.T) {
	alone(t)
	e := &twoAccounts{duo: &duo{playedEngine: &playedEngine{Head: engines.New()}}}
	r := beginWith(t, e, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	choose := func(address string) {
		t.Helper()
		f := p.shows("both accounts in Settings", func(f frame) bool { return f.has("accounts", address) })
		p.do("settings", "set", map[string]any{"id": "accounts", "option": f.partOption(t, "accounts", "Claude Code", address)})
	}
	choose("b…@example.org")
	var session engines.Session
	for turn, words := range []string{"One", "Two", "Three"} {
		p.say(f, words)
		f = p.until("the reply", ended(turn+1))
		got := e.last(t, "claude")
		if session == "" {
			session = got.key
		}
		if got.order.Account != secondHome.ID || got.key != session {
			t.Fatalf("%s: %q with %+v", words, got.key, got.order)
		}
		if words == "Two" {
			choose("a…@example.org")
		}
	}
	p.conversation(f, "new", "")
	f = p.until("a new conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 })
	p.say(f, "Four")
	p.until("the reply", ended(1))
	if o := e.last(t, "claude").order; o.Account != "claude" {
		t.Fatalf("%+v", o)
	}
}

type twoAccounts struct{ *duo }

func (a *twoAccounts) Accounts() []engines.Account {
	return []engines.Account{{Engine: "claude", ID: "claude", Title: "Claude Code", Name: "~/.claude", Email: "a…@example.org", Usual: true, SignIn: engines.SignedIn}, secondHome}
}

// A worker whose account went away: the stream of the terminal says so, for the line at the
// top of the window.
func TestLostAccountIsToldToTheTerminal(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, _ := beginGone(t, folder)
	defer r.close()
	repository(t, git, folder)
	var last terminal.Event
	for last = range r.needsOfTerminal(nil).Work.Build(t.Context(), terminal.Task{Title: "Make made.txt", Do: "Make made.txt"}, terminal.Choice{}) {
	}
	if last.Kind != terminal.Failed || !last.AccountGone {
		t.Fatalf("%+v", last)
	}
	if all, err := r.work.Runs(); err != nil || len(all) != 1 || !all[0].AccountGone || all[0].State != work.RunFailed {
		t.Fatalf("%+v %v", all, err)
	}
}

// toolsOf are the names of what the server of a session offers now, as an engine asks for them.
func (w *wood) toolsOf(server string) string {
	w.Helper()
	all := w.askTools(server, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if !strings.Contains(all, "project_map") {
		w.Fatalf("no answer: %s", all)
	}
	return all
}

// askTools sends one request to the server of a session, as its engine does.
func (w *wood) askTools(server, request string) string {
	w.Helper()
	w.heard.mu.Lock()
	at := slices.IndexFunc(w.heard.orders, func(o engines.Order) bool {
		return o.Folder == w.r.opened.Folder && slices.ContainsFunc(o.Tools, func(t engines.ToolServer) bool { return t.Name == server })
	})
	if at < 0 {
		w.Fatalf("no session has %s", server)
	}
	tools := w.heard.orders[at].Tools
	args := tools[slices.IndexFunc(tools, func(t engines.ToolServer) bool { return t.Name == server })].Args
	w.heard.mu.Unlock()
	asks := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" + request + "\n"
	var out strings.Builder
	if _, err := serveTools(args, strings.NewReader(asks), &out); err != nil {
		w.Fatal(err)
	}
	return out.String()
}

// The offer to study a project stays until it is answered, also over a restart. The tools
// about branches are only there while the project is kept as a tree, and the terminal hears
// at once what was chosen on the page.
func TestTreeToolsOnlyInATree(t *testing.T) {
	w := plant(t, tangled)
	w.say("Hello")
	w.p.until("the reply", ended(1))
	names := []string{"tree_find", "tree_card", "tree_branch", "tree_grow"}
	has := func(when string, want bool) {
		t.Helper()
		all := w.toolsOf("marshal-lookup")
		for _, name := range names {
			if strings.Contains(all, `"`+name+`"`) != want {
				t.Errorf("%s: %s is there: %v", when, name, !want)
			}
		}
	}
	has("before a study", false)
	w.tree("the offer", func(s web.TreeState) bool { return s.Offer.Show })
	w.restart()
	w.tree("the offer after a restart", func(s web.TreeState) bool { return s.Offer.Show })
	if s, err := w.r.needsOfTerminal(nil).Tree.Open(t.Context()); err != nil || !s.Offer.Show {
		t.Fatalf("not in the terminal: %+v %v", s, err)
	}
	w.p.conversation(w.p.last, "new", "")
	w.say("Hello again")
	w.p.until("the reply", ended(1))
	s := w.study()
	has("before the choice", false)

	glass := w.r.needsOfTerminal(nil)
	moves := glass.Changed(t.Context())
	choose := func(choice string, held bool) {
		t.Helper()
		w.click(s, "choose", map[string]any{"choice": choice})
		s = w.tree("the choice "+choice, func(s web.TreeState) bool { return s.Chosen == choice && s.CanGrow == held })
		for {
			next(t, moves)
			if now, err := glass.Tree.Open(t.Context()); err != nil || now.Choice == choice {
				break
			}
		}
		has(choice, held)
	}
	choose(s.Study.Proposal.Leave, false)
	choose(s.Study.Proposal.Choice, true)
}

// A project that began as a tree can be taken out of it: what is there stays, and later work
// is not held to any branch.
func TestPlannedTreeIsLeftAsItIs(t *testing.T) {
	w := plant(t, nil)
	w.say("Make a small shop")
	w.click(w.tree("the plan", func(s web.TreeState) bool { return s.Plan != nil }), "start", nil)
	if why := w.accept(w.run("the first work", "Keep customers", finished)); why != "" {
		t.Fatal(why)
	}
	plain, err := os.ReadFile("trees.play")
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "planned.play")
	if err := os.WriteFile(script, []byte(strings.NewReplacer(`["main.js"]`, `["TREE.md","go.mod","src/doc.go","src/main.go","src/node.json"]`, `["screens/"]`, `["src/accounts/"]`, `["lists/"]`, `["src/orders/"]`,
		`{"from":"start","to":"screens","label":"opens the shop"}`, ``).Replace(string(plain))), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MARSHAL_PLAYED_ENGINE", script)
	w.restart()
	s := w.study()
	if s.Study.Proposal.Leave != "Leave it as it is" {
		t.Fatalf("%+v", s.Study.Proposal)
	}
	w.click(s, "choose", map[string]any{"choice": s.Study.Proposal.Leave})
	w.tree("the choice", func(s web.TreeState) bool { return s.Chosen == "Leave it as it is" && !s.CanGrow })
	w.restart()
	w.tree("the choice after a restart", func(s web.TreeState) bool { return s.Chosen == "Leave it as it is" && !s.CanGrow && !s.Offer.Show })
	if !w.has("src/accounts/node.json") || !w.has("src/accounts/customers.go") {
		t.Fatal("what was there is gone")
	}
	w.p.do("work", "build", map[string]any{"text": "Add a greeting"})
	k := w.run("later work", "greeting", finished)
	if saved := w.r.runNamed(k.ID); k.Tree != nil || saved.Task.Head != "" {
		t.Fatalf("held to a tree: %+v %+v", k.Tree, saved.Task)
	}
	if why := w.accept(k); why != "" {
		t.Fatal(why)
	}
}

// lostAccount has two accounts, and a worker finds the one that was chosen gone.
type lostAccount struct{ engineBranch }

func (l lostAccount) Accounts() []engines.Account {
	return []engines.Account{{Engine: "played", ID: "played", Title: "Played", Name: "~/.one", Email: "a…@example.org", Usual: true, SignIn: engines.SignedIn},
		{Engine: "played", ID: "second", Title: "Played", Name: "~/.second", Email: "b…@example.org", SignIn: engines.SignedIn}}
}

func (l lostAccount) WithRoom(_, account string) []engines.Account {
	return slices.DeleteFunc(l.Accounts(), func(a engines.Account) bool { return a.ID == account })
}

func (l lostAccount) OpenTelling(ctx context.Context, o engines.Order, say func(string)) (engines.Session, *engines.Failure) {
	if user, _ := os.Getwd(); o.Folder != user {
		return "", &engines.Failure{Text: goneLine, AccountGone: true}
	}
	return l.engineBranch.OpenTelling(ctx, o, say)
}

// A worker that lost its account calls from the bar at the top of the terminal, whatever
// stands below it, and one click there shows the other account.
func TestLostAccountCallsFromTheTopBar(t *testing.T) {
	g, r, _ := inTerminalWith(t, t.TempDir(), t.TempDir(), func(e *engines.Head) engineBranch { return lostAccount{e} })
	g.sees("Ready")
	p := visit(t, r)
	p.until("the played engine", usesModel("large"))
	p.do("work", "build", map[string]any{"text": "Write a page", "engine": "played", "mode": "worker"})
	soonTrue(t, "the lost account", func() bool {
		all, _ := r.work.Runs()
		return len(all) == 1 && all[0].AccountGone
	})
	g.click("[ A worker needs another account ]")
	g.sees(", account ")
}
