package conversation

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func watchNext(t *testing.T, news <-chan News) News {
	t.Helper()
	select {
	case n, ok := <-news:
		if !ok {
			t.Fatal("watch ended early")
		}
		return n
	case <-time.After(5 * time.Second):
		t.Fatal("no change reported")
		return News{}
	}
}

func TestRemarksStayWithTheirTurn(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream := h.Take(ctx, Message{Text: "start", Engine: "a"})
	_, a := d.got(t, "lead a", 1)
	window := h.Watch(ctx)
	start := watchNext(t, window)
	id := start.Conversation
	check := func(line string) {
		t.Helper()
		must(t, h.Remark(id, line))
		n := watchNext(t, window)
		if n.Kind != NewsRemarked || n.Conversation != id || n.Turn != start.Turn || n.Remark != line {
			t.Fatalf("wrong remark: %+v", n)
		}
		if got := last(t, h, id).After; len(got) == 0 || got[len(got)-1] != line {
			t.Fatalf("not saved before notification: %q", got)
		}
	}
	check("First change merged.")
	a.reply("done")
	rest(t, stream)
	if n := watchNext(t, window); n.Kind != NewsEnded {
		t.Fatal(n.Kind)
	}
	check("Second change merged.")
	cancel()
	next := h.Take(context.Background(), Message{Conversation: id, Engine: "a", Text: "continue"})
	_, a = d.got(t, "lead a", 2)
	a.reply("ok")
	rest(t, next)
	must(t, h.Remark(id, "Last change merged."))
	h.Close()

	reopened := connected(d.Needs)
	defer reopened.Close()
	c, err := reopened.Open(id)
	must(t, err)
	want := []string{"First change merged.", "Second change merged."}
	if len(c.Turns) != 2 || !slices.Equal(c.Turns[0].After, want) || !slices.Equal(c.Turns[1].After, []string{"Last change merged."}) {
		t.Fatalf("reopened: %+v", c.Turns)
	}
	found, err := reopened.Find(context.Background(), "second change")
	must(t, err)
	if len(found) != 1 || found[0].Turn != start.Turn {
		t.Fatal(found)
	}
	copy, err := reopened.Copy(id, c.Turns[1].ID)
	must(t, err)
	if got := last(t, reopened, copy.ID).After; !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestRefusedRemarkIsNotAnnounced(t *testing.T) {
	n := Needs{Engine: scripted(Event{Kind: Finished}), Store: memoryStore()}
	h := connected(n)
	e := rest(t, h.Take(context.Background(), Message{Text: "hello", Engine: "a"}))[0]
	empty, err := h.Copy(e.Conversation, e.Turn)
	must(t, err)
	h.Close()
	n.Store.Save = func(Record) error { return errors.New("storage failure") }
	h = connected(n)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	window := h.Watch(ctx)
	for _, id := range []string{"missing", empty.ID, e.Conversation} {
		if err := h.Remark(id, "Merged."); err == nil || err.Error() == "storage failure" {
			t.Fatalf("unexpected result: %v", err)
		}
	}
	if len(last(t, h, e.Conversation).After) != 0 {
		t.Error("unsaved line appeared")
	}
	h.Close()
	if n, ok := <-window; ok {
		t.Fatalf("announced a failed save: %+v", n)
	}
}
