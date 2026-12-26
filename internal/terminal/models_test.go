package terminal

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/device"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// slowly is the list of the engines as it comes: put says what is known now.
type slowly struct {
	mu   sync.Mutex
	all  []Engine
	err  error
	asks int
}

func (l *slowly) put(err error, all ...Engine) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.all, l.err = all, err
}

func (l *slowly) asked() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.asks
}

func (l *slowly) give(context.Context) ([]Engine, Choice, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asks++
	return slices.Clone(l.all), Choice{}, l.err
}

// The models that are known can be chosen at once; the others and the efforts come beside them.
func TestModelsAreChosenWhileOthersCome(t *testing.T) {
	w, needs := joined()
	whole, _, _ := needs.Engines(context.Background())
	list := &slowly{}
	list.put(nil, Engine{ID: "one", Name: "Engine One", Coming: true, Models: []Model{{ID: "large", Name: "Large"}, {ID: "small", Name: "Small"}}},
		Engine{ID: "two", Name: "Engine Two", Coming: true})
	needs.Engines = list.give
	s := sit(t, needs)
	s.sees("Engine One")
	if strings.Contains(s.glass.text(), "Looking for the engines") {
		t.Fatal("it is still looking")
	}
	s.tap("[ Model and effort ]")
	s.sees("Its models are still being asked for.")
	s.tap("Large")
	s.sees("● Large")
	s.sees("What this model offers is still being asked for.")
	s.show("WHILE THEY COME")
	list.put(nil, whole...)
	s.sees("Swift")
	s.sees("● Large")
	s.sees("● Thorough")
	s.loses("still being asked for")
	s.show("ALL ARE THERE")
	asks := list.asked()
	time.Sleep(3 * enginesAgain)
	if now := list.asked(); now != asks {
		t.Errorf("asked %d times more", now-asks)
	}
	s.tap("[ Close ]")
	s.gone("[ Close ]")
	s.sent(s.say(w, "go"), "", "one", "large", "h") // as the window shows it
	s.ends(w, Event{Kind: Finished})
}

// An engine that has named nothing until all have failed is not offered, and the page says
// how it stands.
func TestEnginesThatNeverCome(t *testing.T) {
	_, needs := joined()
	list := &slowly{}
	list.put(nil, Engine{ID: "one", Name: "Engine One", Coming: true}, Engine{ID: "two", Name: "Engine Two", Coming: true, Models: []Model{{ID: "swift", Name: "Swift"}}})
	needs.Engines = list.give
	needs.EngineStates = func(context.Context) ([]EngineState, error) {
		if list.asked() < 3 {
			return []EngineState{{ID: "one", Name: "Engine One", Usable: true}}, nil
		}
		return []EngineState{{ID: "one", Name: "Engine One", Sentence: "Installed, but not signed in."}}, nil
	}
	s := sit(t, needs)
	s.menu("Model and effort")
	s.sees("Its models are still being asked for.")
	s.until("ask again", func() bool { return list.asked() >= 3 })
	list.put(errors.New("none"))
	s.sees("Installed, but not signed in.")
	s.loses("still being asked for")
	if text := s.glass.text(); strings.Contains(text, "Swift") || strings.Contains(text, "could not be listed") {
		t.Errorf("a list that failed:\n%s", text)
	}
}

// When the engines are asked for twice and the newer asking fails, the older one goes on.
// The effort of the settings stays with their model before the efforts are known.
func TestAnOlderAskingGoesOn(t *testing.T) {
	_, needs := joined()
	coming := Engine{ID: "one", Name: "Engine One", Coming: true, Models: []Model{{ID: "large", Name: "Large"}}}
	needs.Engines = func(context.Context) ([]Engine, Choice, error) { return []Engine{coming}, Choice{}, nil }
	frame(needs, 100, 30, func(w *window) {
		w.lists, w.listing = 2, 1
		w.askEngines(1, nil, 0)
		(<-w.posts)()
		if w.listing != 1 {
			t.Error("nobody asks any more")
		}
		w.choice = Choice{EngineID: "one", ModelID: "large", Effort: "h"}
		w.actOn("model.0.0")
		for w.busy {
			(<-w.posts)()
		}
		if w.choice.Effort != "h" {
			t.Errorf("the effort is lost: %+v", w.choice)
		}
	})
}

// What is known already is not taken away while it is asked again.
func TestKnownModelsStay(t *testing.T) {
	_, needs := joined()
	whole, _, _ := needs.Engines(context.Background())
	list := &slowly{}
	list.put(nil, whole...)
	needs.Engines = list.give
	s := sit(t, needs)
	s.sees("Engine One Large Thorough")
	list.put(nil, Engine{ID: "one", Name: "Engine One", Coming: true}, Engine{ID: "three", Name: "Engine Three", Coming: true})
	asks := list.asked()
	s.menu("Model and effort")
	s.until("ask again", func() bool { return list.asked() > asks+1 })
	s.sees("● Thorough")
	if strings.Contains(s.glass.text(), "Engine Three") {
		t.Error("an engine that was left out is offered again")
	}
}

// The page stays where the user has it when engines come above and below, and Enter presses
// the row that is shown.
func TestThePageStaysWhileEnginesCome(t *testing.T) {
	_, needs := joined()
	models := func(name string) (all []Model) {
		for _, c := range "abcdefghijklmnopqrst" {
			all = append(all, Model{ID: name + string(c), Name: name + string(c)})
		}
		return all
	}
	needs.Two.Choose = func(context.Context, string, Choice, Choice) error { return nil }
	one := Engine{ID: "one", Name: "Engine One", Usual: "Ma", Models: models("M")}
	for name, how := range map[string]func(*window){
		"one":        func(*window) {},
		"the second": func(w *window) { w.page.ofSecond = true },
		"a pair":     func(w *window) { w.second = Choice{EngineID: "one", ModelID: "Mb"} },
	} {
		t.Run(name, func(t *testing.T) {
			late := Engine{ID: "two", Name: "Engine Two", Coming: true}
			frame(needs, 100, 30, func(w *window) {
				w.engines, w.lists, w.listing = []Engine{late, one}, 1, 1
				w.choice = Choice{EngineID: "one"}
				w.page = &page{kind: enginesPage, show: -1}
				how(w)
				w.paint()
				for w.page.scroll(6); !strings.HasPrefix(w.page.shown[w.page.first].Label, "M"); w.page.scroll(1) { // a row that stays
					w.paint()
				}
				w.paint()
				top := w.page.shown[w.page.first].Label
				w.page.keys, w.page.selected = true, slices.IndexFunc(w.page.shown, func(r screen.Row) bool { return r.Label == "Ml" })
				w.paint()
				late.Coming, late.Models = false, models("N")
				w.takeEngines([]Engine{late, one}, w.choice)
				w.paint()
				if now := w.page.shown[w.page.first].Label; now != top {
					t.Errorf("the top was %q and is %q", top, now)
				}
				if now := w.page.shown[w.page.selected].Label; now != "Ml" || !w.page.keys {
					t.Errorf("Enter would press %q", now)
				}
				w.happened(device.Event{Kind: device.Enter}, true)
				for w.busy {
					(<-w.posts)()
				}
				if w.page.ofSecond && w.second.ModelID != "Ml" || !w.page.ofSecond && w.choice.ModelID != "Ml" {
					t.Errorf("Enter chose %+v and %+v", w.choice, w.second)
				}
			})
		})
	}
}

// The last line says everything else in fewer words before it cuts the name of a model.
func TestModelIsNotCut(t *testing.T) {
	_, needs, _, _ := two()
	line := func(cols int, how func(*window)) string {
		rows := strings.Split(frame(needs, cols, 30, func(w *window) {
			w.engines, w.choice, _ = needs.Engines(context.Background())
			w.project.Name, w.web, w.full = "garden-with-a-long-name", "x", "context 12%"
			for i := range w.engines {
				w.engines[i].Models[0].Name = "Remarkable " + w.engines[i].Models[0].Name
			}
			asked := w.now().Add(-80 * time.Minute)
			w.main.turn = &turn{began: true, cancel: func() {}, since: asked}
			w.question(w.main, w.main.turn, Event{Kind: Question, QuestionID: "q", Text: "Dig?", At: asked, Choices: []QuestionChoice{{ID: "y", Label: "Yes"}}})
			w.draft.Set("some words")
			how(w)
		}), "\n")
		return rows[len(rows)-1]
	}
	one := func(*window) {}
	pair := func(w *window) { w.second = swift }
	worker := func(w *window) {
		k := &talk{job: &job{title: "Build", with: swift}, turn: w.main.turn, entries: w.main.entries}
		w.jobs, w.at = []*talk{k}, k
	}
	for cols := 30; cols <= 160; cols++ {
		if l := line(cols, one); !strings.Contains(l, "Remarkable Large") {
			t.Errorf("one, %d: %q", cols, l)
		}
		if l := line(cols, worker); !strings.Contains(l, "Remarkable Swift") {
			t.Errorf("worker, %d: %q", cols, l)
		}
		if l := line(cols, pair); cols >= 44 && (!strings.Contains(l, "Remarkable Large") || !strings.Contains(l, "+ ") || !strings.Contains(l, "Remarkable Swift")) {
			t.Errorf("two, %d: %q", cols, l)
		}
	}
	for _, cols := range []int{30, 44, 60, 80, 100, 130} {
		t.Logf("%d\n%s\n%s\n%s", cols, line(cols, one), line(cols, pair), line(cols, worker))
	}
}

func TestLookAtOneEngine(t *testing.T) {
	_, needs := joined()
	looked := make(chan string, 1)
	needs.EngineStates = func(context.Context) ([]EngineState, error) {
		return []EngineState{{ID: "one", Name: "Engine One", Usable: true, Sentence: "Ready."}, {ID: "two", Name: "Engine Two", Sentence: "Not looked at yet."}}, nil
	}
	needs.LookAtEngine = func(_ context.Context, id string) (EngineState, error) {
		looked <- id
		return EngineState{ID: "two", Name: "Engine Two", Usable: true, Sentence: "Signed in."}, nil
	}
	s := sit(t, needs)
	s.tap("[ Actions ]", "  Engines and limits", "[ Look at Engine Two now ]")
	s.did(looked, "two")
	s.sees("Signed in.")
	s.sees("Ready.")
	s.loses("Not looked at yet.")
}

// A model that is chosen while the first reply is coming is kept as soon as the conversation
// has an ID, so the page shows it too.
func TestModelChosenInTheFirstReply(t *testing.T) {
	w, needs, chosen, _ := two()
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.say(w, "first")
	s.post(func(w *window) { w.choose(Choice{EngineID: "one", ModelID: "small"}) }) // in a list that is open beside
	s.lastHas("Engine One Small")
	select {
	case c := <-chosen:
		t.Fatalf("told without a conversation: %+v", c)
	default:
	}
	w.stream <- Event{Kind: TextPiece, Conversation: "c1", Text: "Yes."}
	if c := <-chosen; c.conversation != "c1" || c.lead.ModelID != "small" {
		t.Fatalf("told %+v", c)
	}
	s.ends(w, Event{Kind: Finished, Conversation: "c1"})
}

// What the page chooses for a conversation that is open here counts for the next message
// from here, also when it comes while something is being changed.
func TestModelOfThePage(t *testing.T) {
	w, needs, _, _ := two()
	news := make(chan News)
	defer close(news)
	needs.News = func(context.Context) <-chan News { return news }
	needs.Follow = func(context.Context, string) (<-chan Event, bool) { return nil, false }
	needs.OpenConversation = func(context.Context, string) ([]Past, error) {
		return []Past{{FromUser: true, Text: "Before", Choice: Choice{EngineID: "one", ModelID: "large"}}, {Pieces: inOne("Yes.")}}, nil
	}
	s := sit(t, needs)
	s.tap("[ Go on with: Name the project's parts ]")
	s.sees("Yes.")
	s.lastHas("Engine One Large")
	hold := make(chan bool)
	s.post(func(w *window) { w.change("", func() (func(), error) { <-hold; return func() {}, nil }) })
	news <- News{Conversation: "c1", Kind: PairChanged, Lead: Choice{EngineID: "one", ModelID: "small"}}
	time.Sleep(20 * time.Millisecond) // it is heard while the change is on its way
	close(hold)
	s.lastHas("Engine One Small")
	if m := s.say(w, "next"); m.Engine != "one" || m.Model != "small" {
		t.Fatalf("sent %+v", m)
	}
	s.ends(w, Event{Kind: Finished})
}

// IDs are never shown, neither before the list of the engines has come nor afterwards.
func TestNamesNotIDs(t *testing.T) {
	w := &window{main: &talk{}}
	if got := w.factsLine(Facts{Engine: "claude", Model: "haiku"}); got != "Claude Code · Haiku" {
		t.Error(got)
	}
	w.engines = []Engine{{ID: "claude", Name: "Claude Code", Models: []Model{{ID: "default", Name: "Default", Stands: "Opus 5.6"}, {ID: "opus", Name: "Opus 5.6"}, {ID: "h", Name: "Haiku 5.5"}}}}
	for model, want := range map[string]string{"claude-opus-5-6": "Opus 5.6", "claude-haiku-5-5-20261001": "Haiku 5.5", "claude-opus-4-1": "Claude Opus 4.1", "h": "Haiku 5.5"} {
		if _, got := w.named("claude", model); got != want {
			t.Errorf("%s: %s", model, got)
		}
	}
	if got := w.stoodFor(Facts{Engine: "claude", Model: "Default"}); got != "Opus 5.6" {
		t.Error(got)
	}
	if got := w.nameOf(Choice{EngineID: "claude", ModelID: "default"}); got != "Claude Code Default, now Opus 5.6" {
		t.Error(got)
	}
	if got := w.journalWords("A turn with claude started."); got != "A turn with Claude Code started." {
		t.Error(got)
	}
	if got := w.journalWords("Work on claude started."); got != "Work on claude started." {
		t.Error(got)
	}
	if a, b := once("Fable weekly Fable weekly"), once("5h limit"); a != "Fable weekly" || b != "5h limit" {
		t.Error(a, b)
	}
}

// While the engines are being asked, nothing is said to be missing.
func TestEnginesStillAsked(t *testing.T) {
	_, needs := joined()
	show := func(listing int, setup string) string {
		return frame(needs, 100, 30, func(w *window) {
			w.listing, w.setup = listing, setup
			w.engines = []Engine{{ID: "one", Name: "Engine One"}}
			w.states = []EngineState{{ID: "two", Name: "Engine Two", Usable: true}}
			w.page = &page{kind: enginesPage, show: -1}
		})
	}
	if text := show(1, ""); strings.Count(text, "Its models are still being asked for.") != 2 || strings.Contains(text, "could not") {
		t.Fatal(text)
	}
	if text := show(1, "Installing Engine Two"); strings.Count(text, "Installing Engine Two") < 2 {
		t.Fatal(text)
	}
	if text := show(0, ""); !strings.Contains(text, "It has not told its models.") || !strings.Contains(text, "Its models could not be read.") {
		t.Fatal(text)
	}
	if text := frame(needs, 100, 30, func(w *window) { w.listing = 1 }); !strings.Contains(text, "Looking for the engines") {
		t.Fatal(text)
	}
}

// One mark says what is chosen; the keys have another one, only after a key.
func TestOneMarkForWhatIsChosen(t *testing.T) {
	_, needs := newWorld("garden")
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.pass(time.Second)
	s.click("[ Model and effort ]")
	s.sees("● Large")
	s.pass(time.Second)
	s.click("Swift")
	s.sees("● Swift")
	s.sees("● high")
	if n := strings.Count(s.glass.text(), "●"); n != 2 || strings.Contains(s.glass.text(), "›") || strings.Contains(s.glass.all.String(), "\x1b[7m") {
		t.Fatalf("more than one mark for the model and one for the effort:\n%s", s.glass.text())
	}
	s.press("\x1b[B")
	s.sees("›")
}

func TestOneNameForAModel(t *testing.T) {
	w := &window{main: &talk{}, engines: []Engine{{ID: "codex", Name: "Codex", Models: []Model{
		{ID: "gpt-5.6-luna", Name: "5.6 Luna"}, {ID: "gpt-6-luna", Name: "6 Luna"}}}}}
	for _, model := range []string{"gpt-6-luna", "GPT 6 Luna", "6 Luna"} {
		if got := w.factsLine(Facts{Engine: "codex", Model: model}); got != "Codex · 6 Luna" {
			t.Errorf("%s: %s", model, got)
		}
	}
	if got := w.factsLine(Facts{Engine: "Codex", Model: "GPT 5.6 Luna"}); got != "Codex · 5.6 Luna" {
		t.Error(got)
	}
	if got := w.factsLine(Facts{Engine: "other", Model: "GPT 7"}); got != "other · GPT 7" {
		t.Error(got)
	}
}

// The page of the models names every engine, also those that cannot be chosen.
func TestMissingEngines(t *testing.T) {
	_, needs := permitted()
	needs.EngineStates = func(context.Context) ([]EngineState, error) {
		return []EngineState{{Name: "Engine One", Usable: true, Sentence: "Ready."}, {ID: "two", Name: "The Second", Usable: true},
			{ID: "three", Name: "Engine Three", Sentence: "Not installed on this computer."},
			{ID: "four", Name: "Engine Four", Usable: true, Sentence: "Ready."}}, nil
	}
	s := sit(t, needs)
	s.sees("Engine One")
	s.tap("[ Model and effort ]")
	s.sees("Not installed on this computer.")
	s.sees("Its models could not be read.") // until then they are still being asked for
	s.show("MODELS")
	text := s.glass.text()
	if !strings.Contains(text, "Its models could not be read.") || strings.Contains(text, "The Second") || strings.Contains(text, "Ready.") {
		t.Fatalf("the engines are told wrongly:\n%s", text)
	}
	if strings.Contains(text, "It counts for") {
		t.Fatal("the permissions are still on this page")
	}
	s.tap("Engine Three") // nothing to choose
	s.sees("Not installed on this computer.")
	s.tap("[ Engines and limits ]")
	s.sees("[ Look again ]")

	needs.Engines = func(context.Context) ([]Engine, Choice, error) { return nil, Choice{}, errors.New("none") }
	s = sit(t, needs)
	s.tap("[ Model and effort ]")
	s.sees("Not installed on this computer.")
	s.sees("The Second")
}

// The model of one conversation is the same in all windows: what is chosen here is told,
// without a mode that nobody chose, and what is chosen elsewhere is taken over.
func TestOneModelInAllWindows(t *testing.T) {
	w, needs, chosen, _ := two()
	news := make(chan News)
	defer close(news)
	needs.News = func(context.Context) <-chan News { return news }
	needs.OpenConversation = func(context.Context, string) ([]Past, error) {
		return []Past{{FromUser: true, Text: "first"}, {Pieces: inOne("Yes.")}}, nil
	}
	s := sit(t, needs)
	s.sees("Engine One Large")
	s.say(w, "first")
	s.ends(w, Event{Kind: Finished, Conversation: "c1"})
	s.menu("Model and effort")
	s.tap("  Small", "[ Close ]")
	if c := <-chosen; c.conversation != "c1" || c.lead != (Choice{EngineID: "one", ModelID: "small"}) || c.second != (Choice{}) {
		t.Fatalf("told %+v", c)
	}
	news <- News{Conversation: "c1", Kind: PairChanged, Lead: Choice{EngineID: "two", ModelID: "swift", Effort: "low", Permission: "ask"}}
	s.lastHas("Engine Two Swift")
	w.stream = make(chan Event)
	if m := s.say(w, "next"); m.Engine != "two" || m.Model != "swift" || m.Permission != "ask" {
		t.Fatalf("sent %+v", m)
	}
	s.ends(w, Event{Kind: Finished})
}

// A message that another window has sent moves the choice here too, once the one that was
// made here has been used.
func TestModelOfTheLastMessage(t *testing.T) {
	_, needs := joined()
	for _, unsent := range []bool{false, true} {
		var s *seat
		past := []Past{{FromUser: true, Text: "Before", Choice: Choice{EngineID: "one", ModelID: "large"}}, {Pieces: inOne("Yes.")}}
		var mu sync.Mutex
		news := make(chan News)
		needs.News = func(context.Context) <-chan News { return news }
		needs.Follow = func(context.Context, string) (<-chan Event, bool) { return nil, false }
		needs.OpenConversation = func(context.Context, string) ([]Past, error) { mu.Lock(); defer mu.Unlock(); return past, nil }
		s = sit(t, needs)
		s.tap("[ Go on with: Name the project's parts ]")
		s.sees("Yes.")
		s.post(func(w *window) { w.choose(Choice{EngineID: "one", ModelID: "small"}) })
		s.lastHas("Engine One Small")
		s.post(func(w *window) { w.unsent = unsent })
		mu.Lock()
		past = append(slices.Clone(past), Past{FromUser: true, Text: "From there", Choice: Choice{EngineID: "two", ModelID: "swift"}}, Past{Pieces: inOne("Done.")})
		mu.Unlock()
		news <- News{Conversation: "c1", Kind: ReplyEnded}
		s.sees("Done.")
		if unsent {
			s.lastHas("Engine One Small")
		} else {
			s.lastHas("Engine Two Swift")
		}
		close(news)
	}
}

// A message that was refused because another window was first keeps the model that was
// chosen for it.
func TestRefusedMessageKeepsItsModel(t *testing.T) {
	b, w, s := together(t)
	s.open("Fix the date")
	s.sees("First words.")
	s.post(func(w *window) { w.choose(Choice{EngineID: "one", ModelID: "small"}) })
	s.lastHas("Engine One Small")
	s.say(w, "mine")
	b.set(nil, Past{FromUser: true, Text: "Before"}, Past{Pieces: inOne("First words.")},
		Past{FromUser: true, Text: "theirs", Choice: Choice{EngineID: "two", ModelID: "swift"}}, Past{Pieces: inOne("Theirs is done.")})
	b.news <- News{Conversation: "c2", Kind: ReplyBegan}
	b.news <- News{Conversation: "c2", Kind: ReplyEnded}
	w.stream <- Event{Kind: Failed, Text: "A reply is coming already."}
	close(w.stream)
	s.sees("Your message is in the box again.")
	s.sees("Theirs is done.")
	s.lastHas("Engine One Small")
	w.stream = make(chan Event)
	s.pass(time.Second)
	s.click("[ Send ]")
	if m := <-w.sent; m.Text != "mine" || m.Engine != "one" || m.Model != "small" {
		t.Fatalf("sent %+v", m)
	}
	<-w.turn
	close(w.stream)
}
