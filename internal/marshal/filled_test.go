package marshal

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// What the branches offer and a window asks for, through the requests of the Web page.

// decide presses the choice with that label on the question of the page.
func (p *page) decide(f frame, label, words string) {
	p.t.Helper()
	for _, c := range f.Decision.Choices {
		if strings.HasPrefix(c.Label, label) {
			p.act(f, "choice:"+c.ID+"/"+c.Value, map[string]any{"action": "decide", "choice": c.ID, "value": c.Value, "text": words,
				"cardRevision": f.Decision.Revision, "planDigest": ""})
			return
		}
	}
	p.t.Fatalf("no choice %q: %+v", label, f.Decision)
}

func asks(f frame) bool { return f.Decision != nil }

// get reads what the page reads beside its stream.
func (p *page) get(path string) string {
	p.t.Helper()
	q, _ := http.NewRequest("GET", p.base+path, nil)
	q.Header.Set("Authorization", "Bearer "+p.bearer)
	reply, err := http.DefaultClient.Do(q)
	if err != nil {
		p.t.Fatal(err)
	}
	defer reply.Body.Close()
	body, _ := io.ReadAll(reply.Body)
	return string(body)
}

// A message that is written during a reply waits, both windows show it, and it goes out
// by itself.
func TestMessageWaitsForTheReply(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Please ask")
	f = p.until("the question", asks)
	p.say(f, "Then the second")
	f = p.until("the waiting message", func(f frame) bool { return asks(f) && strings.Contains(f.raw, "Then the second") })
	list, err := r.conversation.Conversations()
	if err != nil || len(list) != 1 {
		t.Fatalf("not one conversation: %+v %v", list, err)
	}
	waits, err := r.needsOfTerminal(nil).Queue.List(t.Context(), list[0].ID)
	if err != nil || len(waits) != 1 || waits[0].Text != "Then the second" {
		t.Fatalf("the terminal window does not show it: %+v %v", waits, err)
	}
	p.decide(f, "Yes", "")
	f = p.until("both replies", ended(2))
	if f.Thread.Turns[1].Prompt != "Then the second" {
		t.Fatalf("not the waiting message: %+v", f.Thread)
	}
}

// Words that go with a No reach the engine.
func TestNoWithWords(t *testing.T) {
	r, engine := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Please ask")
	next(t, engine.got)
	p.decide(p.until("the question", asks), "No", "Use the other file")
	if m := next(t, engine.got); !strings.Contains(m.Text, "Use the other file") {
		t.Fatalf("the engine does not get the words: %q", m.Text)
	}
}

// A used up limit is a question, not a failure: with one click the message is tried again.
func TestLimitIsAQuestion(t *testing.T) {
	r, engine := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "This is too much")
	f = p.until("the question about the limit", asks)
	next(t, engine.got)
	var labels []string
	for _, c := range f.Decision.Choices {
		labels = append(labels, c.Label)
	}
	if len(labels) < 2 || strings.Contains(strings.Join(labels, "\n"), "Codex") {
		t.Fatalf("not the choices, Codex is not here: %q", labels)
	}
	p.decide(f, "Try again", "")
	f = p.until("the reply", complete)
	if said(f) != "All done." {
		t.Fatalf("not the reply: %+v", f.Thread)
	}
}

// After a restart the engine goes on with its own session, a pinned conversation is
// still the first, and what a command printed can be read.
func TestKeptOverARestart(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, engine := begin(t, folder, state)
	p, f := startPage(t, r)
	p.say(f, "The first matter")
	f = p.until("the reply", complete)
	if o := next(t, engine.opened); o.Resume != "" || o.Services {
		t.Fatalf("not a new session without the account's services: %+v", o)
	}
	first := p.conversation(f, "sessions", "").Sessions[0].ID
	p.post("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "pin", "target": first, "value": "on", "request": "pin"})
	p.conversation(f, "new", "")
	f = p.until("an empty conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 })
	next(t, engine.got)
	p.say(f, "The second matter")
	f = p.until("the reply", complete)
	if m := next(t, engine.got); !strings.Contains(m.Text, "The first matter") {
		t.Fatalf("a new conversation does not know the last one: %q", m.Text)
	}
	r.close()

	r, engine = begin(t, folder, state)
	defer r.close()
	p, f = startPage(t, r)
	list := p.conversation(f, "sessions", "").Sessions
	found, err := r.needsOfTerminal(nil).Conversations(t.Context(), "matter")
	if err != nil || len(found) != 2 || found[0].Pinned == found[1].Pinned {
		t.Fatalf("the found ones do not say which is pinned: %+v %v", found, err)
	}
	if len(list) != 2 || list[0].Title != "The first matter" || !list[0].Pinned || list[1].Pinned {
		t.Fatalf("the pinned one is not the first: %+v", list)
	}
	p.conversation(f, "resume", list[0].ID)
	f = p.until("the kept turn", complete)
	if first := f.Thread.Turns[0].Blocks[0]; first.Kind != "thought" || first.Text != "Hm" {
		t.Fatalf("what the engine thought is not kept: %+v", f.Thread.Turns[0].Blocks)
	}
	for _, b := range f.Thread.Turns[0].Blocks {
		if got := p.get("/api/conversation/output?conversation=" + f.Conversation.ID + "&block=" + b.ID); b.State != "" && b.Kind != "text" && b.Kind != "thought" && !strings.Contains(got, "three lines of notes") {
			t.Fatalf("not what it printed: %+v %s", b, got)
		}
	}
	p.say(f, "Go on")
	p.until("the reply", ended(2))
	if o := next(t, engine.opened); o.Resume != "kept-1" {
		t.Fatalf("the engine does not go on with its session: %+v", o)
	}
}

// Team has every engine, also one that is not here, and Limits what is left.
func TestTeamAndLimits(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p := visit(t, r)
	var team struct {
		Workers []struct {
			Provider  string
			Installed *bool
			SignedIn  bool
			LeftPct   int
			Facts     struct{ Account string }
		}
	}
	f := p.until("the engines and their limits", func(f frame) bool {
		_ = json.Unmarshal([]byte(f.raw), &team)
		return len(team.Workers) == 2 && team.Workers[1].LeftPct == 58
	})
	codex, claude := team.Workers[0], team.Workers[1]
	if codex.Provider != "codex" || codex.Installed == nil || *codex.Installed || !claude.SignedIn || claude.Facts.Account != "a…@example.org" {
		t.Fatalf("not how they stand: %s", f.raw)
	}
	p.do("team", "check", map[string]any{"engine": "claude"})
	states, err := r.needsOfTerminal(nil).EngineStates(t.Context())
	if err != nil || len(states) != 2 || states[0].Usable || !states[1].Usable || !strings.Contains(states[1].Account, "Max") {
		t.Fatalf("not how they stand in the terminal window: %+v %v", states, err)
	}
	limits, err := r.needsOfTerminal(nil).LimitList(t.Context())
	if err != nil || len(limits) != 1 || limits[0].Used != 42 || limits[0].Engine != "Claude Code" {
		t.Fatalf("not the limits of the terminal window: %+v %v", limits, err)
	}
}

// Choices on the Settings page that came later are obeyed.
func TestLaterSettingsCount(t *testing.T) {
	r, engine := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "The first matter")
	f = p.until("the reply", complete)
	next(t, engine.got)
	for id, option := range map[string]string{"memory": "off", "claude-services": "on", "movement": "off", "worker-minutes": f.option(t, "worker-minutes", "30 minutes")} {
		p.do("settings", "set", map[string]any{"id": id, "option": option})
	}
	next(t, engine.opened)
	p.conversation(f, "new", "")
	f = p.until("an empty conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 })
	p.say(f, "The second matter")
	p.until("the reply", complete)
	if m := next(t, engine.got); strings.Contains(m.Text, "The first matter") {
		t.Fatalf("it was told although Settings say no: %q", m.Text)
	}
	if o := next(t, engine.opened); !o.Services {
		t.Fatalf("without the services: %+v", o)
	}
	if look := <-r.needsOfTerminal(nil).Settings.Look(t.Context()); !look.Still {
		t.Fatalf("the terminal window still moves: %+v", look)
	}
	if rules := r.rulesOfWork(); rules.Minutes != 30 || rules.AtOnce != work.UsualRules().AtOnce {
		t.Fatalf("not the rules for workers: %+v", rules)
	}
	if past := r.settings.History(); len(past) != 4 || !strings.Contains(past[0].By, "Web window") {
		t.Fatalf("not in the history: %+v", past)
	}
}

// twoEngines has Codex on this computer too.
type twoEngines struct{ *playedEngine }

func (e twoEngines) Engines() []engines.Engine {
	all := e.playedEngine.Engines()
	all[0].Found = true
	return all
}

// An engine that is switched off opens for nobody, another one leads then, and it can be
// switched on again.
func TestSwitchedOffEngine(t *testing.T) {
	alone(t)
	r := beginWith(t, twoEngines{&playedEngine{Head: engines.New(), opened: make(chan engines.Order, 9)}}, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	if _, failure := r.openSession(t.Context(), engines.Order{Engine: "claude"}, false, nil); failure != nil || r.leading() != "claude" {
		t.Fatalf("not open: %v, %q leads", failure, r.leading())
	}
	p.do("settings", "set", map[string]any{"id": "engines", "option": f.partOption(t, "engines", "Claude Code", "Off")})
	if _, failure := r.openSession(t.Context(), engines.Order{Engine: "claude"}, false, nil); failure == nil || r.leading() != "codex" {
		t.Fatalf("it was opened, and %q leads", r.leading())
	}
	p.do("team", "check", map[string]any{"engine": "claude"})
	p.until("both engines in Settings, and why in Team", func(f frame) bool {
		return f.has("engines", "On") && strings.Contains(f.raw, "It is switched off in Settings.")
	})
}

func (f frame) partOption(t *testing.T, setting, part, name string) string {
	t.Helper()
	for _, g := range f.Places.Settings.Groups {
		for _, s := range g.Settings {
			for _, p := range s.Parts {
				for _, o := range p.Options {
					if s.ID == setting && p.Title == part && o.Name == name {
						return o.ID
					}
				}
			}
		}
	}
	t.Fatalf("Settings has no %q for %q", name, part)
	return ""
}

// Finished work goes back to the worker with the user's words, from the page. This test
// starts git, and only git, in a temporary folder of its own.
func TestWorkGoesBack(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("there is no git here")
	}
	folder := t.TempDir()
	r, engine := begin(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	c := r.needsOfTerminal(nil).Work
	if _, err := c.SaveTasks("Task: Make the file\nDo: Write made.txt\nDone: It is there\n"); err != nil {
		t.Fatal(err)
	}
	tasks, _ := c.Tasks()
	var last terminal.Event
	for last = range c.Build(t.Context(), tasks[0], terminal.Choice{}) {
	}
	if last.Kind != terminal.Finished {
		t.Fatalf("not built: %+v", last)
	}
	o := next(t, engine.opened)
	own, err := filepath.EvalSymlinks(o.Folder)
	if err != nil {
		t.Fatal(err)
	}
	if o.Folder == r.opened.Folder || o.Services || len(o.Tools) != 2 || !slices.Contains(o.Tools[1].Args, own) || slices.Contains(o.Tools[1].Args, r.opened.Folder) {
		t.Fatalf("not a worker with the tools of its own copy: %+v", o)
	}
	next(t, engine.got)
	p.do("work", "reload", map[string]any{})
	p.until("the run on the page", func(f frame) bool { return strings.Contains(f.raw, last.Job) })
	p.do("work", "goon", map[string]any{"id": last.Job, "text": "Make it blue"})
	if m := next(t, engine.got); !strings.Contains(m.Text, "Make it blue") {
		t.Fatalf("the worker does not get the words: %q", m.Text)
	}
	if err := os.WriteFile(filepath.Join(folder, "own.txt"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	changes, err := c.Sources(t.Context())
	if err != nil || len(changes) == 0 {
		t.Fatalf("no changes of one's own: %+v %v", changes, err)
	}
	if got := p.get("/api/places/work?own=" + url.QueryEscape(changes[0].ID)); !strings.Contains(got, "own.txt") || !strings.Contains(got, "mine") {
		t.Fatalf("the page does not show the own change: %s", got)
	}
	p.until("the second run at its end", func(f frame) bool { return strings.Count(f.raw, "Build of “Make the file” finished.") >= 2 })
}
