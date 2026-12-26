package architecture

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAnswerWhileDrawing(t *testing.T) {
	p := open(t, nil)
	answers := []string{"no map", `{"title":"Shop","parts":[{"id":"all","name":"All","files":["cmd/","internal/","web/"]}]}`}
	var got []string
	round, refuse := 0, true
	// Both replies ask with the same id, as two engine sessions may do.
	p.converseWith = func(ctx context.Context, _ Worker, _ string) (<-chan Event, func(string, string) error) {
		text := answers[round]
		round++
		out, clicked := make(chan Event), make(chan struct{})
		go func() {
			defer close(out)
			send(ctx, out, Event{Kind: KindQuestion, Question: Question{ID: "1", Text: "Read?", Reason: "To see", Plan: "# First", Choices: []Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}})
			select {
			case <-clicked:
			case <-ctx.Done():
				return
			}
			send(ctx, out, Event{Kind: KindText, Text: text})
			send(ctx, out, Event{Kind: KindFinished})
		}()
		return out, func(question, choice string) error {
			if refuse {
				refuse = false
				return errors.New("not now")
			}
			got = append(got, question+choice)
			close(clicked)
			return nil
		}
	}
	var ids []string
	var last Event
	for last = range p.CreateWith(t.Context(), "", Worker{}) {
		if last.Kind != KindQuestion {
			continue
		}
		id := last.Question.ID
		if q := last.Question; q.Reason != "To see" || q.Plan != "# First" {
			t.Errorf("lost why it asks, or the plan: %+v", q)
		}
		if c := last.Question.Choices; len(c) != 2 || c[0].No || !c[1].No {
			t.Errorf("not told which choice is a No: %+v", c)
		}
		if len(ids) == 0 {
			var second Event
			for second = range p.CreateWith(t.Context(), "", Worker{}) {
			}
			if second.Kind != KindFailed || !strings.Contains(second.Text, "already") {
				t.Errorf("a second drawing: %+v", second)
			}
			if p.Answer(id, "maybe") == nil {
				t.Error("took a choice that was not offered")
			}
			if err := p.Answer(id, "y"); err == nil || err.Error() != "not now" {
				t.Errorf("the engine's refusal: %v", err)
			}
		} else if p.Answer(ids[0], "n") == nil {
			t.Error("an old click answered the new question")
		}
		ids = append(ids, id)
		if err := p.Answer(id, "y"); err != nil {
			t.Error(err)
		}
		if p.Answer(id, "n") == nil {
			t.Error("took a second answer")
		}
	}
	if last.Kind != KindFinished || !slices.Equal(got, []string{"1y", "1y"}) || len(ids) != 2 || ids[0] == ids[1] {
		t.Errorf("%+v %q %q", last, got, ids)
	}
	if p.Answer(ids[1], "y") == nil {
		t.Error("took an answer after the end")
	}
}

func TestIndexed(t *testing.T) {
	p := open(t, nil)
	if left, _ := os.ReadDir(p.keep); p.Indexed() || len(left) != 0 {
		t.Error("an index before anybody asked for one")
	}
	index(t, p)
	if !p.Indexed() {
		t.Error("not indexed after Index")
	}
	p.Close() // the last connection takes the database's side files with it
	other, err := New().Open(Needs{Folder: p.folder, Keep: p.keep})
	if err != nil || !other.Indexed() {
		t.Fatalf("after a restart: %v", err)
	}
	if found, err := other.Find(t.Context(), "Total", Page{}); err != nil || found.Total != 1 {
		t.Errorf("%+v %v", found, err)
	}
	// A damaged index is offered to be made again.
	other.Close()
	if err := os.WriteFile(filepath.Join(p.keep, "index", "index.db"), bytes.Repeat([]byte("broken "), 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	if p.Indexed() {
		t.Error("a damaged index counts as one")
	}
	if index(t, p); !p.Indexed() {
		t.Error("not indexed after the repair")
	}
}

func TestWithdrawDuringStudy(t *testing.T) {
	p := holding(t, map[string]string{"app.js": ""})
	var answered string
	p.converseWith = func(context.Context, Worker, string) (<-chan Event, func(string, string) error) {
		out := make(chan Event, 6)
		for _, id := range []string{"first", "second"} {
			out <- Event{Kind: KindQuestion, Question: Question{ID: id, Choices: []Choice{{ID: "yes"}}}}
		}
		out <- Event{Kind: KindWithdrawn, Question: Question{ID: "first"}}
		out <- Event{Kind: KindWithdrawn, Question: Question{ID: "first"}}
		out <- Event{Kind: KindWithdrawn, Question: Question{ID: "unknown"}}
		out <- Event{Kind: KindProgress, Text: "Waiting for the second answer."}
		return out, func(id, choice string) error {
			answered = id
			out <- Event{Kind: KindText, Text: oneMap}
			out <- Event{Kind: KindFinished}
			close(out)
			return nil
		}
	}
	var ids []string
	var gone int
	var last Event
	for last = range p.StudyWith(t.Context(), Worker{}) {
		switch last.Kind {
		case KindQuestion:
			ids = append(ids, last.Question.ID)
		case KindProgress:
			if last.Text == "Waiting for the second answer." && gone == 0 {
				t.Fatal("withdrawal missing")
			}
		case KindWithdrawn:
			gone++
			if gone != 1 || len(ids) != 2 || last.Question.ID != ids[0] || ids[0] == "first" {
				t.Fatalf("withdrawal %d: %+v for %v", gone, last, ids)
			}
			if err := p.Answer(ids[0], "yes"); err == nil || err.Error() != "this question is no longer open" || answered != "" {
				t.Fatalf("late click: %v, sent to %q", err, answered)
			}
			if err := p.Answer(ids[1], "yes"); err != nil || answered != "second" {
				t.Fatalf("other click: %v, sent to %q", err, answered)
			}
		}
	}
	if gone != 1 || last.Kind != KindFinished {
		t.Fatal(gone, last)
	}
}
