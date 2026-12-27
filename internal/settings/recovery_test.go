package settings

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func plainFailure(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.HasSuffix(err.Error(), ".") || strings.ContainsAny(err.Error(), "{}\n\x1b") || strings.Contains(err.Error(), "private") {
		t.Fatalf("expected a plain explanation, got %v", err)
	}
}

func (p *page) restart() {
	p.h = New()
	p.h.Connect(p.needs)
}

func TestUnrecognizedRecords(t *testing.T) {
	for _, x := range []struct{ id, data string }{
		{"appearance", `"future"`}, {"memory", `{"enabled":true}`}, {"memory", ""}, {"permissions", `{"a":{"mode":"ask","new":1}}`},
		{"permissions", `{"a":{"mode":"ask","mode":"other"}}`},
		{"start", `{}`}, {"start", `{"model":"alone"}`}, {"start", `{"engine":"a","effort":"alone"}`},
		{"start", `{"engine":"a","engineName":"\u001b[2J"}`}, {"start", `{"Engine":"a"}`},
		{"workers", `{"engine":"a","of":{"a":{"engine":"b","model":"m"}}}`},
		{"workers", `{"version":9}`}, {"workers-of-engine", `{"a":{"value":"-1"}}`},
		{"engines", `{"a":{"value":"maybe"}}`}, {"accounts", `{"a":{"value":"v","future":false}}`},
		{"heat", `{"until":null}`}, {"status-line", `[{"id":"future","on":true}]`},
		{"status-line", `[{"id":"clock"}]`}, {"status-line", `[{"id":"clock","on":true},{"id":"clock","on":false}]`},
		{"test-command", `"go\nrun"`},
	} {
		t.Run(x.id, func(t *testing.T) {
			p := newPage(t)
			store := p.user
			if x.id == "test-command" || x.id == "permissions" || x.id == "memory" {
				store = p.project
			}
			store[x.id] = []byte(x.data)
			p.restart()
			v, err := p.h.Values()
			plainFailure(t, err)
			if len(v.Unread) != 1 || v.Unread[0].ID != x.id || x.id == "memory" && v.Memory || x.id == "permissions" && !v.PermissionsUnknown {
				t.Fatal(v)
			}
			groups, err := p.h.List(t.Context())
			plainFailure(t, err)
			hand := p.h.As("")
			plainFailure(t, hand.Reset(x.id))
			plainFailure(t, hand.ResetAll())
			if string(store[x.id]) != x.data || store[x.id] == nil {
				t.Fatal("record replaced")
			}
			id, option := replacementOption(t, groups)
			p.must(hand.Set(t.Context(), id, option))
			p.restart()
			p.values()
		})
	}
}

func TestLateChoice(t *testing.T) {
	for _, id := range []string{"start", "workers"} {
		for _, change := range []string{"project", "engine", "model"} {
			t.Run(id+"/"+change, func(t *testing.T) {
				p := newPage(t)
				models := p.needs.Models
				p.needs.Models = func(ctx context.Context, engine string) ([]Model, error) {
					switch change {
					case "project":
						p.needs.User = fakeStore{}.store()
						p.h.Connect(p.needs)
					case "engine":
						p.must(p.h.Set(ctx, "engines", "engines/claude/off"))
					case "model":
						p.must(p.h.Set(ctx, id, id+"/codex"))
					}
					return models(ctx, engine)
				}
				p.h.Connect(p.needs)
				plainFailure(t, p.h.Set(t.Context(), id, id+"/claude/claude-big/high"))
				p.restart()
				v := p.values()
				if v.Start.Model != "" || len(v.Workers.Of) != 0 {
					t.Fatal(v)
				}
			})
		}
	}
}

func TestSharedWrites(t *testing.T) {
	p := newPage(t)
	var mu, lock sync.Mutex
	locked := false
	p.needs.LockEngines = func() (func(), error) {
		lock.Lock()
		mu.Lock()
		locked = true
		mu.Unlock()
		return func() { mu.Lock(); locked = false; mu.Unlock(); lock.Unlock() }, nil
	}
	p.needs.User = Store{Get: func(k string) ([]byte, error) { mu.Lock(); defer mu.Unlock(); return p.user[k], nil }, Put: func(k string, data []byte) error {
		mu.Lock()
		defer mu.Unlock()
		if !locked {
			t.Errorf("unlocked write of %s", k)
		}
		p.user[k] = data
		return nil
	}}
	p.needs.Modes = func(context.Context, string) ([]Mode, error) { return []Mode{{ID: "ask", Name: "Ask"}}, nil }
	p.restart()
	other := New()
	other.Connect(p.needs)
	var wg sync.WaitGroup
	for h, engine := range map[*Head]string{p.h: "claude", other: "codex"} {
		wg.Go(func() {
			for _, x := range [][2]string{{"permissions", "ask"}, {"workers-of-engine", "2"}, {"workers", engine + "-big/high"}} {
				if err := h.Set(t.Context(), x[0], x[0]+"/"+engine+"/"+x[1]); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	p.restart()
	v := p.values()
	if len(v.Permissions) != 2 || len(v.Workers.Of) != 2 || len(v.Workers.OfEngine) != 2 || len(p.h.History()) != 6 {
		t.Fatal(v)
	}
}

func TestTextAndLockedChoices(t *testing.T) {
	p := newPage(t)
	hand := p.h.As("")
	for _, s := range []string{"\x1b[2J", "a\x00b", "\n", "\xff", "a\u2028b", strings.Repeat("界", 501)} {
		plainFailure(t, hand.SetTestCommand(s))
	}
	for _, id := range []string{"soon", "auto", "future", "workers-usual/claude/claude-big"} {
		plainFailure(t, p.h.Set(t.Context(), "workers", id))
		plainFailure(t, p.h.Set(t.Context(), id, "on"))
	}
	plainFailure(t, p.h.Set(t.Context(), "heat", "heat/on"))
	if len(p.user)+len(p.project) != 0 {
		t.Fatal("unavailable choice saved")
	}
	for _, s := range []string{"O‘zbekcha Ўзбекча Русский 😀", strings.Repeat("界", 500)} {
		p.must(hand.SetTestCommand(s))
		p.restart()
		if p.values().Workers.TestCommand != s {
			t.Fatal("text changed")
		}
		hand = p.h.As("")
	}
}

func TestWriteFailures(t *testing.T) {
	p := newPage(t)
	disk := errors.New("private {disk}")
	put := p.needs.User.Put
	p.needs.User.Put = func(k string, b []byte) error {
		if k == "appearance" {
			return disk
		}
		return put(k, b)
	}
	p.restart()
	plainFailure(t, p.h.Set(t.Context(), "appearance", "dark"))
	p.restart()
	if p.values().Appearance != "system" || len(p.h.History()) != 0 {
		t.Fatal("failed save counted")
	}
	p.user["navigation-history"] = []byte(`{"version":42}`)
	p.must(p.h.Set(t.Context(), "navigation", "icons"))
	if !bytes.Equal(p.user["navigation-history"], []byte(`{"version":42}`)) {
		t.Fatal("history overwritten")
	}
	if s, _ := p.find("navigation"); !strings.Contains(s.Note, "history") {
		t.Fatal("missing history warning")
	}
}

func TestVolume(t *testing.T) {
	if testing.Short() {
		t.SkipNow()
	}
	p := newPage(t)
	begin := time.Now()
	for i := range 1000 {
		p.must(p.h.Set(t.Context(), "appearance", []string{"dark", "light"}[i%2]))
	}
	t.Log("1000 saves", time.Since(begin))
	p.restart()
	if len(p.h.History()) != 20 || p.values().Appearance != "light" {
		t.Fatal("history or value lost")
	}
	models := make([]Model, 10000)
	for i := range models {
		models[i] = Model{ID: fmt.Sprint(i), Name: fmt.Sprint(i)}
	}
	p.needs.Models = func(context.Context, string) ([]Model, error) { return models, nil }
	p.restart()
	begin = time.Now()
	p.must(p.h.Set(t.Context(), "start", "start/claude/9999"))
	p.restart()
	s, _ := p.find("start")
	if len(s.Parts[1].Options) != 10001 || p.values().Start.Model != "9999" {
		t.Fatal("missing model")
	}
	t.Log("10000 models, select, restart and list", time.Since(begin))
	p.user["start"] = []byte(`{"future":"` + strings.Repeat("x", 4<<20) + `"}`)
	begin = time.Now()
	_, err := p.h.Values()
	plainFailure(t, err)
	t.Log("4 MiB unknown record", time.Since(begin))
}

// A Store owns the atomic replacement. Capture each Put, including history,
// migration marks and resets, to replay both complete and torn records.
func TestRestartAtEveryWrite(t *testing.T) {
	if testing.Short() {
		t.SkipNow()
	}
	p := newPage(t)
	p.needs.Modes = func(context.Context, string) ([]Mode, error) { return []Mode{{ID: "ask", Name: "Ask"}}, nil }
	p.needs.Degrees = func() bool { return true }
	type write struct {
		project bool
		key     string
		data    []byte
	}
	var writes []write
	trace := func(s fakeStore, project bool) Store {
		store := s.store()
		store.Put = func(k string, b []byte) error {
			writes = append(writes, write{project, k, bytes.Clone(b)})
			s[k] = b
			return nil
		}
		return store
	}
	p.needs.User = trace(p.user, false)
	p.needs.Project = trace(p.project, true)
	p.restart()
	defaults := p.values()
	groups, err := p.h.List(t.Context())
	p.must(err)
	options := map[string]string{
		"start": "start/claude/claude-big/high", "workers": "workers/claude/claude-small",
		"permissions": "permissions/claude/ask", "memory": "off", "claude-services": "on",
		"workers-at-once": "3", "workers-of-engine": "workers-of-engine/claude/4",
		"worker-minutes": "30", "worker-silence": "0", "test-command": "test-command/make%20test",
		"appearance": "dark", "navigation": "icons", "status-arrangement": "repository",
		"movement": "off", "engines": "engines/codex/off", "accounts": "accounts/codex/two",
		"open-web": "on", "notices": "off", "updates": "off", "crash-reports": "never", "heat": "heat/from/80",
	}
	for _, g := range groups {
		for _, s := range g.Settings {
			before := p.values()
			if s.PerProject {
				p.must(p.h.As("").OnlyHere(s.ID, true))
				p.restart()
			}
			click := func() {
				if s.ID == "status-line" {
					p.must(p.h.As("").ShowInStatusLine("clock", true))
					return
				}
				p.must(p.h.Set(t.Context(), s.ID, options[s.ID]))
			}
			click()
			want := p.values()
			if reflect.DeepEqual(before, want) {
				t.Fatalf("%s unchanged", s.ID)
			}
			n := len(p.h.History())
			p.restart()
			click()
			p.restart()
			if !reflect.DeepEqual(p.values(), want) || len(p.h.History()) != n {
				t.Fatalf("repeat changed %s", s.ID)
			}
			delete(options, s.ID)
		}
	}
	if len(options) != 0 {
		t.Fatal(options)
	}
	p.must(p.h.As("").ResetAll())
	p.restart()
	if !reflect.DeepEqual(p.values(), defaults) {
		t.Fatal("defaults lost")
	}
	_, err = p.h.TakeOver(t.Context(), Earlier{More: &EarlierMore{}, Heat: &Heat{}})
	p.must(err)
	begin := time.Now()
	cuts := 0
	replay := newPage(t)
	for _, w := range writes {
		store := replay.user
		if w.project {
			store = replay.project
		}
		for i := range len(w.data) {
			cuts++
			torn := bytes.Clone(w.data[:i])
			store[w.key] = torn
			switch {
			case strings.HasSuffix(w.key, "-history"):
				replay.h.wrote(w.project, strings.TrimSuffix(w.key, "-history"), nil, nil)
			case strings.HasPrefix(w.key, "taken-"):
				replay.restart()
				_, err := replay.h.TakeOver(t.Context(), Earlier{More: &EarlierMore{}, Heat: &Heat{}})
				plainFailure(t, err)
			default:
				replay.restart()
				_, err := replay.h.Values()
				plainFailure(t, err)
				plainFailure(t, replay.h.As("").Reset(w.key))
			}
			if !bytes.Equal(store[w.key], torn) {
				t.Fatalf("%s replaced at byte %d", w.key, i)
			}
		}
		store[w.key] = w.data
		replay.restart()
		replay.values()
	}
	t.Logf("%d complete writes and %d cuts in %s", len(writes), cuts, time.Since(begin))
}

func TestPartialAnswers(t *testing.T) {
	p := newPage(t)
	down := errors.New("private {failure}")
	p.needs.Models = func(context.Context, string) ([]Model, error) { return []Model{{ID: "partial", Name: "Partial"}}, down }
	p.needs.TestCommands = func(context.Context) ([]string, error) { return []string{"partial"}, down }
	p.restart()
	plainFailure(t, p.h.Set(t.Context(), "start", "start/claude/partial"))
	plainFailure(t, p.h.Set(t.Context(), "test-command", "test-command/partial"))
	if len(p.h.History()) != 0 {
		t.Fatal("saved a partial answer")
	}
	p.needs.TestCommands = func(context.Context) ([]string, error) { p.h.Connect(Needs{}); return []string{"private"}, nil }
	p.restart()
	groups, err := p.h.List(t.Context())
	plainFailure(t, err)
	if len(groups) != 0 {
		t.Fatal("previous project still shown")
	}
}

func TestLateDiskError(t *testing.T) {
	p := newPage(t)
	p.needs.User.Put = func(k string, b []byte) error {
		p.user[k] = b
		return errors.New("private {failure}")
	}
	p.restart()
	err := p.h.Set(t.Context(), "appearance", "dark")
	plainFailure(t, err)
	p.restart()
	if p.values().Appearance != "dark" || strings.Contains(err.Error(), "not changed") {
		t.Fatal("reported a rollback after replacement")
	}
}

func TestHeatOffers(t *testing.T) {
	p := newPage(t)
	p.needs.Degrees = func() bool { return true }
	p.restart()
	_, err := p.h.TakeOver(t.Context(), Earlier{Heat: &Heat{From: 82.5, Until: 72}})
	p.must(err)
	p.must(p.click("heat", "From", "82.5 °C"))
	if p.values().Heat.Until != 72 {
		t.Fatal("lost lower temperature")
	}
	plainFailure(t, p.h.Set(t.Context(), "heat", "heat/from/77"))
	p.must(p.h.Set(t.Context(), "heat", "heat/off"))
	plainFailure(t, p.h.Set(t.Context(), "heat", "heat/from/85"))
}

func TestUnreadFallback(t *testing.T) {
	p := newPage(t)
	p.must(p.h.As("").OnlyHere("memory", true))
	p.user["memory"] = []byte(`"future"`)
	plainFailure(t, p.h.As("").OnlyHere("memory", false))
	p.restart()
	if !p.values().Memory {
		t.Fatal("lost the project choice")
	}
	p.user["engines"] = []byte(`{"version":2}`)
	plainFailure(t, p.h.Set(t.Context(), "start", "start/claude"))
	if p.user["start"] != nil {
		t.Fatal("accepted an engine whose availability was unknown")
	}
}

func replacementOption(t *testing.T, groups []Group) (string, string) {
	t.Helper()
	for _, g := range groups {
		for _, s := range g.Settings {
			if s.Kind != KindChoice {
				continue
			}
			for _, part := range s.Parts {
				for _, o := range part.Options {
					if o.Name == "Replace with default" {
						return s.ID, o.ID
					}
				}
			}
		}
	}
	t.Fatal("no way to replace an unknown setting")
	return "", ""
}

func TestReplaceUnknownSetting(t *testing.T) {
	p := newPage(t)
	want := p.values().StatusLine
	p.user["status-line"] = []byte(`[{"id":"future","on":true}]`)
	var down bool
	get := p.needs.User.Get
	p.needs.User.Get = func(id string) ([]byte, error) {
		if down && id == "status-line" {
			return nil, errors.New("private disk error")
		}
		return get(id)
	}
	p.restart()
	groups, err := p.h.List(t.Context())
	plainFailure(t, err)
	id, option := replacementOption(t, groups)
	if id != "status-line" {
		t.Fatal(id)
	}
	down = true
	plainFailure(t, p.h.Set(t.Context(), id, option))
	down = false
	p.user[id] = []byte(`[{"id":"newer","on":true}]`)
	plainFailure(t, p.h.Set(t.Context(), id, option))
	groups, err = p.h.List(t.Context())
	plainFailure(t, err)
	id, option = replacementOption(t, groups)
	p.must(p.h.Set(t.Context(), id, option))
	p.restart()
	if got := p.values().StatusLine; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestReplaceUnknownUserSettingUnderProjectChoice(t *testing.T) {
	p := newPage(t)
	p.user["memory"] = []byte(`"future"`)
	p.project["memory"] = []byte(`"off"`)
	p.restart()
	groups, err := p.h.List(t.Context())
	p.must(err)
	id, option := replacementOption(t, groups)
	p.must(p.h.Set(t.Context(), id, option))
	if p.values().Memory {
		t.Fatal("lost the project choice")
	}
	p.must(p.h.As("").OnlyHere("memory", false))
	if !p.values().Memory {
		t.Fatal("did not restore the user default")
	}
}
