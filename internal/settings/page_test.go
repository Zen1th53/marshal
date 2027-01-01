package settings

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

type page struct {
	*testing.T
	h             *Head
	needs         Needs
	user, project fakeStore
}

func newPage(t *testing.T) *page {
	p := &page{T: t, h: New(), user: fakeStore{}, project: fakeStore{}}
	p.needs = Needs{User: p.user.store(), Project: p.project.store(),
		Engines: func(context.Context) ([]Named, error) { return []Named{{"claude", "Claude"}, {"codex", "Codex"}}, nil },
		Models: func(_ context.Context, engine string) ([]Model, error) {
			return []Model{{ID: engine + "-big", Name: "Big", Efforts: []Named{{"high", "High"}}}, {ID: engine + "-small", Name: "Small"}}, nil
		},
		Accounts: func(context.Context) ([]Account, error) {
			return []Account{{Engine: "claude", ID: "c", Name: "c•••", Usual: true},
				{Engine: "codex", ID: "one", Name: "One", Usual: true}, {Engine: "codex", ID: "two", Name: "Two", About: "Team"}}, nil
		},
		TestCommands: func(context.Context) ([]string, error) { return []string{"go test ./...", "make test"}, nil },
		Remembered:   func(context.Context) ([]string, error) { return []string{"A", "B", "C", "D", "E", "F"}, nil },
	}
	p.h.Connect(p.needs)
	return p
}

func (p *page) must(err error) {
	p.Helper()
	if err != nil {
		p.Fatal(err)
	}
}

func (p *page) find(id string) (Setting, bool) {
	p.Helper()
	groups, err := p.h.List(p.Context())
	p.must(err)
	for _, g := range groups {
		for _, s := range g.Settings {
			if s.ID == id {
				return s, true
			}
		}
	}
	return Setting{}, false
}

func (p *page) click(id, part, name string) error {
	p.Helper()
	s, _ := p.find(id)
	for _, x := range s.Parts {
		for _, o := range x.Options {
			if x.Title == part && o.Name == name {
				return p.h.As("Web window").Set(p.Context(), id, o.ID)
			}
		}
	}
	p.Fatalf("%s: nothing to click called %q in %+v", id, name, s.Parts)
	return nil
}

func (p *page) values() Values {
	p.Helper()
	v, err := p.h.Values()
	p.must(err)
	return v
}

func TestNavigation(t *testing.T) {
	for _, tc := range []struct {
		name, saved, want, words string
		from                     From
	}{
		{"never chosen", "", "icons", "Icon rail", FromDefault},
		{"saved menu", `"menu"`, "menu", "Menu from the M", FromUser},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPage(t)
			if tc.saved != "" {
				p.user["navigation"] = []byte(tc.saved)
				p.restart()
			}
			if got := p.values().Navigation; got != tc.want {
				t.Errorf("navigation = %q, want %q", got, tc.want)
			}
			s, ok := p.find("navigation")
			if !ok || s.From != tc.from || s.Words != tc.words || len(s.Parts) != 1 {
				t.Fatalf("navigation on Settings: %+v", s)
			}
			var chosen []string
			for _, o := range s.Parts[0].Options {
				if o.Chosen {
					chosen = append(chosen, o.Name)
				}
			}
			if !slices.Equal(chosen, []string{tc.words}) {
				t.Errorf("selected %v, want %q", chosen, tc.words)
			}
		})
	}
}

func TestSettingsOptions(t *testing.T) {
	p := newPage(t)
	if s, _ := p.find("workers-at-once"); s.Words != "No limit (default)" {
		t.Errorf("default worker count: %s", s.Words)
	}
	groups, err := p.h.List(t.Context())
	p.must(err)
	if len(groups) != 4 {
		t.Fatalf("%d headings", len(groups))
	}
	for _, id := range []string{"memory", "claude-services", "workers", "workers-at-once", "workers-of-engine", "worker-minutes",
		"worker-silence", "test-command", "movement", "notices", "engines", "accounts", "updates"} {
		s, ok := p.find(id)
		if !ok || s.Title == "" || s.Why == "" || s.Words == "" || !s.Default || s.Note != "" {
			t.Fatalf("%s: %v %+v", id, ok, s)
		}
		for i, part := range s.Parts {
			chosen := 0
			for _, o := range part.Options {
				if o.Chosen {
					chosen++
				}
			}
			if chosen != 1 {
				t.Fatalf("%s, row %d: %d chosen", id, i, chosen)
			}
		}
		for _, part := range s.Parts {
			for _, o := range slices.Backward(part.Options) {
				if err := p.h.Set(t.Context(), id, o.ID); err != nil {
					t.Fatalf("%s: %s: %v", id, o.Name, err)
				}
			}
		}
		if s, _ = p.find(id); !s.Default {
			t.Fatalf("%s is not at its default after the first option: %+v", id, s)
		}
	}

	p.must(p.click("workers-at-once", "", "No limit"))
	p.must(p.click("worker-minutes", "", "2 hours"))
	p.must(p.click("workers-of-engine", "Codex", "2"))
	p.must(p.click("claude-services", "", "Yes"))
	p.must(p.click("memory", "", "No"))
	p.must(p.click("movement", "", "No"))
	v := p.values()
	w := v.Workers
	if w.AtOnce != (Limit{true, 0}) || w.Minutes != (Limit{true, 120}) || w.Silent != (Limit{}) || !reflect.DeepEqual(w.OfEngine, map[string]int{"codex": 2}) ||
		!v.ClaudeServices || v.Memory || v.Movement || !v.Notices {
		t.Fatalf("%+v", v)
	}
	if s, _ := p.find("memory"); s.Parts[0].About["on"] != "A, B, C, D, E and 1 more" {
		t.Fatalf("not what is told: %+v", s.Parts)
	}

	// What cannot be read is never looser than what may have been chosen.
	broken := p.needs
	broken.Project.Get = func(string) ([]byte, error) { return nil, errors.New("unreadable") }
	p.h.Connect(broken)
	if v, err := p.h.Values(); err == nil || v.ClaudeServices || v.Workers.AtOnce.Chosen || v.Workers.OfEngine != nil {
		t.Fatalf("unreadable gave %+v and %v", v, err)
	}
}

func TestEngineOff(t *testing.T) {
	p := newPage(t)
	p.must(p.click("start", "Engine", "Claude"))
	p.must(p.click("workers", "Engine", "Claude"))
	p.must(p.click("engines", "Claude", "Off"))
	v := p.values()
	if !reflect.DeepEqual(v.EnginesOff, []string{"claude"}) || v.Start != (Start{}) || v.Workers.Engine != "" {
		t.Fatalf("an engine that is off is used: %+v", v)
	}
	s, _ := p.find("start")
	if s.Note == "" || len(s.Parts[0].Options) != 3 { // the chosen one is still shown
		t.Fatalf("start %+v", s)
	}
	if p.h.Set(t.Context(), "start", "start/claude/claude-big") == nil {
		t.Fatal("an engine that is off was taken")
	}
	if p.click("engines", "Codex", "Off") == nil {
		t.Fatal("the last engine was switched off")
	}
	p.must(p.click("engines", "Claude", "On"))
	if v := p.values(); v.EnginesOff != nil || v.Start.Engine != "claude" {
		t.Fatalf("on again: %+v", v)
	}
}

func TestWorkersKeepAModelForEachEngine(t *testing.T) {
	p := newPage(t)
	p.must(p.click("workers", "Engine", "Claude"))
	p.must(p.click("workers", "Model", "Big"))
	p.must(p.click("workers", "Effort", "High"))
	p.must(p.click("workers", "Engine", "Codex"))
	p.must(p.click("workers", "Model", "Small"))
	p.must(p.click("workers", "Engine", "Claude"))
	big, small := Start{"claude", "claude-big", "high"}, Start{"codex", "codex-small", ""}
	if w := p.values().Workers; w.For("") != big || w.For("codex") != small || w.For("agy") != (Start{Engine: "agy"}) {
		t.Fatalf("%+v", w)
	}
	p.must(p.click("workers", "Engine", "The same as the conversation"))
	if w := p.values().Workers; w.For("") != (Start{}) || w.For("claude") != big {
		t.Fatalf("%+v", w)
	}
	p.must(p.click("workers", "Engine", "Claude"))
	p.must(p.click("workers", "Model", "The engine's usual one"))
	if w := p.values().Workers; w.For("") != (Start{Engine: "claude"}) || w.For("codex") != small {
		t.Fatalf("%+v", w)
	}
}

func TestAccounts(t *testing.T) {
	p := newPage(t)
	s, _ := p.find("accounts")
	if len(s.Parts) != 1 || s.Parts[0].Title != "Codex" {
		t.Fatalf("a row without a choice: %+v", s.Parts)
	}
	p.must(p.click("accounts", "Codex", "Two"))
	if got := p.values().Accounts; !reflect.DeepEqual(got, map[string]string{"codex": "two"}) {
		t.Fatalf("%v", got)
	}
	p.must(p.click("accounts", "Codex", "One"))
	if got := p.values().Accounts; got != nil {
		t.Fatalf("%v", got)
	}
	p.needs.Accounts = func(context.Context) ([]Account, error) {
		return []Account{{Engine: "codex", ID: "one", Name: "One"}}, nil
	}
	p.h.Connect(p.needs)
	if _, there := p.find("accounts"); there {
		t.Fatal("a choice among one account")
	}
}

func TestTestCommandBelongsToTheProject(t *testing.T) {
	p := newPage(t)
	p.must(p.click("test-command", "", "make test"))
	if p.values().Workers.TestCommand != "make test" || p.user["test-command"] != nil {
		t.Fatalf("%q", p.values().Workers.TestCommand)
	}
	p.must(p.h.As("Web window").SetTestCommand("  ./check --all "))
	s, _ := p.find("test-command")
	if p.values().Workers.TestCommand != "./check --all" || s.Words != "./check --all" || len(s.Parts[0].Options) != 4 || !s.OwnText {
		t.Fatalf("%+v", s)
	}
	if p.h.As("").SetTestCommand("one\ntwo") == nil {
		t.Fatal("two lines were taken")
	}
	for _, e := range p.h.History() {
		if strings.Contains(e.Was+e.Is, "check") {
			t.Fatalf("the history tells the command: %+v", e)
		}
	}
	p.must(p.h.As("").Reset("test-command"))
	if p.values().Workers.TestCommand != "" {
		t.Fatal("not back to the default")
	}
}

func TestStatusArrangements(t *testing.T) {
	p := newPage(t)
	line := func() []string { return p.values().StatusLine }
	usual := line()
	if s, _ := p.find("status-arrangement"); s.Parts[0].About["little"] != "Engine and model, Branch and pull request, Context used" {
		t.Fatalf("%+v", s)
	}
	if s, _ := p.find("status-arrangement"); s.Words != "Usual" || !s.Default {
		t.Fatalf("%+v", s)
	}
	p.must(p.click("status-arrangement", "", "Repository"))
	if got := line(); !reflect.DeepEqual(got, []string{"project", "branch", "engine", "context", "tokens"}) {
		t.Fatalf("%v", got)
	}
	p.must(p.h.As("").ShowInStatusLine("speed", true))
	if s, _ := p.find("status-arrangement"); s.Words != "Your own" || s.Default {
		t.Fatalf("%+v", s)
	}
	p.must(p.click("status-arrangement", "", "Everything"))
	if s, _ := p.find("status-line"); len(s.Items) != 11 || len(line()) != 11 {
		t.Fatalf("%v", line())
	}
	p.must(p.h.As("").Reset("status-arrangement"))
	if !reflect.DeepEqual(line(), usual) {
		t.Fatalf("%v", line())
	}
}

func TestHistoryAndOutsideChanges(t *testing.T) {
	p := newPage(t)
	p.user["navigation"] = []byte(`"icons"`) // saved before there was a history
	if s, _ := p.find("navigation"); s.Note != "" {
		t.Fatalf("%+v", s)
	}
	p.must(p.click("appearance", "", "Dark"))
	p.must(p.h.As("Terminal window").Reset("appearance"))
	p.must(p.click("appearance", "", "Light"))
	h := p.h.History()
	if len(h) != 3 || h[0].Is != "Light" || h[0].By != "Web window" || h[1].Is != "The default" || h[1].Was != "Dark" ||
		h[1].By != "Terminal window" || h[0].Title != "Appearance" || h[0].At.Before(h[2].At) {
		t.Fatalf("%+v", h)
	}
	if s, _ := p.find("appearance"); time.Since(h[0].At) > time.Minute || s.Note != "" {
		t.Fatalf("%+v %+v", h[0], s)
	}

	p.h.Connect(p.needs) // is no change of a setting
	p.user["appearance"] = []byte(`"dark"`)
	if s, _ := p.find("appearance"); s.Note != changedOutside || s.Words != "Dark" {
		t.Fatalf("not noticed: %+v", s)
	}
	p.must(p.click("appearance", "", "Light"))
	if s, _ := p.find("appearance"); s.Note != "" {
		t.Fatal("still outside after a choice")
	}

	for range 30 {
		p.must(p.click("navigation", "", "Menu from the M"))
		p.must(p.click("navigation", "", "Icon rail"))
	}
	if n := len(p.h.History()); n != 20+4 {
		t.Fatalf("%d changes are kept", n)
	}

	// A history that cannot be saved does not stop the setting.
	needs := p.needs
	needs.User.Put = func(name string, data []byte) error {
		if strings.HasSuffix(name, "-history") {
			return errors.New("full")
		}
		return p.needs.User.Put(name, data)
	}
	p.h.Connect(needs)
	p.must(p.click("open-web", "", "Yes"))
	if !p.values().OpenWeb {
		t.Fatal("not saved")
	}
}

func TestTakeOver(t *testing.T) {
	p := newPage(t)
	p.must(p.click("open-web", "", "Yes"))
	p.must(p.h.As("").Reset("open-web")) // taken back on purpose
	old := Earlier{CrashReports: "never", OpenWeb: "on", Appearance: "light", Start: Start{"claude", "gone", "high"}}

	needs := p.needs
	needs.Engines = func(context.Context) ([]Named, error) { return nil, errors.New("down") }
	p.h.Connect(needs)
	if got, err := p.h.TakeOver(t.Context(), old); err == nil || !reflect.DeepEqual(got.values, []string{"Send crash reports (Never)", "Appearance (Light)"}) {
		t.Fatalf("%v %v", got.values, err)
	}
	p.h.Connect(p.needs)
	p.must(p.h.As("").Reset("appearance"))
	got, err := p.h.TakeOver(t.Context(), old)
	p.must(err)
	v := p.values()
	if len(got.values) != 1 || v.Start != (Start{Engine: "claude"}) || v.CrashReports != "never" || v.OpenWeb || v.Appearance != "system" {
		t.Fatalf("%v %+v", got.values, v)
	}
	if s, _ := p.find("start"); s.From != FromProject || p.h.History()[0].By != "Earlier Marshal" {
		t.Fatalf("%+v %+v", s, p.h.History())
	}
	p.must(p.h.As("").Reset("start"))
	if got, err := p.h.TakeOver(t.Context(), old); err != nil || got.Sentences() != nil || p.values().Start != (Start{}) {
		t.Fatalf("taken twice: %v %v", got, err)
	}
}

// A start chosen for all projects is not overruled in an old project.
func TestTakeOverLeavesTheUsersStart(t *testing.T) {
	p := newPage(t)
	p.must(p.click("start", "Engine", "Codex"))
	got, err := p.h.TakeOver(t.Context(), Earlier{Start: Start{Engine: "claude"}})
	p.must(err)
	if got.values != nil || p.values().Start.Engine != "codex" || p.project["taken-from-earlier"] == nil {
		t.Fatalf("%v %+v", got.values, p.values().Start)
	}
}

// The page says that what is chosen for new conversations counts for workers too, but
// not for those ordered in a conversation, and that one that may only read waits for
// the user.
func TestSettingsSayWhatWorkersGet(t *testing.T) {
	p := newPage(t)
	for id, names := range map[string][]string{
		"permissions": {"new conversations", "Workers", "plans", "reviews", "map", "keeps the permissions of that conversation", "same engine", "asks you before its first change"},
		"workers":     {"the order itself", "from the conversation that orders them", "from Permissions above"},
		"memory":      {"new workers"},
	} {
		s, _ := p.find(id)
		for _, name := range names {
			if !strings.Contains(s.Title+". "+s.Why, name) {
				t.Errorf("%s does not name %q: %s. %s", id, name, s.Title, s.Why)
			}
		}
	}
	// The list of the terminal window shows the title alone.
	if s, _ := p.find("permissions"); !strings.Contains(s.Title, "workers") {
		t.Errorf("the title %q does not name workers", s.Title)
	}
}

// Only an unreadable choice of permissions makes the permissions unknown.
func TestPermissionsUnknown(t *testing.T) {
	p := newPage(t)
	p.must(p.click("start", "Engine", "Claude"))
	p.user["permissions"] = []byte(`{"claude":{"mode":"auto"}}`)
	for _, x := range []struct {
		unreadable    string
		user, project bool // where it cannot be read
		own           bool // this project has its own permissions
		unknown       bool
		mode          string
	}{
		{mode: "auto"},
		{unreadable: "appearance", user: true, mode: "auto"},
		{unreadable: "start", user: true, project: true, mode: "auto"},
		{unreadable: "permissions", user: true, unknown: true},
		{unreadable: "permissions", project: true, unknown: true},
		{unreadable: "permissions", user: true, own: true, mode: "ask"}, // the project's counts anyway
	} {
		delete(p.project, "permissions")
		if x.own {
			p.project["permissions"] = []byte(`{"claude":{"mode":"ask"}}`)
		}
		get := func(f fakeStore, broken bool) func(string) ([]byte, error) {
			return func(id string) ([]byte, error) {
				if broken && id == x.unreadable {
					return nil, errors.New("unreadable")
				}
				return f[id], nil
			}
		}
		n := p.needs
		n.User.Get, n.Project.Get = get(p.user, x.user), get(p.project, x.project)
		p.h.Connect(n)
		v, err := p.h.Values()
		if v.PermissionsUnknown != x.unknown || v.Permissions["claude"] != x.mode {
			t.Errorf("%+v gave unknown %v, %v", x, v.PermissionsUnknown, v.Permissions)
		}
		if wantErr := x.unreadable != "" && !x.own; (err != nil) != wantErr {
			t.Errorf("%+v gave the error %v", x, err)
		}
	}
}

// What could not be read is told by name, with what really counts in its place.
func TestUnread(t *testing.T) {
	p := newPage(t)
	if v := p.values(); v.Unread != nil {
		t.Fatalf("%+v", v.Unread)
	}
	two := `{"codex":{"value":"two","name":"Two","engine":"Codex"}}`
	for _, x := range []struct {
		id, user, project, want string // "?" cannot be read
	}{
		{"accounts", "", "?", "Marshal could not read in Settings which account you chose, so it uses the usual one."},
		{"accounts", two, "?", "Marshal could not read in Settings which account you chose, so your choice for all projects counts."},
		{"accounts", "?", two, ""},
		{"accounts", "", "broken", "Marshal could not read in Settings which account you chose, so it uses the usual one."},
		{"accounts", "null", "null", ""},
		{"engines", "?", "", "Marshal could not read in Settings which engines are switched off, so every engine can be used."},
		{"memory", `"on"`, "?", "Marshal could not read in Settings “Tell a new conversation what the project remembers”, so “No” counts."},
		{"permissions", "", "?", "Marshal could not read in Settings which permissions a conversation starts with, so choose them for each conversation."},
	} {
		get := func(value string) func(string) ([]byte, error) {
			return func(id string) ([]byte, error) {
				switch {
				case id != x.id || value == "":
					return nil, nil
				case value == "?":
					return nil, errors.New("unreadable")
				}
				return []byte(value), nil
			}
		}
		n := p.needs
		n.User.Get, n.Project.Get = get(x.user), get(x.project)
		p.h.Connect(n)
		v, _ := p.h.Values()
		var want []Unread
		if x.want != "" {
			want = []Unread{{x.id, x.want}}
		}
		if !reflect.DeepEqual(v.Unread, want) {
			t.Errorf("%+v gave %+v", x, v.Unread)
		}
	}
}

// What Earlier.More holds is taken over once it is given, also where the other
// settings were taken before that.
func TestTakeOverMore(t *testing.T) {
	p := newPage(t)
	first := Earlier{Appearance: "light", Start: Start{"claude", "claude-big", "high"}}
	_, err := p.h.TakeOver(t.Context(), first)
	p.must(err)
	p.must(p.click("movement", "", "Yes"))

	all := first
	all.More = &EarlierMore{Updates: "off", Movement: "off", Accounts: map[string]string{"codex": "two", "claude": "gone"},
		Memory: "off", Notices: "off", WorkersAtOnce: 5, WorkersOfEngine: map[string]int{"codex": 20, "claude": 0}, WorkerMinutes: 45,
		WorkerSilence: Limit{true, 20},
		Workers:       map[string]Start{"claude": {Model: "claude-big", Effort: "high"}, "codex": {Model: "gone"}, "opencode": {Model: "x"}},
		WorkersOff:    []string{"claude", "codex", "opencode"}, TestCommand: true}

	down := p.needs
	down.Engines = func(context.Context) ([]Named, error) { return nil, errors.New("down") }
	p.h.Connect(down)
	got, err := p.h.TakeOver(t.Context(), all)
	if err == nil || got.left != nil || len(got.values) != 6 { // what needs no engine: updates, memory, notices, three numbers
		t.Fatalf("%+v %v", got, err)
	}

	p.h.Connect(p.needs)
	got, err = p.h.TakeOver(t.Context(), all)
	p.must(err)
	want := []string{
		"Taken over from the earlier Marshal: Account of an engine (Codex: Two); Engines Marshal may use (Codex: Off); " +
			"Workers of one engine at the same time (Codex: 8, in place of Codex: 20); Workers use (Claude · Big · High). You can change it in Settings.",
		"Off only for workers in the earlier Marshal: Codex. Here that counts for conversations too; you can switch it on again in Settings.",
		"The account of Claude that you chose in the earlier Marshal is not here now, so it was not taken over.",
		"The earlier Marshal kept only the beginning of the test command, so it was not taken over. Choose the whole one in Settings.",
		"Claude was switched off for workers in the earlier Marshal. Here an engine is switched off for conversations too, and your conversations use it, so it stayed on.",
		"This Marshal does not work with OpenCode, so what you chose for it in the earlier Marshal was not taken over.",
		"The model for workers of Codex from the earlier Marshal is not offered now, so it was not taken over.",
	}
	if s := got.Sentences(); !reflect.DeepEqual(s, want) || len(got.values) != 4 || !reflect.DeepEqual(got.left, want[2:]) {
		t.Fatalf("%q\n%+v", s, got)
	}
	v := p.values()
	workers := Workers{AtOnce: Limit{true, 4}, Minutes: Limit{true, 60}, Silent: Limit{true, 15}, OfEngine: map[string]int{"codex": 8},
		Of: map[string]Start{"claude": {"claude", "claude-big", "high"}}}
	if !reflect.DeepEqual(v.Workers, workers) || v.Updates || v.Memory || v.Notices || !v.Movement || !reflect.DeepEqual(v.EnginesOff, []string{"codex"}) ||
		!reflect.DeepEqual(v.Accounts, map[string]string{"codex": "two"}) {
		t.Fatalf("%+v", v)
	}
	if p.user["notices"] != nil || p.user["engines"] != nil {
		t.Fatal("what was off in one project was switched off in all")
	}

	p.must(p.h.As("").ResetAll())
	if got, err := p.h.TakeOver(t.Context(), all); err != nil || got.Sentences() != nil || p.values().Workers.AtOnce.Chosen {
		t.Fatalf("taken twice: %+v %v", got, err)
	}
}

// The choices of a project of 1.0.8 are taken over also for Codex, which is not
// installed on this computer.
func TestTakeOverWithoutCodexInstalled(t *testing.T) {
	p := newPage(t)
	p.needs.Engines = func(context.Context) ([]Named, error) { return []Named{{"claude", "Claude Code"}}, nil }
	p.needs.Known = func() []Named {
		return []Named{{"claude", "Claude Code"}, {"codex", "Codex"}, {"antigravity", "Antigravity"}}
	}
	p.needs.Models = func(context.Context, string) ([]Model, error) {
		return []Model{{ID: "sonnet", Name: "Sonnet 5.6"}}, nil
	}
	p.h.Connect(p.needs)
	old := Earlier{CrashReports: "never", OpenWeb: "on", Appearance: "light", Start: Start{Engine: "claude", Model: "sonnet"},
		More: &EarlierMore{Updates: "off", Movement: "off", Memory: "off", Notices: "off", WorkersAtOnce: 5, WorkersOfEngine: map[string]int{"codex": 3},
			WorkerMinutes: 45, WorkerSilence: Limit{Chosen: true}, Workers: map[string]Start{"claude": {Effort: "high"}}, WorkersOff: []string{"codex"}, Leads: "claude"}}
	got, err := p.h.TakeOver(t.Context(), old)
	p.must(err)
	want := []string{
		"Taken over from the earlier Marshal: Send crash reports (Never); Open the Web window when Marshal starts (Yes); Appearance (Light); " +
			"Look for a newer Marshal (No); Movement in the terminal window (No); A new conversation starts with (Claude Code · Sonnet 5.6); " +
			"Tell a new conversation what the project remembers (No); Call me when I look elsewhere (No); Workers at the same time (4, in place of 5); " +
			"Longest time for a worker (1 hour, in place of 45 minutes); Tell me when a worker is silent for (Never tell me); " +
			"Engines Marshal may use (Codex: Off); Workers of one engine at the same time (Codex: 3). You can change it in Settings.",
		"Off only for workers in the earlier Marshal: Codex. Here that counts for conversations too; you can switch it on again in Settings.",
		"The effort “high” for workers of Claude Code was chosen without a model in the earlier Marshal. Here an effort belongs to a model, so it was not taken over; choose both in Settings.",
	}
	if s := got.Sentences(); !reflect.DeepEqual(s, want) || len(got.values) != 13 {
		t.Fatalf("%q", s)
	}
	v := p.values()
	if v.Updates || v.Movement || v.Memory || v.Notices || !v.OpenWeb || v.CrashReports != "never" || v.Appearance != "light" ||
		v.Start != (Start{Engine: "claude", Model: "sonnet"}) || !reflect.DeepEqual(v.EnginesOff, []string{"codex"}) ||
		!reflect.DeepEqual(v.Workers, Workers{AtOnce: Limit{true, 4}, Minutes: Limit{true, 60}, Silent: Limit{true, 0}, OfEngine: map[string]int{"codex": 3}}) {
		t.Fatalf("%+v", v)
	}
	if got, err := p.h.TakeOver(t.Context(), old); err != nil || got.Sentences() != nil {
		t.Fatalf("told twice: %+v %v", got, err)
	}
	p.must(p.click("engines", "Codex", "On")) // also while it is not installed
	if v := p.values(); v.EnginesOff != nil {
		t.Fatalf("%+v", v.EnginesOff)
	}
}

// One engine that is here stays on, and an engine that is off here already is not said
// to be on.
func TestTakeOverEnginesOff(t *testing.T) {
	old := Earlier{More: &EarlierMore{WorkersOff: []string{"claude", "codex"}}}
	p := newPage(t)
	got, err := p.h.TakeOver(t.Context(), old)
	p.must(err)
	if s := got.Sentences(); p.values().EnginesOff != nil || len(s) != 2 || !strings.Contains(s[0], "one engine must stay on") {
		t.Fatalf("%q %v", s, p.values().EnginesOff)
	}
	p = newPage(t)
	p.must(p.click("engines", "Codex", "Off"))
	got, err = p.h.TakeOver(t.Context(), old)
	p.must(err)
	if s := got.Sentences(); s != nil || !reflect.DeepEqual(p.values().EnginesOff, []string{"codex"}) {
		t.Fatalf("%q %v", s, p.values().EnginesOff)
	}
}

// What has no counterpart is told by name.
func TestTakeOverGone(t *testing.T) {
	p := newPage(t)
	got, err := p.h.TakeOver(t.Context(), Earlier{More: &EarlierMore{GoneOfUser: []string{"the look for high contrast"}, Gone: []string{"who reviews", "how often a task is tried"}}})
	p.must(err)
	const begin = "These choices from the earlier Marshal have no counterpart here, so they were not taken over: "
	if s := got.Sentences(); !reflect.DeepEqual(s, []string{begin + "the look for high contrast.", begin + "who reviews; how often a task is tried."}) {
		t.Fatalf("%q", s)
	}
}

// Choices that could not be read are looked at again, and what was taken is told once.
func TestTakeOverUnread(t *testing.T) {
	p := newPage(t)
	got, err := p.h.TakeOver(t.Context(), Earlier{More: &EarlierMore{Memory: "off", Unread: true}})
	if err == nil || len(got.Sentences()) != 1 || p.values().Memory {
		t.Fatalf("%q %v", got.Sentences(), err)
	}
	got, err = p.h.TakeOver(t.Context(), Earlier{Start: Start{Engine: "codex"}, More: &EarlierMore{Memory: "off", Notices: "off"}})
	p.must(err)
	if !reflect.DeepEqual(got.values, []string{"A new conversation starts with (Codex)", "Call me when I look elsewhere (No)"}) {
		t.Fatalf("%q", got.values)
	}
}

// Nothing chosen then is nothing chosen here; above all it is not "no limit".
func TestTakeOverNothing(t *testing.T) {
	p := newPage(t)
	before := p.values()
	got, err := p.h.TakeOver(t.Context(), Earlier{More: &EarlierMore{WorkersOfEngine: map[string]int{"codex": 0}, Accounts: map[string]string{"codex": "one"}}})
	p.must(err)
	if got.Sentences() != nil || !reflect.DeepEqual(p.values(), before) {
		t.Fatalf("%+v %+v", got, p.values())
	}
}

// The warnings of heat: the degrees are there only where the computer tells them, a
// click changes only its own part, and what makes no sense is refused.
func TestHeat(t *testing.T) {
	p := newPage(t)
	if _, there := p.find("heat"); there {
		t.Fatal("on the page, though nobody obeys it")
	}
	degrees := false
	p.needs.Degrees = func() bool { return degrees }
	p.h.Connect(p.needs)
	if s, _ := p.find("heat"); len(s.Parts) != 1 || s.Words != "Yes" || !s.Default || s.PerProject {
		t.Fatalf("%+v", s)
	}
	degrees = true
	p.must(p.click("heat", "From", "80 °C"))
	p.must(p.click("heat", "Measured over", "10 seconds"))
	p.must(p.click("heat", "", "No"))
	if s, _ := p.find("heat"); len(s.Parts) != 1 || s.Words != "No" {
		t.Fatalf("%+v", s)
	}
	p.must(p.click("heat", "", "Yes"))
	if v := p.values().Heat; v != (Heat{From: 80, Over: 10 * time.Second}) {
		t.Fatalf("%+v", v)
	}
	if h := p.h.History(); h[0].Is != "Yes, from 80 °C, measured over 10 seconds" {
		t.Fatalf("%+v", h[0])
	}
	p.must(p.click("heat", "From", "90 °C"))
	p.must(p.click("heat", "Measured over", "30 seconds"))
	if s, _ := p.find("heat"); !s.Default || p.values().Heat != (Heat{}) {
		t.Fatalf("the usual values are no default: %+v", s)
	}
	for _, id := range []string{"heat", "heat/from/20", "heat/from/x", "heat/over/61", "heat/over/0", "heat/until/80", "start/on"} {
		if p.h.Set(t.Context(), "heat", id) == nil {
			t.Errorf("%s was taken", id)
		}
	}
	p.user["heat"] = []byte(`{"from":500}`)
	if v, err := p.h.Values(); err == nil || v.Heat != (Heat{}) {
		t.Fatalf("%+v %v", v.Heat, err)
	}
}

// The choice about heat comes over exactly, once, and also where the rest was taken
// before it was looked at.
func TestTakeOverHeat(t *testing.T) {
	usual := Heat{From: 90, Until: 85, Over: 30 * time.Second}
	for _, x := range []struct {
		old     Heat
		degrees bool
		now     Heat
		told    []string
	}{
		{usual, true, Heat{}, nil},
		{Heat{From: 80, Until: 75, Over: 30 * time.Second}, true, Heat{From: 80}, []string{"(Yes, from 80 °C)"}},
		{Heat{From: 92, Until: 70, Over: 45 * time.Second}, true, Heat{From: 92, Until: 70, Over: 45 * time.Second},
			[]string{"(Yes, from 92 °C until it is below 70 °C, measured over 45 seconds)"}},
		{Heat{Off: true, From: 92, Until: 85, Over: 30 * time.Second}, false, Heat{Off: true}, []string{"(No)", "does not tell its temperature"}},
	} {
		p := newPage(t)
		p.needs.Degrees = func() bool { return x.degrees }
		p.h.Connect(p.needs)
		_, err := p.h.TakeOver(t.Context(), Earlier{More: &EarlierMore{}})
		p.must(err)
		got, err := p.h.TakeOver(t.Context(), Earlier{More: &EarlierMore{}, Heat: &x.old})
		p.must(err)
		all := got.Sentences()
		if len(all) != len(x.told) || p.values().Heat != x.now {
			t.Fatalf("%+v gave %+v and %q", x.old, p.values().Heat, all)
		}
		for i, words := range x.told {
			if !strings.Contains(all[i], words) {
				t.Errorf("%q does not say %q", all[i], words)
			}
		}
		if s, _ := p.find("heat"); x.now.From == 92 {
			if o := s.Parts[1].Options; len(o) != 5 || !o[3].Chosen || o[3].Name != "92 °C" {
				t.Fatalf("the old value is not shown: %+v", o)
			}
			p.must(p.click("heat", "From", "85 °C"))
			if v := p.values().Heat; v != (Heat{From: 85, Over: 45 * time.Second}) {
				t.Fatalf("the old lower temperature stayed: %+v", v)
			}
		}
		p.must(p.h.As("").ResetAll())
		if got, err := p.h.TakeOver(t.Context(), Earlier{Heat: &x.old}); err != nil || got.Sentences() != nil || p.values().Heat != (Heat{}) {
			t.Fatalf("taken twice: %+v %v", got, err)
		}
	}
}

func TestLastEngineStaysOn(t *testing.T) {
	for _, scope := range []string{"one project", "shared user"} {
		t.Run(scope, func(t *testing.T) {
			p := newPage(t)
			other := p.h
			if scope == "one project" {
				p.must(p.h.As("").OnlyHere("engines", true))
			} else {
				other = New()
				n := p.needs
				n.Project = fakeStore{}.store()
				other.Connect(n)
			}

			// The terminal saves its click while the Web window waits for the list.
			list := p.needs.Engines
			waiting, resume := make(chan struct{}), make(chan struct{})
			p.needs.Engines = func(ctx context.Context) ([]Named, error) {
				if ctx.Value(clickKey{}) != nil {
					close(waiting)
					<-resume
				}
				return list(ctx)
			}
			p.h.Connect(p.needs)
			result := make(chan error, 1)
			go func() {
				ctx := context.WithValue(t.Context(), clickKey{}, true)
				result <- p.h.As("Web window").Set(ctx, "engines", "engines/claude/off")
			}()
			<-waiting
			err := other.As("Terminal").Set(t.Context(), "engines", "engines/codex/off")
			close(resume)
			late := <-result
			p.must(err)
			if off := p.values().EnginesOff; !slices.Equal(off, []string{"codex"}) || late == nil || late.Error() != "One engine must stay on." {
				t.Fatalf("off %v, late click returned %v", off, late)
			}
		})
	}
}

type clickKey struct{}

func TestSharedEngineLock(t *testing.T) {
	p := newPage(t)
	busy := errors.New("busy")
	locked := false
	p.needs.LockEngines = func() (func(), error) {
		if busy != nil {
			return nil, busy
		}
		locked = true
		return func() { locked = false }, nil
	}
	put := p.needs.User.Put
	p.needs.User.Put = func(name string, data []byte) error {
		if !locked {
			t.Fatalf("wrote %s without the shared lock", name)
		}
		return put(name, data)
	}
	p.h.Connect(p.needs)
	if err := p.h.Set(t.Context(), "engines", "engines/claude/off"); !errors.Is(err, busy) || len(p.user) != 0 {
		t.Fatalf("lock failure returned %v with %d records", err, len(p.user))
	}
	busy = nil
	p.must(p.h.Set(t.Context(), "engines", "engines/claude/off"))
	if locked || !slices.Equal(p.values().EnginesOff, []string{"claude"}) {
		t.Fatal("expected the change to be saved and the lock released")
	}
}
