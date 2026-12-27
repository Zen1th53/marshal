package conversation

import (
	"cmp"
	"context"
	"sync"
	"testing"
	"time"
)

// keeping is an engine that keeps the effort of its opening when an open session is set to
// another model without one.
type keeping struct {
	mu          sync.Mutex
	opened      int
	lead, other *kept // what answered last, as the lead and as the second
}

type kept struct {
	model, effort string
	advises       bool
}

var usualOf = map[string]string{"large": "high", "middle": "medium"}

func (k *keeping) head() *Head {
	h := New()
	h.Connect(Needs{ReplayFor: allowHistory,
		Store:       memoryStore(),
		Start:       func() EngineChoice { return EngineChoice{Engine: "fake"} },
		UsualEffort: func(_, model string) string { return usualOf[model] },
		Engine: Engine{
			OpenTelling: func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
				k.mu.Lock()
				defer k.mu.Unlock()
				k.opened++
				return &kept{cmp.Or(c.Model, "large"), cmp.Or(c.Effort, "high"), c.Advises}, nil
			},
			SetModel: func(_ context.Context, s Session, model, effort string) error {
				k.mu.Lock()
				defer k.mu.Unlock()
				one := s.(*kept)
				one.model, one.effort = model, cmp.Or(effort, one.effort)
				return nil
			},
			Chosen: func(s Session) (string, string) {
				k.mu.Lock()
				defer k.mu.Unlock()
				return s.(*kept).model, s.(*kept).effort
			},
			SetMode: func(context.Context, Session, string) error { return nil },
			Modes: func(Session) Modes {
				return Modes{Now: "plan", List: []Mode{{ID: "plan", Name: "Plan"}}}
			},
			Reads: func(string) Reading { return Reading{Holds: true} },
			Send: func(_ context.Context, s Session, _ EngineMessage) <-chan Event {
				k.mu.Lock()
				defer k.mu.Unlock()
				if now := *s.(*kept); now.advises {
					k.other = &now
				} else {
					k.lead = &now
				}
				out := make(chan Event, 1)
				out <- Event{Kind: Finished}
				close(out)
				return out
			},
			Cancel: func(Session) error { return nil },
			Close:  func(Session) {},
		},
	})
	return h
}

func says(t *testing.T, h *Head, m Message) (id string) {
	t.Helper()
	m.Text = "One"
	for ev := range h.Take(t.Context(), m) {
		if id = ev.Conversation; ev.Kind == Failed {
			t.Fatal(ev.Text)
		}
	}
	return id
}

func (k *keeping) leads(t *testing.T, h *Head, id, model, effort string) {
	t.Helper()
	if k.lead.model != model || k.lead.effort != effort {
		t.Errorf("%s answered with the effort %s, not %s with %s", k.lead.model, k.lead.effort, model, effort)
	}
	c, err := h.Open(id)
	must(t, err)
	if c.GoesOn.Model != model || c.GoesOn.Effort != effort {
		t.Errorf("the windows are told %s with %q", c.GoesOn.Model, c.GoesOn.Effort)
	}
}

// A model that is chosen without an effort runs with the one that the screen shows for it,
// and not with the one that the open session has from the model before.
func TestAModelWithoutAnEffortRunsWithItsUsualOne(t *testing.T) {
	k := &keeping{}
	h := k.head()
	defer h.Close()
	h.Prepare(Message{})
	eventually(t, "the engine waits", func() bool { k.mu.Lock(); defer k.mu.Unlock(); return k.opened == 1 })
	middle := Message{Engine: "fake", Model: "middle"}
	h.PrepareFor(middle)
	id := says(t, h, middle)
	k.leads(t, h, id, "middle", "medium")

	says(t, h, Message{Conversation: id, Engine: "fake", Model: "large"})
	k.leads(t, h, id, "large", "high")

	must(t, h.SetVoices(id, Voice{Engine: "fake", Model: "middle"}, nil))
	says(t, h, Message{Conversation: id})
	k.leads(t, h, id, "middle", "medium")

	says(t, h, Message{Conversation: id, Model: "middle", Effort: "low"}) // a chosen one stays
	says(t, h, Message{Conversation: id})
	k.leads(t, h, id, "middle", "low")
	if k.opened != 1 {
		t.Errorf("the engine was started %d times", k.opened)
	}
}

// The same holds for the second model, and a window that repeats a choice without the
// effort is no news.
func TestTheSecondRunsWithItsUsualEffort(t *testing.T) {
	k := &keeping{}
	h := k.head()
	defer h.Close()
	id := says(t, h, Message{Engine: "fake", Model: "large"})
	choose := func() {
		must(t, h.SetVoices(id, Voice{Engine: "fake", Model: "large"}, &Voice{Engine: "fake", Model: "middle"}))
	}
	choose()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	news := h.Watch(ctx)
	choose()
	for end := time.After(50 * time.Millisecond); end != nil; {
		select {
		case n := <-news:
			if n.Kind == NewsVoices {
				t.Error("the same choice was told as another one")
			}
		case <-end:
			end = nil
		}
	}
	stop()
	says(t, h, Message{Conversation: id})
	k.leads(t, h, id, "large", "high")
	if k.other == nil || k.other.model != "middle" || k.other.effort != "medium" {
		t.Errorf("the second answered as %+v", k.other)
	}
	third := says(t, h, Message{Engine: "fake", Model: "large", Second: &Voice{Engine: "fake", Model: "middle"}})
	if c, err := h.Open(third); err != nil || c.GoesOn.Second == nil || c.GoesOn.Second.Effort != "medium" || k.other.effort != "medium" {
		t.Errorf("the second in a new conversation: %+v, %v", c.GoesOn.Second, err)
	}
}
