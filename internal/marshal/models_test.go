package marshal

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// The terminal is told at once which engines there are, with a word that more is coming, and
// then their models.
func TestTerminalIsToldEarly(t *testing.T) {
	alone(t)
	e := slow{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9)}, make(chan struct{}), new(atomic.Int32)}
	r := beginWith(t, e, t.TempDir(), t.TempDir())
	defer r.close()
	needs := r.needsOfTerminal(nil)
	began := time.Now()
	all, _, err := needs.Engines(t.Context())
	if err != nil || len(all) == 0 || !all[0].Coming || time.Since(began) > 2*time.Second {
		t.Fatalf("after %v: %+v %v", time.Since(began), all, err)
	}
	close(e.may)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		all, _, err = needs.Engines(t.Context())
		if err == nil && len(all) > 0 && !all[0].Coming && len(all[0].Models) > 0 {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("the models did not come: %+v %v", all, err)
		}
	}
}

// An engine that has told its list and has no choice of models is not one that is still asked.
func TestNoChoiceOfModels(t *testing.T) {
	alone(t)
	r := beginWith(t, planning{playedEngine: &playedEngine{Head: engines.New()}}, t.TempDir(), t.TempDir())
	defer r.close()
	p := visit(t, r)
	p.until("a list without models", func(f frame) bool {
		_, model, _ := strings.Cut(f.raw, `"model":{"chosenBy"`)
		model, _, _ = strings.Cut(model, "}")
		return f.Marshal.Provider == "claude" && strings.Contains(model, `"options":[]`)
	})
	if e := toWebEngine(offer{}); e.Models != nil {
		t.Fatalf("one that was not asked has a list: %+v", e)
	}
}

// The terminal names the engine that is open at once, and another of its models can be chosen
// while the lists are still being read. The engine is set to it before the message.
func TestFirstModelInTheTerminal(t *testing.T) {
	r, e := slowly(t, t.TempDir(), t.TempDir())
	defer r.close()
	needs, began := r.needsOfTerminal(nil), time.Now()
	named := time.Duration(0)
	for {
		all, _, err := needs.Engines(t.Context())
		if err != nil || len(all) != 1 || !all[0].Coming {
			t.Fatalf("after %v: %+v %v", time.Since(began), all, err)
		}
		if named == 0 {
			if named = time.Since(began); named > time.Second || all[0].Name != "Played" {
				t.Errorf("the engine was named after %v: %+v", named, all[0])
			}
		}
		if slices.ContainsFunc(all[0].Models, func(m terminal.Model) bool { return m.Name == "Played Small" }) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	took := time.Since(began)
	t.Logf("the engine was named after %v, and its models after %v", named, took)
	if took > playedStart+time.Second {
		t.Errorf("no model could be chosen before %v", took)
	}
	needs.GetReady(t.Context(), terminal.Next{Lead: terminal.Choice{EngineID: "played", ModelID: "small"}})
	time.Sleep(playedChange + soon)
	began = time.Now()
	var first time.Duration
	for ev := range needs.Send(t.Context(), terminal.Message{Text: "Now", Engine: "played", Model: "small"}) {
		if ev.Kind == terminal.Failed {
			t.Fatal(ev.Text)
		}
		if ev.Kind == terminal.TextPiece && first == 0 {
			first = time.Since(began)
		}
	}
	if first == 0 || first > playedWord+soon {
		t.Errorf("the first word came after %v", first)
	}
	if r.modelsRead() {
		t.Fatal("the models were read before the message, so this shows nothing")
	}
	if all := e.chats(r.opened.Folder); all[0].Model != "" {
		t.Errorf("not the engine that waited: %+v", all)
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) { // and the asking ends
		all, _, err := needs.Engines(t.Context())
		if err != nil || len(all) != 1 || time.Now().After(end) {
			t.Fatalf("the whole list did not come: %+v %v", all, err)
		}
		if !all[0].Coming {
			if len(all[0].Models) != 8 || len(all[0].Models[0].Levels) != 3 {
				t.Errorf("not the whole list: %+v", all[0].Models)
			}
			return
		}
	}
}

// waking is two engines. Nobody is signed in to the first until SignIn, and the second needs
// long to tell its models.
type waking struct {
	twoEngines
	in  *atomic.Bool
	may chan struct{}
}

func (w waking) ModelsOf(ctx context.Context, engine, account string) (engines.Models, *engines.Failure) {
	if engine == "codex" {
		select {
		case <-w.may:
		case <-ctx.Done():
		}
		return engines.Models{Read: true, List: []engines.Model{{ID: "gpt", Name: "GPT"}}}, nil
	}
	if !w.in.Load() {
		return engines.Models{}, &engines.Failure{Text: "Nobody is signed in."}
	}
	return w.twoEngines.ModelsOf(ctx, engine, account)
}

func (w waking) SignIn(ctx context.Context, engine, account string) (engines.Account, *engines.Failure) {
	w.in.Store(true)
	return w.twoEngines.SignIn(ctx, engine, account)
}

// Who signs in while the engines are still being asked gets that engine, not the answer from
// before the sign-in.
func TestSignInWhileTheEnginesAreAsked(t *testing.T) {
	alone(t)
	e := waking{twoEngines{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9)}}, &atomic.Bool{}, make(chan struct{})}
	r := beginWith(t, e, t.TempDir(), t.TempDir())
	defer r.close()
	needs := r.needsOfTerminal(nil)
	if all, _, err := needs.Engines(t.Context()); err != nil || !slices.ContainsFunc(all, func(e terminal.Engine) bool { return e.Coming }) {
		t.Fatalf("nothing is asked: %+v %v", all, err)
	}
	for l := range needs.SignIn(t.Context(), "claude") {
		if l.Failed {
			t.Fatal(l.Line)
		}
	}
	close(e.may)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		all, _, err := needs.Engines(t.Context())
		if err != nil || time.Now().After(end) {
			t.Fatalf("%+v %v", all, err)
		}
		if slices.ContainsFunc(all, func(e terminal.Engine) bool { return e.Coming }) {
			continue
		}
		if len(all) != 2 || !slices.ContainsFunc(all, func(e terminal.Engine) bool { return e.ID == "claude" && len(e.Models) == 1 }) {
			t.Fatalf("not the engine of the sign-in: %+v", all)
		}
		return
	}
}

// another is the played engine with a second account, whose models are known only by name.
type another struct{ slow }

func (a another) Accounts() []engines.Account {
	return append(a.slow.Accounts(), engines.Account{Engine: "claude", Title: "Claude Code", ID: "second", Name: "second", SignIn: engines.SignedIn})
}

func (a another) Known(engine, account string) engines.Models {
	if engine != "claude" || account != "second" {
		return engines.Models{}
	}
	return engines.Models{List: []engines.Model{{ID: "own", Name: "Its Own"}}}
}

// The names of the models are those of the chosen account, in both windows and in the steps.
func TestModelsOfTheChosenAccount(t *testing.T) {
	alone(t)
	e := another{slow{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9)}, make(chan struct{}), new(atomic.Int32)}}
	r := beginWith(t, e, t.TempDir(), t.TempDir())
	defer r.close()
	if _, title := r.titlesOf("claude", "own"); title != "" {
		t.Fatalf("told of the usual account: %q", title)
	}
	groups, err := r.settings.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	option := ""
	for _, g := range groups {
		for _, s := range g.Settings {
			for _, part := range s.Parts {
				for _, o := range part.Options {
					if s.ID == "accounts" && strings.Contains(o.Name, "second") {
						option = o.ID
					}
				}
			}
		}
	}
	if err := r.settings.Set(t.Context(), "accounts", option); err != nil {
		t.Fatal(err)
	}
	p := visit(t, r)
	p.until("its model on the page", rawHas("Its Own"))
	all, _, err := r.needsOfTerminal(nil).Engines(t.Context())
	if err != nil || len(all) != 1 || !all[0].Coming || len(all[0].Models) != 1 || all[0].Models[0].Name != "Its Own" {
		t.Errorf("not in the terminal: %+v %v", all, err)
	}
	if _, title := r.titlesOf("claude", "own"); title != "Its Own" {
		t.Errorf("a step would say %q", title)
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

// A model that is chosen in one window is the one in the other, before any message.
func TestOneModelInAllWindows(t *testing.T) {
	r, d := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Look at it")
	f, _ = p.both("a reply", 1)
	all, _ := r.conversation.Conversations()
	id, window := all[0].ID, r.needsOfTerminal(nil)
	news := window.News(t.Context())

	p.press(f, map[string]any{"action": "model", "provider": "codex", "value": "mini"})
	for {
		if n := next(t, news); n.Kind == terminal.PairChanged {
			if n.Conversation != id || n.Lead.EngineID != "codex" || n.Lead.ModelID != "mini" || n.Second.EngineID != "" {
				t.Fatalf("the terminal heard %+v", n)
			}
			break
		}
	}
	if past, err := window.OpenConversation(t.Context(), id); err != nil || past[0].Choice.ModelID != "mini" {
		t.Fatalf("opened with another model: %+v %v", past, err)
	}
	for e := range window.Send(t.Context(), terminal.Message{Conversation: id, Text: "Go on"}) {
		if e.Kind == terminal.Failed {
			t.Fatal(e.Text)
		}
	}
	if o := d.last(t, "codex").order; o.Model != "mini" {
		t.Fatalf("the message of the terminal went to %q", o.Model)
	}

	if err := window.Two.Choose(t.Context(), id, terminal.Choice{EngineID: "claude", ModelID: "opus"}, terminal.Choice{}); err != nil {
		t.Fatal(err)
	}
	f = p.until("the choice of the terminal", func(f frame) bool {
		return f.Marshal.Provider == "claude" && len(f.Thread.Turns) == 2 && strings.Contains(f.raw, `"run":"ready"`)
	})
	n := d.count("claude")
	p.say(f, "And you")
	p.both("its reply", 3)
	if d.count("claude") != n+1 {
		t.Fatal("the message of the page went to another engine")
	}
}

// Where the chosen engine is not installed, one click lets another one answer.
func TestAnotherEngineForAMissingOne(t *testing.T) {
	r, d := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	d.gone = "codex"
	p, f := startPage(t, r)
	p.press(f, map[string]any{"action": "model", "provider": "codex", "value": "gpt"})
	f = p.until("Codex", func(f frame) bool { return f.Marshal.Provider == "codex" })
	p.say(f, "Look at it")
	f = p.until("the question", asks)
	p.decide(f, "Go on with Claude Code", "")
	if _, turn := p.both("the reply of the other", 1); !strings.Contains(turn.text(), "claude says yes.") {
		t.Fatalf("another one did not answer: %+v", turn)
	}
}

// slow is the played engine with a list of models that comes late.
type slow struct {
	*playedEngine
	may  chan struct{} // closed when the list may come
	asks *atomic.Int32
}

func (s slow) ModelsOf(ctx context.Context, engine, account string) (engines.Models, *engines.Failure) {
	if engine == "claude" {
		s.asks.Add(1)
		select {
		case <-s.may:
		case <-ctx.Done():
			return engines.Models{}, &engines.Failure{Text: "It did not answer."}
		}
	}
	return s.playedEngine.ModelsOf(ctx, engine, account)
}

// The page says that an engine is still asked, and its models come by themselves.
func TestModelsComeLate(t *testing.T) {
	alone(t)
	e := slow{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9)}, make(chan struct{}), new(atomic.Int32)}
	r := beginWith(t, e, t.TempDir(), t.TempDir())
	defer r.close()
	p := visit(t, r)
	f := p.until("that it is asked", rawHas("It is being asked."))
	if f.Marshal.Provider != "claude" || f.Conversation.Facts.Model.Current == "opus" {
		t.Fatalf("not an engine without models: %s", f.raw)
	}
	close(e.may)
	p.until("its models", func(f frame) bool {
		return f.Conversation.Facts.Model.Current == "opus" && !strings.Contains(f.raw, "It is being asked.")
	})
}

// An answer of the engines that came between two looks of a window is not lost.
func TestLateAnswerIsKept(t *testing.T) {
	alone(t)
	e := slow{&playedEngine{Head: engines.New()}, make(chan struct{}), new(atomic.Int32)}
	whole := beginWith(t, e, t.TempDir(), t.TempDir())
	defer whole.close()
	// The page of a whole Marshal asks beside the test, so this one has no page and counts alone.
	h := *whole.heads
	e.asks = new(atomic.Int32)
	h.engines = e
	r := &root{heads: &h, opened: whole.opened, life: t.Context()}
	if all, coming, err := r.offersSoon(t.Context()); err != nil || !coming || len(all) != 1 || all[0].models.Read {
		t.Fatalf("not one that is asked: %+v %v %v", all, coming, err)
	}
	r.asked.mu.Lock()
	done := r.asked.done
	r.asked.mu.Unlock()
	close(e.may)
	<-done
	if all, coming, err := r.offersSoon(t.Context()); err != nil || coming || len(all) != 1 || all[0].models.Usual != "opus" {
		t.Fatalf("the answer is lost: %+v %v %v", all, coming, err)
	}
	if n := e.asks.Load(); n != 1 {
		t.Fatalf("asked %d times", n)
	}
}
