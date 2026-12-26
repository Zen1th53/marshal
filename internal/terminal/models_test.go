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

// The last round goes on when a newer one has failed, and the effort of the settings stays
// with their model before the efforts are known.
func TestAnOlderRoundGoesOn(t *testing.T) {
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

// A conversation that was opened says what it goes on with before any list has come.
func TestOpenedConversationNamesItsEngine(t *testing.T) {
	_, needs := permitted()
	listed := make(chan struct{})
	t.Cleanup(func() { close(listed) })
	needs.Engines = func(context.Context) ([]Engine, Choice, error) { <-listed; return nil, Choice{}, errors.New("over") }
	needs.OpenConversation = func(context.Context, string) ([]Past, error) {
		return []Past{{FromUser: true, Text: "Which?", Choice: Choice{EngineID: "claude", ModelID: "claude-haiku-5-5"}}, {Pieces: inOne("This one.")}}, nil
	}
	s := sit(t, needs)
	s.sees("Looking for the engines")
	s.menu("Conversations")
	s.tap("Fix the date")
	s.sees("Claude Code Claude Haiku 5.5")
	s.loses("Looking for the engines")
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

// The open page of what has changed sees files that the user changes himself.
func TestSourcesAreReadAgain(t *testing.T) {
	_, needs := joined()
	var mu sync.Mutex
	var changed []Source
	needs.Work.Functions = func(context.Context) []Function { return nil }
	needs.Work.Sources = func(context.Context) ([]Source, error) { mu.Lock(); defer mu.Unlock(); return changed, nil }
	s := sit(t, needs)
	s.within(func(w *window) bool { w.openSources(); return true })
	s.sees("Nothing has changed here.")
	mu.Lock()
	changed = []Source{{ID: "w", Name: "Changes in no commit yet"}}
	mu.Unlock()
	s.within(func(w *window) bool { w.readAgain(); return true })
	s.sees("Changes in no commit yet")
}

func TestSpan(t *testing.T) {
	for d, want := range map[time.Duration]string{
		71 * time.Hour: "2 days 23 h", 72*time.Hour + time.Minute: "3 days", 47 * time.Hour: "47 h 0 min", time.Second: "1 min",
	} {
		if got := span(d); got != want {
			t.Errorf("%v is %q, not %q", d, got, want)
		}
	}
}
