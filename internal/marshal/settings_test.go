package marshal

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/settings"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// option is the ID of an option on the Settings page.
func (f frame) option(t *testing.T, setting, name string) string {
	t.Helper()
	id := f.find(setting, name)
	if id == "" {
		t.Fatalf("Settings has no %q under %q", name, setting)
	}
	return id
}

func (f frame) has(setting, name string) bool { return f.find(setting, name) != "" }

func (f frame) find(setting, name string) string {
	for _, g := range f.Places.Settings.Groups {
		for _, s := range g.Settings {
			for _, part := range s.Parts {
				for _, o := range part.Options {
					if s.ID == setting && o.Name == name {
						return o.ID
					}
				}
			}
		}
	}
	return ""
}

func startPage(t *testing.T, r *root) (*page, frame) {
	t.Helper()
	p := visit(t, r)
	return p, p.until("the engines and the settings", func(f frame) bool {
		return f.Conversation.Facts.Model.Current != "" && rawHas(`Opus`)(f) && len(f.Places.Settings.Groups) > 0
	})
}

// Settings has its controls. The permission mode chosen there is for new conversations,
// and the functions and the map begin in it too.
func TestStartModeIsForAll(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, engine := begin(t, folder, t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	var controls []string
	for _, g := range f.Places.Settings.Groups {
		for _, s := range g.Settings {
			controls = append(controls, s.ID)
		}
	}
	if len(controls) != 21 || !slices.Contains(controls, "permissions") {
		t.Fatalf("not the controls: %q", controls)
	}
	p.do("settings", "set", map[string]any{"id": "permissions", "option": f.option(t, "permissions", "Edits")})
	p.say(f, "Begin")
	f = p.until("the reply", ended(1))
	if o := next(t, engine.opened); o.Mode != "edits" || o.Engine != "claude" {
		t.Fatalf("not the mode of the settings: %+v", o)
	}
	planned := r.needsOfTerminal(nil).Work.Plan(t.Context(), "Make a button", nil, terminal.Choice{})
	for last := range planned {
		if last.Kind == 0 || last.Job == "" {
			t.Fatalf("not an event of a job: %+v", last)
		}
	}
	if o := next(t, engine.opened); o.Mode != "edits" || o.Engine != "claude" {
		t.Fatalf("not a plan's engine in the mode of the settings: %+v", o)
	}
	// The one chosen with an order counts before it, from either window.
	for range r.needsOfTerminal(nil).Work.Plan(t.Context(), "Make a button", nil, terminal.Choice{EngineID: "claude", Permission: "asks"}) {
	}
	if o := next(t, engine.opened); o.Mode != "asks" {
		t.Fatalf("not the mode of the order in the terminal: %+v", o)
	}
	p.do("work", "plan", map[string]any{"text": "Make a button", "engine": "claude", "mode": "asks"})
	if o := next(t, engine.opened); o.Mode != "asks" {
		t.Fatalf("not the mode of the order on the page: %+v", o)
	}
	p.do("map", "create", map[string]any{"words": "Three parts"})
	if o := next(t, engine.opened); o.Mode != "edits" || o.Folder != r.opened.Folder {
		t.Fatalf("not the map's engine in the mode of the settings: %+v", o)
	} else if o.Engine != "claude" || o.Model != "opus" { // Settings names no model
		t.Fatalf("not the engine and the model of the last message: %+v", o)
	}
	p.do("map", "stop", map[string]any{})

	var names []string
	for _, one := range f.Places.Work.Functions {
		names = append(names, one.Name)
	}
	if !slices.Equal(names, []string{"Plan", "Build", "Review", "Deliver"}) {
		t.Fatalf("not the functions: %q", names)
	}
}

// What is chosen on the Settings page about the memory, the services, movement and the workers
// is obeyed.
func TestChosenSettingsAreObeyed(t *testing.T) {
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

// The guide names every setting that is on the page.
func TestGuideNamesEverySetting(t *testing.T) {
	guide, err := os.ReadFile(filepath.Join("..", "..", "docs", "settings.md"))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	groups, err := r.settings.List(t.Context())
	if err != nil || len(groups) == 0 {
		t.Fatalf("no settings: %v", err)
	}
	for _, g := range groups {
		for _, one := range g.Settings {
			if !strings.Contains(string(guide), "\n| "+one.Title+" | ") {
				t.Errorf("docs/settings.md does not tell of %q", one.Title)
			}
		}
	}
}
