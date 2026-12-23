package hostlog

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// Two waiting messages change places only as the owner saw them: next to each
// other, in that order and unchanged.
func TestMoveNeedsTheNeighboursAsShown(t *testing.T) {
	ctx := context.Background()
	path := testPath(t)
	s := openTest(t, path, Options{})
	addTest(t, s, "a", "b", "c")
	must(s.AddQueued(ctx, "s2", "elsewhere", false, Payload("x")))(t)
	const before = "a=text of a, b=text of b, c=text of c"
	for name, move := range map[string]func() (QueuedMessage, error){
		"not neighbours":    func() (QueuedMessage, error) { return s.MoveQueued(ctx, "s", "a", "c", 1, 1) },
		"the other order":   func() (QueuedMessage, error) { return s.MoveQueued(ctx, "s", "b", "a", 1, 1) },
		"itself":            func() (QueuedMessage, error) { return s.MoveQueued(ctx, "s", "a", "a", 1, 1) },
		"an old first":      func() (QueuedMessage, error) { return s.MoveQueued(ctx, "s", "a", "b", 2, 1) },
		"an old second":     func() (QueuedMessage, error) { return s.MoveQueued(ctx, "s", "a", "b", 1, 0) },
		"another session":   func() (QueuedMessage, error) { return s.MoveQueued(ctx, "s2", "a", "b", 1, 1) },
		"a foreign message": func() (QueuedMessage, error) { return s.MoveQueued(ctx, "s", "c", "elsewhere", 1, 1) },
	} {
		if _, err := move(); !errors.Is(err, ErrQueueChanged) {
			t.Errorf("%s: %v", name, err)
		}
	}
	wantLineup(t, s, before)

	if m := must(s.MoveQueued(ctx, "s", "a", "b", 1, 1))(t); m.ID != "b" || m.Revision != 2 {
		t.Errorf("moved %+v", m)
	}
	// The same key press again, and an edit made for the old place.
	if _, err := s.MoveQueued(ctx, "s", "a", "b", 1, 1); !errors.Is(err, ErrQueueChanged) {
		t.Errorf("the move was done twice: %v", err)
	}
	if _, err := s.EditQueued(ctx, "s", "a", 1, Payload("late")); !errors.Is(err, ErrQueueChanged) {
		t.Errorf("an edit of the old place: %v", err)
	}
	const after = "b=text of b, a=text of a, c=text of c"
	wantLineup(t, s, after)
	closeTest(t, s)
	s = openTest(t, path, Options{})
	wantLineup(t, s, after)
	var sent []string
	for range 3 {
		m := takeTest(t, s)
		sent = append(sent, m.ID)
		moveTest(t, s, m.Message, MessageCompleted)
	}
	if want := []string{"b", "a", "c"}; !slices.Equal(sent, want) {
		t.Errorf("sent %q, want %q", sent, want)
	}
}

// Held and refused messages move as well and stay what they are. One that is
// on its way has no place any more, and those around it are neighbours.
func TestMoveOfHeldRefusedAndSentMessages(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	addTest(t, s, "a", "b", "c")
	moving := takeTest(t, s)
	if _, err := s.MoveQueued(ctx, "s", "a", "b", 1, 1); !errors.Is(err, ErrQueueChanged) {
		t.Fatalf("a message on its way was moved: %v", err)
	}
	moveTest(t, s, moving.Message, MessageCompleted)
	if _, _, err := s.StopQueue(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	must(s.MoveQueued(ctx, "s", "b", "c", 1, 1))(t)
	wantLineup(t, s, "c=text of c held, b=text of b held")
	if err := s.ContinueQueue(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	m := must(s.TakeQueued(ctx, "s", Take{}, recordTest))(t)
	moveTest(t, s, m.Message, MessageSending, MessageRefused)
	wantLineup(t, s, "c=text of c refused, b=text of b")
	must(s.MoveQueued(ctx, "s", "c", "b", queuedTest(t, s, "c").Revision, queuedTest(t, s, "b").Revision))(t)
	wantLineup(t, s, "b=text of b, c=text of c refused")
}

// Two windows that move at once: one of them wins and nothing is lost.
func TestTwoMovesAtOnce(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	addTest(t, s, "a", "b", "c")
	results := make(chan error, 2)
	for _, pair := range [][2]string{{"a", "b"}, {"b", "c"}} {
		go func() {
			_, err := s.MoveQueued(ctx, "s", pair[0], pair[1], 1, 1)
			results <- err
		}()
	}
	one, two := <-results, <-results
	if (one == nil) == (two == nil) || !errors.Is(errors.Join(one, two), ErrQueueChanged) {
		t.Fatalf("both moves: %v, %v", one, two)
	}
	if got := lineup(t, s); got != "b=text of b, a=text of a, c=text of c" && got != "a=text of a, c=text of c, b=text of b" {
		t.Errorf("the queue is %q", got)
	}
}
