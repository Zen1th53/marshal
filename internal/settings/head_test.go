package settings

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

type fakeStore map[string][]byte

func (f fakeStore) store() Store {
	return Store{
		Get: func(name string) ([]byte, error) { return f[name], nil },
		Put: func(name string, data []byte) error { f[name] = data; return nil },
	}
}

func TestSettings(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	user, project := fakeStore{}, fakeStore{}
	needs := Needs{User: user.store(), Project: project.store(),
		Engines: func(context.Context) ([]Named, error) { return []Named{{"claude", "Claude"}, {"codex", "Codex"}}, nil },
		Models: func(_ context.Context, engine string) ([]Model, error) {
			return []Model{{ID: engine + "/big:1", Name: "Big", Efforts: []Named{{"high", "High"}}}}, nil
		},
	}
	h := New()
	h.Connect(needs)
	find := func(id string) Setting {
		t.Helper()
		groups, err := h.List(ctx)
		must(err)
		for _, g := range groups {
			for _, s := range g.Settings {
				if s.ID == id {
					return s
				}
			}
		}
		t.Fatalf("no setting %q", id)
		return Setting{}
	}
	click := func(id, part, name string) {
		t.Helper()
		for _, p := range find(id).Parts {
			for _, o := range p.Options {
				if p.Title == part && o.Name == name {
					must(h.Set(ctx, id, o.ID))
					return
				}
			}
		}
		t.Fatalf("%s: nothing to click called %q", id, name)
	}
	values := func() Values {
		t.Helper()
		v, err := h.Values()
		must(err)
		return v
	}

	// Exactly the seven controls, each with a why, all at their defaults.
	checkSeven := func(groups []Group) {
		t.Helper()
		var ids []string
		for _, g := range groups {
			for _, s := range g.Settings {
				ids = append(ids, s.ID)
				if s.Why == "" || s.Title == "" || s.Words == "" || g.Heading == "" {
					t.Errorf("%s is not complete: %+v", s.ID, s)
				}
			}
		}
		want := []string{"start", "file-changes", "appearance", "navigation", "status-line", "open-web", "crash-reports"}
		if !reflect.DeepEqual(ids, want) || len(groups) > 4 {
			t.Fatalf("settings %v under %d headings", ids, len(groups))
		}
	}
	groups, err := h.List(ctx)
	must(err)
	checkSeven(groups)
	first := values()
	if want := (Values{Appearance: "system", Navigation: "menu", CrashReports: "ask", FileChanges: "free",
		StatusLine: []string{"project", "engine", "turn", "context", "limits"}}); !reflect.DeepEqual(first, want) {
		t.Fatalf("defaults %+v", first)
	}

	// One click: the value and the stream show it.
	changes := h.Watch(ctx)
	told := func(id string) Values {
		t.Helper()
		c, ok := <-changes
		if !ok || c.ID != id {
			t.Fatalf("told %+v, want %s", c, id)
		}
		return c.Now
	}
	click("navigation", "", "Icon rail")
	if told("navigation").Navigation != "icons" || values().Navigation != "icons" || find("navigation").From != FromUser {
		t.Fatal("the click on the icon rail does not count")
	}
	if h.Set(ctx, "navigation", "nowhere") == nil || h.OnlyHere("navigation", true) == nil {
		t.Fatal("an unknown option or a project's own navigation was taken")
	}

	// Engine, then model, then effort; a new engine takes the others back.
	click("start", "Engine", "Claude")
	told("start")
	click("start", "Model", "Big")
	told("start")
	click("start", "Effort", "High")
	if s := told("start").Start; s != (Start{"claude", "claude/big:1", "high"}) || find("start").Words != "Claude · Big · High" {
		t.Fatalf("start %+v", s)
	}

	// A project's own value wins, is named, and leaves the user's alone.
	must(h.OnlyHere("start", true))
	told("start")
	click("start", "Engine", "Codex")
	if s := told("start").Start; s != (Start{Engine: "codex"}) || find("start").From != FromProject {
		t.Fatalf("project start %+v", s)
	}
	must(h.Reset("start"))
	if told("start").Start != (Start{}) || !find("start").Default {
		t.Fatal("start is not back to its default")
	}
	must(h.OnlyHere("start", false))
	if told("start").Start.Effort != "high" || find("start").From != FromUser {
		t.Fatal("the user's own start does not count again")
	}

	// The status line.
	must(h.ShowInStatusLine("clock", true))
	told("status-line")
	must(h.MoveInStatusLine("clock", true))
	told("status-line")
	must(h.ShowInStatusLine("project", false))
	if got := told("status-line").StatusLine; !reflect.DeepEqual(got, []string{"engine", "turn", "context", "clock", "limits"}) {
		t.Fatalf("status line %v", got)
	}
	if items := find("status-line").Items; len(items) != 6 || items[0].Earlier || !items[0].Later || items[5].Later {
		t.Fatalf("items %+v", items)
	}

	// File changes: the user's choice, and a project's own over it.
	click("file-changes", "", "Ask first")
	if told("file-changes").FileChanges != "ask" || find("file-changes").From != FromUser {
		t.Fatal("ask first does not count")
	}
	must(h.OnlyHere("file-changes", true))
	told("file-changes")
	click("file-changes", "", "Free")
	if told("file-changes").FileChanges != "free" || find("file-changes").From != FromProject {
		t.Fatal("the project's own file changes does not win")
	}

	// Kept over a restart; seven controls and the names also without the engines.
	kept := values()
	needs.Engines = func(context.Context) ([]Named, error) { return nil, errors.New("down") }
	h = New()
	h.Connect(needs)
	if !reflect.DeepEqual(values(), kept) {
		t.Fatalf("after a restart %+v, before %+v", values(), kept)
	}
	groups, err = h.List(ctx)
	must(err)
	checkSeven(groups)
	if s := find("start"); s.Words != "Claude · Big · High" || s.Note == "" {
		t.Fatalf("without engines %+v", s)
	}

	// One setting back, then all of them, also the project's.
	must(h.Reset("navigation"))
	if values().Navigation != "menu" || find("navigation").From != FromDefault {
		t.Fatal("navigation is not back to its default")
	}
	must(h.OnlyHere("status-line", true))
	must(h.ResetAll())
	if !reflect.DeepEqual(values(), first) || find("status-line").From != FromDefault {
		t.Fatalf("after all back %+v", values())
	}

	// A choice that cannot be read never turns into writing freely.
	broken := needs
	broken.Project.Get = func(string) ([]byte, error) { return nil, errors.New("unreadable") }
	h.Connect(broken)
	if v, err := h.Values(); err == nil || v.FileChanges != "ask" {
		t.Fatalf("unreadable gave %q and %v", v.FileChanges, err)
	}
	h.Connect(needs)

	// A value that cannot be saved changes nothing and says so.
	needs.User.Put = func(string, []byte) error { return errors.New("disk full") }
	h.Connect(needs)
	if err := h.Set(ctx, "appearance", "dark"); err == nil || values().Appearance != "system" {
		t.Fatalf("a failed save gave %v and %q", err, values().Appearance)
	}
}
