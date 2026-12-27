package marshal

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// planning is the played engine with two models. It asks a yes to a plan after "plan",
// and goes on until it is ended after "for ever" and at every task.
type planning struct {
	*playedEngine
	begun  chan struct{}
	choice bool // it has models to choose from
	ends   chan struct{}
}

func (e planning) Cancel(engines.Session) { e.ends <- struct{}{} }

const planShown = "# Greet\n\n## Steps\n1. Write it."

func (e planning) ModelsOf(ctx context.Context, engine, account string) (engines.Models, *engines.Failure) {
	all, failure := e.playedEngine.ModelsOf(ctx, engine, account)
	if failure == nil {
		all.Read = true
		all.List = append(all.List, engines.Model{ID: "haiku", Name: "Haiku"})
		if !e.choice {
			all.Usual, all.List = "", nil
		}
	}
	return all, failure
}

func (e planning) Send(ctx context.Context, s engines.Session, m engines.Message) <-chan engines.Event {
	plans, stays := strings.HasSuffix(m.Text, "plan"), strings.HasSuffix(m.Text, "for ever") || strings.Contains(m.Text, "Stay at it") && !strings.Contains(m.Text, "The user had paused you")
	if !plans && !stays {
		return e.playedEngine.Send(ctx, s, m)
	}
	out := make(chan engines.Event)
	go func() {
		defer close(out)
		if plans {
			out <- engines.Event{Kind: engines.KindQuestion, Question: engines.Question{ID: "q", Plan: planShown,
				Text: "Claude Code wants to go on with this plan:\nGreet\n\nSteps\n1. Write it.", Choices: []engines.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
			<-e.answers
			out <- engines.Event{Kind: engines.KindFinished, Finished: engines.Finished{Engine: "Claude Code", Model: "Opus"}}
			return
		}
		out <- engines.Event{Kind: engines.KindText, Text: "I begin."}
		e.begun <- struct{}{}
		select {
		case <-e.ends:
		case <-ctx.Done():
		}
		out <- engines.Event{Kind: engines.KindFailed, Failed: engines.Failed{Text: "Stopped.", Stopped: true}}
	}()
	return out
}

func beginPlanning(t *testing.T, folder, state string) (*root, planning) {
	t.Helper()
	alone(t)
	e := planning{&playedEngine{Head: engines.New(), got: make(chan engines.Message, 9), opened: make(chan engines.Order, 9), answers: make(chan string)}, make(chan struct{}, 9), true, make(chan struct{}, 9)}
	return beginWith(t, e, folder, state), e
}

func (p *page) pickModel(f frame, model string) frame {
	p.t.Helper()
	p.post("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "request": "model" + model, "action": "model", "provider": f.Marshal.Provider, "value": model})
	return p.until("the chosen model", func(f frame) bool { return f.Conversation.Facts.Model.Current == model })
}

// A plan that the engine wants a yes to comes to both windows as it was written, and the
// page counts from when it was asked.
func TestPlanComesAsItWasWritten(t *testing.T) {
	r, _ := beginPlanning(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	p.say(f, "Make a plan")
	const shown = `"plan":"# Greet\n\n## Steps\n1. Write it."`
	f = p.until("the plan", func(f frame) bool { return asks(f) && rawHas(shown)(f) })
	all, err := r.conversation.Conversations()
	if err != nil || len(all) != 1 {
		t.Fatalf("not one conversation: %+v %v", all, err)
	}
	events, runs := r.conversation.Follow(t.Context(), all[0].ID)
	if !runs {
		t.Fatal("no reply runs")
	}
	var asked time.Time
	for e := range events {
		if asked = e.Question.At; !asked.IsZero() {
			break
		}
	}
	_, since, _ := strings.Cut(f.raw, `"since":"`)
	since, _, _ = strings.Cut(since, `"`)
	if at, err := time.Parse(time.RFC3339Nano, since); err != nil || asked.Sub(at).Abs() > time.Microsecond {
		t.Fatalf("asked at %v, and the page counts from %q", asked, since)
	}
	p.decide(f, "Approve", "")
	p.until("the end", ended(1))
	past, err := r.needsOfTerminal(nil).OpenConversation(t.Context(), all[0].ID)
	if err != nil || !slices.ContainsFunc(past, func(b terminal.Past) bool {
		return slices.ContainsFunc(b.Pieces, func(k terminal.PastPiece) bool { return k.Question != nil && k.Question.Plan == planShown })
	}) {
		t.Fatalf("not in the terminal window: %+v %v", past, err)
	}
}

// The page names who draws the map before the press, and that one draws it.
func TestChosenModelDrawsTheMap(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, e := beginPlanning(t, folder, t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	if f = p.pickModel(f, "haiku"); !rawHas(`"draws":{"engine":"claude","model":"haiku"`)(f) {
		t.Fatalf("the page does not name who draws: %s", f.raw)
	}
	next(t, e.opened) // the one that waits for a message on that model
	p.do("map", "create", map[string]any{"words": "Three parts"})
	if o := next(t, e.opened); o.Engine != "claude" || o.Model != "haiku" {
		t.Fatalf("another one draws: %+v", o)
	}
	p.do("map", "stop", map[string]any{})
}

// A design comes back where it was ordered, with the words it was ordered in.
func TestDesignIsShownWhereItWasOrdered(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, _ := begin(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	p.do("work", "design", map[string]any{"text": "A shop with prices"})
	p.until("the design", func(f frame) bool {
		var s struct {
			Places struct {
				Work struct {
					Goal struct{ Design, DesignFor string }
					Jobs []struct{ Kind, State, Design string }
				}
			}
		}
		_ = json.Unmarshal([]byte(f.raw), &s)
		w := s.Places.Work
		return w.Goal.Design == "All done." && w.Goal.DesignFor == "A shop with prices" &&
			len(w.Jobs) == 1 && w.Jobs[0].Kind == "design" && w.Jobs[0].State == "done" && w.Jobs[0].Design == "All done."
	})
}
