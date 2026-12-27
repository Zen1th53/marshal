package terminal

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Held messages go out in their order by one click.
func TestHeldMessagesGo(t *testing.T) {
	_, needs := joined()
	did := make(chan string, 4)
	kept := make(chan []Queued, 1)
	kept <- []Queued{{ID: "a", Text: "first", Held: true}, {ID: "b", Text: "second", Held: true}}
	no := func(context.Context, string, string) error { return nil }
	three := func(context.Context, string, string, string) error { return nil }
	needs.Queue = Queue{Add: func(context.Context, Message) error { return nil }, Change: func(context.Context, string, string, string, string) error { return nil }, Move: three, Remove: no, SendNow: no,
		List: func(context.Context, string) ([]Queued, error) { k := <-kept; kept <- k; return k, nil },
		GoOn: func(_ context.Context, c string) error { <-kept; kept <- nil; did <- "go on " + c; return nil }}
	s := sit(t, needs)
	s.tap("[ Go on with: Name the project's parts ]")
	s.sees("Not sent yet")
	if n := strings.Count(s.glass.text(), "Send all"); n != 1 {
		t.Fatalf("%d buttons:\n%s", n, s.glass.text())
	}
	s.tap("[ Send all, one after the other ]")
	s.did(did, "go on c1")
	s.loses("Not sent yet")
}

// What is written during a reply waits, can be changed, moved and taken out, and
// goes out by itself after a good end.
func TestMessagesWait(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	s.say(w, "first")
	for _, text := range []string{"second", "third", "fourth"} {
		s.press(text)
		s.sees("[ + ] " + text)
		s.press("\r")
		s.sees("  " + text)
	}
	s.show("WAITING")
	w.stream <- Event{Kind: TextPiece, Conversation: "c5", Text: "Hm."}
	s.sees("Hm.")
	s.tap("[ Earlier ]") // the third one goes before the second
	s.tap("[ Change ]")
	s.sees("A message that waits")
	s.press("!")
	s.tap("[ Save it ]")
	s.sees("third!")
	old := w.stream
	w.stream = make(chan Event)
	old <- Event{Kind: Finished, Conversation: "c5"}
	close(old)
	if m := <-w.sent; m.Text != "third!" || m.Conversation != "c5" {
		t.Fatalf("sent %+v", m)
	}
	<-w.turn
	s.sees("[ Stop ]")
	s.tap("[ Take it out ]")
	s.loses("  second")
	s.tap("[ Stop ]") // after a stop nothing goes out by itself
	close(w.stream)
	s.sees("Not sent yet")
	w.stream = make(chan Event)
	s.tap("[ Send now ]")
	if m := <-w.sent; m.Text != "fourth" {
		t.Fatalf("sent %+v", m)
	}
	<-w.turn
	close(w.stream)
}

// Somebody else keeps what waits: the window only shows it and passes clicks on.
func queuedElsewhere() (*world, Needs, chan string) {
	w, needs := joined()
	did := make(chan string, 8)
	kept := make(chan []Queued, 1)
	kept <- nil
	needs.Queue = Queue{
		Change: func(context.Context, string, string, string, string) error { return nil },
		Move:   func(context.Context, string, string, string) error { return nil },
		Remove: func(context.Context, string, string) error { return nil },
		List:   func(context.Context, string) ([]Queued, error) { k := <-kept; kept <- k; return k, nil },
		Add: func(_ context.Context, m Message) error {
			kept <- append(<-kept, Queued{ID: m.Text, Text: m.Text})
			did <- m.Conversation + "+" + m.Text
			return nil
		},
		SendNow: func(_ context.Context, c, id string) error { <-kept; kept <- nil; did <- c + "!" + id; return nil },
	}
	return w, needs, did
}

func TestQueueElsewhere(t *testing.T) {
	w, needs, did := queuedElsewhere()
	needs.StopReply = func(_ context.Context, id, turn string) error { did <- "stop " + id + " " + turn; return nil }
	s := sit(t, needs)
	s.say(w, "first")
	s.press("early")
	s.sees(" early")
	s.press("\r")
	s.sees("Waits for the end")
	w.stream <- Event{Kind: TextPiece, Conversation: "c5", Turn: "first-turn", Text: "Hm."}
	s.did(did, "c5+early") // as soon as the conversation has a name
	s.tap("[ Send now ]")
	s.did(did, "c5!early")
	s.loses("Waits for the end")
	w.stream <- Event{Kind: AddedMessage, Text: "early"}
	w.stream <- Event{Kind: TextPiece, Text: "Seen."}
	s.sees("▌ early")
	s.sees("Sent while the reply was in progress.")
	s.sees("Seen.")
	s.tap("[ Stop ]") // it is said, and not only the context ended
	s.did(did, "stop c5 first-turn")
	close(w.stream)
}

func TestRemovedMessageKeepsDraft(t *testing.T) {
	w := newWindow(Needs{}, nil)
	w.draft.Set("draft")
	w.files = []File{{Name: "draft.txt"}}
	w.pasted = []string{"long paste"}
	w.queued = []Queued{{ID: "q", Text: "waiting"}}
	w.changeQueued(w.queued[0])
	w.page.sheet.field.Insert("!")
	w.queued = nil
	w.page.sheet.enter()
	if w.draft.String() != "draft" || len(w.files) != 1 || len(w.pasted) != 1 || w.page == nil || w.page.sheet.field.String() != "waiting!" {
		t.Fatal("the draft and the removed message must remain separate")
	}
}

func TestQueuedChangeChecksOriginal(t *testing.T) {
	w := newWindow(Needs{}, nil)
	w.ctx = context.Background()
	w.queued = []Queued{{ID: "q", Text: "original"}}
	w.needs.Queue.Change = func(_ context.Context, _, id, original, text string) error {
		if id != "q" || original != "original" || text != "original!" {
			t.Errorf("change %q from %q to %q", id, original, text)
		}
		return context.Canceled
	}
	w.changeQueued(w.queued[0])
	p := w.page
	p.sheet.field.Insert("!")
	w.queued[0].Text = "newer"
	p.sheet.enter()
	(<-w.posts)()
	if w.page != p || p.failed == "" || p.sheet.field.String() != "original!" || w.queued[0].Text != "newer" {
		t.Fatal("lost a conflicting edit")
	}
}

func TestLongWait(t *testing.T) {
	t.Run("one", func(t *testing.T) { checkLongWait(t, false) })
	t.Run("both", func(t *testing.T) { checkLongWait(t, true) })
}

func checkLongWait(t *testing.T, pair bool) {
	w, needs, _, _ := two()
	stopped := make(chan string, 1)
	needs.StopReply = func(_ context.Context, c, id string) error { stopped <- c + " " + id; return nil }
	s := sit(t, needs)
	if pair {
		s.add()
	}
	original := s.say(w, "Check this folder")
	w.stream <- Event{Kind: Thinking, On: true, Conversation: "c1", Turn: "one"}
	s.pass(19 * time.Second)
	s.sees("19 s")
	s.gone("Stop and send again")
	s.pass(time.Second)
	s.sees("No answer text yet.")
	s.tap("[ Stop and send again ]")
	s.did(stopped, "c1 one")
	old := w.stream
	w.stream = make(chan Event)
	if pair {
		old <- Event{Kind: Finished, Stopped: true, Second: true}
	}
	old <- Event{Kind: Finished, Stopped: true}
	close(old)
	select {
	case m := <-w.sent:
		original.Conversation = "c1"
		if !reflect.DeepEqual(m, original) {
			t.Fatalf("resent %+v", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no retry")
	}
	<-w.turn
	w.stream <- Event{Kind: TextPiece, Text: "Folder checked."}
	s.sees("Folder checked.")
	if pair {
		w.stream <- Event{Kind: Finished, Second: true}
	}
	s.gone("Stop and send again")
	s.ends(w, Event{Kind: Finished})
}

func TestLongWaitForFirstBranches(t *testing.T) {
	w, needs := joined()
	s := sit(t, needs)
	original := s.say(w, "How many minutes are in a day?")
	w.stream <- Event{Kind: Progress, Text: "Engine One / Large plans the first branches.", TreePlan: &TreePlan{}}
	s.sees("plans the first branches")
	s.pass(48 * time.Second)
	s.tap("[ Stop and send again ]")
	s.sees("Stopping")
	old := w.stream
	w.stream = make(chan Event)
	old <- Event{Kind: Finished, Stopped: true}
	close(old)
	select {
	case m := <-w.sent:
		if !reflect.DeepEqual(m, original) {
			t.Fatalf("resent %+v", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no retry")
	}
	<-w.turn
	s.ends(w, Event{Kind: Finished})
}
