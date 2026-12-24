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

// page is a head whose later settings are all obeyed.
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
		Obeyed: []string{"memory", "claude-services", "workers", "workers-at-once", "workers-of-engine", "worker-minutes",
			"worker-silence", "test-command", "movement", "notices", "engines", "accounts", "updates"},
		LineItems: []string{"branch", "workers", "resets", "tokens", "speed"},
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

// Every later setting is there when it is obeyed, complete, and one click on any
// of its options is kept.
func TestLaterSettings(t *testing.T) {
	p := newPage(t)
	groups, err := p.h.List(t.Context())
	p.must(err)
	if len(groups) != 4 {
		t.Fatalf("%d headings", len(groups))
	}
	for _, id := range p.needs.Obeyed {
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
	p.must(p.h.Reset("test-command"))
	if p.values().Workers.TestCommand != "" {
		t.Fatal("not back to the default")
	}
}

func TestStatusArrangements(t *testing.T) {
	p := newPage(t)
	line := func() []string { return p.values().StatusLine }
	usual := line()
	if s, _ := p.find("status-arrangement"); s.Words != "Usual" || !s.Default {
		t.Fatalf("%+v", s)
	}
	p.must(p.click("status-arrangement", "", "Repository"))
	if got := line(); !reflect.DeepEqual(got, []string{"project", "branch", "engine", "context", "tokens"}) {
		t.Fatalf("%v", got)
	}
	p.must(p.h.ShowInStatusLine("speed", true))
	if s, _ := p.find("status-arrangement"); s.Words != "Your own" || s.Default {
		t.Fatalf("%+v", s)
	}
	p.must(p.click("status-arrangement", "", "Everything"))
	if s, _ := p.find("status-line"); len(s.Items) != 11 || len(line()) != 11 {
		t.Fatalf("%v", line())
	}
	p.must(p.h.Reset("status-arrangement"))
	if !reflect.DeepEqual(line(), usual) {
		t.Fatalf("%v", line())
	}
}

// An arrangement names only what it will show here.
func TestArrangementsNameTheirItems(t *testing.T) {
	p := newPage(t)
	shows := func() string {
		s, _ := p.find("status-arrangement")
		return s.Parts[0].About["little"]
	}
	if got := shows(); got != "Engine and model, Branch and pull request, Context used" {
		t.Fatal(got)
	}
	p.needs.LineItems = nil
	p.h.Connect(p.needs)
	if got := shows(); got != "Engine and model, Context used" {
		t.Fatal(got)
	}
}

func TestHistoryAndOutsideChanges(t *testing.T) {
	p := newPage(t)
	p.user["navigation"] = []byte(`"icons"`) // saved before there was a history
	if s, _ := p.find("navigation"); s.Outside || !s.Changed.IsZero() {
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
	s, _ := p.find("appearance")
	if s.ChangedBy != "Web window" || time.Since(s.Changed) > time.Minute || s.Outside {
		t.Fatalf("%+v", s)
	}

	p.h.Connect(p.needs) // is no change of a setting
	p.user["appearance"] = []byte(`"dark"`)
	if s, _ := p.find("appearance"); !s.Outside || s.Note == "" || s.Words != "Dark" {
		t.Fatalf("not noticed: %+v", s)
	}
	p.must(p.click("appearance", "", "Light"))
	if s, _ := p.find("appearance"); s.Outside {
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

func TestTakeEarlier(t *testing.T) {
	p := newPage(t)
	p.must(p.click("open-web", "", "Yes"))
	p.must(p.h.Reset("open-web")) // taken back on purpose
	old := Earlier{CrashReports: "never", OpenWeb: "on", Appearance: "light", Start: Start{"claude", "gone", "high"}}

	needs := p.needs
	needs.Engines = func(context.Context) ([]Named, error) { return nil, errors.New("down") }
	p.h.Connect(needs)
	if names, err := p.h.TakeEarlier(t.Context(), old); err == nil || !reflect.DeepEqual(names, []string{"Send crash reports", "Appearance"}) {
		t.Fatalf("%v %v", names, err)
	}
	p.h.Connect(p.needs)
	p.must(p.h.Reset("appearance"))
	names, err := p.h.TakeEarlier(t.Context(), old)
	p.must(err)
	v := p.values()
	if len(names) != 1 || v.Start != (Start{Engine: "claude"}) || v.CrashReports != "never" || v.OpenWeb || v.Appearance != "system" {
		t.Fatalf("%v %+v", names, v)
	}
	if s, _ := p.find("start"); s.From != FromProject || s.ChangedBy != "Earlier Marshal" {
		t.Fatalf("%+v", s)
	}
	p.must(p.h.Reset("start"))
	if names, err := p.h.TakeEarlier(t.Context(), old); err != nil || names != nil || p.values().Start != (Start{}) {
		t.Fatalf("taken twice: %v %v", names, err)
	}
}

// A start chosen for all projects is not overruled in an old project.
func TestTakeEarlierLeavesTheUsersStart(t *testing.T) {
	p := newPage(t)
	p.must(p.click("start", "Engine", "Codex"))
	names, err := p.h.TakeEarlier(t.Context(), Earlier{Start: Start{Engine: "claude"}})
	p.must(err)
	if names != nil || p.values().Start.Engine != "codex" || p.project["taken-from-earlier"] == nil {
		t.Fatalf("%v %+v", names, p.values().Start)
	}
}

// The page says that what is chosen for new conversations counts for workers too:
// one that may only read waits for the user.
func TestSettingsSayWhatWorkersGet(t *testing.T) {
	p := newPage(t)
	for id, names := range map[string][]string{
		"permissions": {"new conversations", "Workers", "plans", "reviews", "map", "asks you before its first change"},
		"workers":     {"under Permissions"},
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

// All that an earlier Marshal kept is taken over once somebody reads it, also where
// the first settings were taken before that.
func TestTakeOverMore(t *testing.T) {
	p := newPage(t)
	first := Earlier{Appearance: "light", Start: Start{"claude", "claude-big", "high"}}
	_, err := p.h.TakeOver(t.Context(), first)
	p.must(err)
	p.must(p.click("movement", "", "Yes"))

	all := first
	all.More = &EarlierMore{Updates: "off", Movement: "off", Accounts: map[string]string{"codex": "two", "claude": "gone"},
		Memory: "off", Notices: "off", WorkersAtOnce: 5, WorkersOfEngine: map[string]int{"codex": 20, "claude": 0}, WorkerMinutes: 45,
		Workers:    map[string]Start{"claude": {Model: "claude-big", Effort: "high"}, "codex": {Model: "gone"}, "opencode": {Model: "x"}},
		WorkersOff: []string{"codex", "opencode"}, TestCommand: true}

	down := p.needs
	down.Engines = func(context.Context) ([]Named, error) { return nil, errors.New("down") }
	p.h.Connect(down)
	got, err := p.h.TakeOver(t.Context(), all)
	if err == nil || got.Left != nil || len(got.Names) != 5 { // what needs no engine: updates, memory, notices, two numbers
		t.Fatalf("%+v %v", got, err)
	}

	p.h.Connect(p.needs)
	got, err = p.h.TakeOver(t.Context(), all)
	p.must(err)
	if want := []string{"Account of an engine", "Workers of one engine at the same time", "Workers use"}; !reflect.DeepEqual(got.Names, want) {
		t.Fatalf("%q", got.Names)
	}
	if len(got.Left) != 4 || !strings.Contains(got.Left[0], "account of Claude") || !strings.Contains(got.Left[1], "test command") ||
		!strings.HasPrefix(got.Left[2], "Codex was switched off") || !strings.Contains(got.Left[3], "model for workers of Codex") {
		t.Fatalf("%q", got.Left)
	}
	v := p.values()
	want := Workers{AtOnce: Limit{true, 4}, Minutes: Limit{true, 60}, OfEngine: map[string]int{"codex": 8},
		Of: map[string]Start{"claude": {"claude", "claude-big", "high"}}}
	if !reflect.DeepEqual(v.Workers, want) || v.Updates || v.Memory || v.Notices || !v.Movement || v.EnginesOff != nil ||
		!reflect.DeepEqual(v.Accounts, map[string]string{"codex": "two"}) {
		t.Fatalf("%+v", v)
	}
	if p.user["notices"] != nil {
		t.Fatal("the notices of one project were switched off in all")
	}

	p.must(p.h.ResetAll())
	if got, err := p.h.TakeOver(t.Context(), all); err != nil || got.Names != nil || got.Left != nil || p.values().Workers.AtOnce.Chosen {
		t.Fatalf("taken twice: %+v %v", got, err)
	}
}

// Nothing chosen then is nothing chosen here; above all it is not "no limit".
func TestTakeOverNothing(t *testing.T) {
	p := newPage(t)
	before := p.values()
	got, err := p.h.TakeOver(t.Context(), Earlier{More: &EarlierMore{WorkersOfEngine: map[string]int{"codex": 0}, Accounts: map[string]string{"codex": "one"}}})
	p.must(err)
	if got.Names != nil || got.Left != nil || !reflect.DeepEqual(p.values(), before) {
		t.Fatalf("%+v %+v", got, p.values())
	}
}
