package hostlog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func recordTest(m QueuedMessage) Payload { return Payload("sent " + m.Message) }

// must unwraps a call that has to succeed.
func must[T any](value T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
}

func addTest(t *testing.T, s *Store, ids ...string) {
	t.Helper()
	for _, id := range ids {
		must(s.AddQueued(context.Background(), "s", id, false, Payload("text of "+id)))(t)
	}
}

func queuedTest(t *testing.T, s *Store, id string) QueuedMessage {
	t.Helper()
	return must(s.Queued(context.Background(), "s", id))(t)
}

// takeTest takes the first message and lets the provider have it.
func takeTest(t *testing.T, s *Store) QueuedMessage {
	t.Helper()
	m := must(s.TakeQueued(context.Background(), "s", Take{}, recordTest))(t)
	moveTest(t, s, m.Message, MessageSending, MessageAcknowledged)
	return m
}

// steerTest adds a waiting message to the running turn.
func steerTest(t *testing.T, s *Store, id string) QueuedMessage {
	t.Helper()
	m := must(s.TakeQueued(context.Background(), "s", Take{ID: id, Revision: queuedTest(t, s, id).Revision, Steer: true}, recordTest))(t)
	if m.State != MessageSending || m.Turn == "" {
		t.Fatalf("%s was not added to a turn: %+v", id, m)
	}
	return m
}

// lineup is the open queue in one line.
func lineup(t *testing.T, s *Store) string {
	t.Helper()
	var line []string
	for _, m := range must(s.OpenQueued(context.Background(), "s"))(t) {
		word := m.ID + "=" + string(m.Text)
		if m.State != MessageIntent {
			word += " " + string(m.State)
		}
		if m.Held {
			word += " held"
		}
		line = append(line, word)
	}
	return strings.Join(line, ", ")
}

func wantLineup(t *testing.T, s *Store, want string) {
	t.Helper()
	if got := lineup(t, s); got != want {
		t.Errorf("the queue is %q, want %q", got, want)
	}
}

func TestQueueKeepsOrderAndContent(t *testing.T) {
	ctx := context.Background()
	path := testPath(t)
	s := openTest(t, path, Options{})
	wantLineup(t, s, "")
	if _, err := s.Queued(ctx, "s", "a"); !errors.Is(err, ErrNoMessage) {
		t.Errorf("a journal without a queue: %v", err)
	}
	if _, err := s.TakeQueued(ctx, "s", Take{}, recordTest); !errors.Is(err, ErrNoMessage) {
		t.Errorf("an empty queue: %v", err)
	}
	addTest(t, s, "a", "b", "c", "d")
	must(s.AddQueued(ctx, "s2", "elsewhere", false, Payload("x")))(t)
	must(s.EditQueued(ctx, "s", "b", 1, Payload("other b")))(t)
	must(s.RemoveQueued(ctx, "s", "c", 1))(t)
	const want = "a=text of a, b=other b, d=text of d"
	wantLineup(t, s, want)
	closeTest(t, s)
	s = openTest(t, path, Options{})
	wantLineup(t, s, want)

	var sent []string
	for range 3 {
		m := takeTest(t, s)
		sent = append(sent, m.Message+"="+string(m.Text))
		moveTest(t, s, m.Message, MessageCompleted)
	}
	if want := []string{"a=text of a", "b#2=other b", "d=text of d"}; !slices.Equal(sent, want) {
		t.Errorf("sent %q, want %q", sent, want)
	}
	wantLineup(t, s, "")
	got := kinds(readAll(t, s, "s"))[:8]
	if want := []string{"a queue.added", "b queue.added", "c queue.added", "d queue.added", "b queue.edited", "c queue.removed", "a message.intent", "a message.sending"}; !slices.Equal(got, want) {
		t.Errorf("records %q", got)
	}
}

// A client that lost an answer repeats its request. That changes nothing,
// whatever happened to the message since.
func TestRepeatedQueueRequests(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	again := func(want MessageState) {
		t.Helper()
		before := len(readAll(t, s, "s"))
		if m, err := s.AddQueued(ctx, "s", "a", false, Payload("text of a")); err != nil || m.State != want {
			t.Errorf("added again: %+v %v, want %s", m, err, want)
		}
		if after := len(readAll(t, s, "s")); after != before {
			t.Errorf("%d records became %d", before, after)
		}
	}
	addTest(t, s, "a", "b")
	again(MessageIntent)
	for range 2 {
		if m, err := s.EditQueued(ctx, "s", "a", 1, Payload("new")); err != nil || m.Revision != 2 {
			t.Errorf("edit: %+v %v", m, err)
		}
	}
	again(MessageIntent)
	for range 2 {
		if m, err := s.RemoveQueued(ctx, "s", "b", 1); err != nil || m.State != MessageWithdrawn {
			t.Errorf("remove: %+v %v", m, err)
		}
	}
	m := takeTest(t, s)
	again(MessageAcknowledged)
	moveTest(t, s, m.Message, MessageCompleted)
	again(MessageCompleted)

	saveTest(t, s, "taken", false)
	for name, try := range map[string]struct {
		session, id, text string
		notice            bool
	}{
		"other text": {"s", "a", "canary", false}, "other sender": {"s", "a", "text of a", true},
		"other session": {"s2", "a", "text of a", false}, "a message outside the queue": {"s", "taken", "text of taken", false},
		"the ID of an edited message": {"s", "a#2", "x", false},
	} {
		if _, err := s.AddQueued(ctx, try.session, try.id, try.notice, Payload(try.text)); !errors.Is(err, ErrMessageConflict) || strings.Contains(err.Error(), "canary") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestFullQueueRefuses(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	for i := range MaxQueued {
		addTest(t, s, "m"+strconv.Itoa(i))
	}
	before := len(readAll(t, s, "s"))
	_, err := s.AddQueued(ctx, "s", "more", false, Payload("x"))
	if !errors.Is(err, ErrQueueFull) || !strings.Contains(err.Error(), "32") {
		t.Fatalf("one too many: %v", err)
	}
	if _, err := s.Queued(ctx, "s", "more"); !errors.Is(err, ErrNoMessage) || len(readAll(t, s, "s")) != before {
		t.Errorf("a refused message left something: %v", err)
	}
	addTest(t, s, "m3") // not a new one
	must(s.AddQueued(ctx, "s2", "elsewhere", false, Payload("x")))(t)
	must(s.RemoveQueued(ctx, "s", "m3", 1))(t)
	addTest(t, s, "more")
	takeTest(t, s) // it waits no more
	addTest(t, s, "another")
	if _, err := s.AddQueued(ctx, "s", "last", false, Payload("x")); !errors.Is(err, ErrQueueFull) {
		t.Errorf("full again: %v", err)
	}
}

func TestQueueRefusals(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	addTest(t, s, "a")
	must(s.AddQueued(ctx, "s", "notice", true, Payload("x")))(t)
	must(s.EditQueued(ctx, "s", "a", 1, Payload("new")))(t)
	refuse := func(name string, want error, call func() (QueuedMessage, error)) {
		t.Helper()
		before, records := lineup(t, s), len(readAll(t, s, "s"))
		if _, err := call(); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
		if after := lineup(t, s); after != before || len(readAll(t, s, "s")) != records {
			t.Errorf("%s changed %q to %q", name, before, after)
		}
	}
	add := func(session, id string, text Payload) func() (QueuedMessage, error) {
		return func() (QueuedMessage, error) { return s.AddQueued(ctx, session, id, false, text) }
	}
	edit := func(session, id string, revision uint64) func() (QueuedMessage, error) {
		return func() (QueuedMessage, error) { return s.EditQueued(ctx, session, id, revision, Payload("newer")) }
	}
	remove := func(session, id string, revision uint64) func() (QueuedMessage, error) {
		return func() (QueuedMessage, error) { return s.RemoveQueued(ctx, session, id, revision) }
	}
	take := func(id string, revision uint64) func() (QueuedMessage, error) {
		return func() (QueuedMessage, error) {
			return s.TakeQueued(ctx, "s", Take{ID: id, Revision: revision, Steer: true}, recordTest)
		}
	}
	refuse("no text", ErrInvalid, add("s", "x", nil))
	refuse("long text", ErrInvalid, add("s", "x", make(Payload, MaxPayload+1)))
	refuse("long ID", ErrInvalid, add("s", strings.Repeat("x", maxQueueID+1), Payload("x")))
	refuse("session", ErrInvalid, add("a b", "x", Payload("x")))
	refuse("editing an old version", ErrQueueChanged, edit("s", "a", 1))
	refuse("removing an old version", ErrQueueChanged, remove("s", "a", 1))
	refuse("sending an old version", ErrQueueChanged, take("a", 1))
	refuse("editing a notice", ErrInvalid, edit("s", "notice", 1))
	refuse("editing in another session", ErrNoMessage, edit("s2", "a", 2))
	refuse("removing in another session", ErrNoMessage, remove("s2", "a", 2))
	refuse("settling what is no addition", ErrMessageState, func() (QueuedMessage, error) {
		return s.SettleSteer(ctx, "s", "a", MessageAcknowledged, nil)
	})
	m := takeTest(t, s)
	refuse("editing a sent message", ErrMessageState, edit("s", "a", m.Revision))
	refuse("removing a sent message", ErrMessageState, remove("s", "a", m.Revision))
	refuse("sending it again", ErrMessageState, take("a", m.Revision))
	refuse("the next one during a turn", ErrMessageBusy, func() (QueuedMessage, error) { return s.TakeQueued(ctx, "s", Take{}, recordTest) })
	moveTest(t, s, m.Message, MessageUncertain)
	refuse("the next one after an uncertain one", ErrMessageHeld, func() (QueuedMessage, error) { return s.TakeQueued(ctx, "s", Take{}, recordTest) })
	refuse("a named one after an uncertain one", ErrMessageHeld, take("notice", 1))
}

// A message that was taken and not sent can still be changed. The receipt it
// was taken under is closed, so nobody can send the old text.
func TestTakenMessageCanStillBeChanged(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	addTest(t, s, "a", "b")
	take := func() QueuedMessage {
		t.Helper()
		return must(s.TakeQueued(ctx, "s", Take{}, recordTest))(t)
	}
	m := take()
	if again := take(); again.Message != m.Message || m.Message != "a" || m.State != MessageIntent {
		t.Fatalf("taken as %q and then as %q, %s", m.Message, again.Message, m.State)
	}
	// It came back from a provider that was not there.
	moveTest(t, s, "a", MessageSending, MessageIntent)
	must(s.EditQueued(ctx, "s", "a", 1, Payload("new")))(t)
	if _, _, err := s.MoveMessage(ctx, "a", MessageChange{To: MessageSending, Generation: 1}); !errors.Is(err, ErrMessageState) {
		t.Errorf("the old text could be sent: %v", err)
	}
	wantLineup(t, s, "a=new, b=text of b")
	m = take()
	if r := receiptTest(t, s, m.Message); m.Message != "a#2" || string(r.Text) != "new" {
		t.Errorf("the new text is sent as %q", m.Message)
	}
	must(s.RemoveQueued(ctx, "s", "a", m.Revision))(t)
	if r := receiptTest(t, s, "a#2"); r.State != MessageWithdrawn || len(r.Text) != 0 {
		t.Errorf("the receipt of a removed message: %+v", r)
	}
	wantLineup(t, s, "b=text of b")
	// The outbox can withdraw it too.
	moveTest(t, s, take().Message, MessageWithdrawn)
	wantLineup(t, s, "")
}

// The provider refused the message. The owner's words are not lost, nothing
// waits for them, and they are sent again only after an edit.
func TestRefusedMessageCanBeEdited(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	addTest(t, s, "a", "b")
	m := must(s.TakeQueued(ctx, "s", Take{}, recordTest))(t)
	moveTest(t, s, m.Message, MessageSending, MessageRefused)
	wantLineup(t, s, "a=text of a refused, b=text of b")
	if _, err := s.TakeQueued(ctx, "s", Take{ID: "a", Revision: 1}, recordTest); !errors.Is(err, ErrMessageState) {
		t.Errorf("a refused message was taken: %v", err)
	}
	if next := takeTest(t, s); next.ID != "b" {
		t.Errorf("after a refused message came %q", next.ID)
	}
	must(s.EditQueued(ctx, "s", "a", 1, Payload("better")))(t)
	moveTest(t, s, "b", MessageCompleted)
	if m := takeTest(t, s); m.Message != "a#2" || string(m.Text) != "better" {
		t.Errorf("sent %+v", m)
	}
}

func TestAdditionToATurn(t *testing.T) {
	ctx := context.Background()
	lost := func(t *testing.T, s *Store) {
		t.Helper()
		if _, found, err := s.LoseMessage(ctx, "s", 1, nil); err != nil || !found {
			t.Fatalf("lose the turn: %v %v", found, err)
		}
	}
	settle := func(t *testing.T, s *Store, to MessageState) {
		t.Helper()
		must(s.SettleSteer(ctx, "s", "add", to, nil))(t)
	}
	for _, c := range []struct {
		name string
		then func(*testing.T, *Store)
		want MessageState
	}{
		{"on its way", func(t *testing.T, s *Store) {}, MessageSending},
		{"taken", func(t *testing.T, s *Store) { settle(t, s, MessageAcknowledged) }, MessageAcknowledged},
		{"taken, the turn ends", func(t *testing.T, s *Store) {
			settle(t, s, MessageAcknowledged)
			moveTest(t, s, "turn", MessageCompleted)
		}, MessageCompleted},
		{"the turn ends, then it was taken", func(t *testing.T, s *Store) {
			moveTest(t, s, "turn", MessageCompleted)
			settle(t, s, MessageAcknowledged)
		}, MessageCompleted},
		{"taken, the turn is lost", func(t *testing.T, s *Store) { settle(t, s, MessageAcknowledged); lost(t, s) }, MessageUncertain},
		{"the turn is lost, then it was taken", func(t *testing.T, s *Store) { lost(t, s); settle(t, s, MessageAcknowledged) }, MessageUncertain},
		{"refused", func(t *testing.T, s *Store) { settle(t, s, MessageIntent) }, MessageIntent},
		{"unknown", func(t *testing.T, s *Store) { settle(t, s, MessageUncertain) }, MessageUncertain},
		{"unknown, the turn ends", func(t *testing.T, s *Store) {
			settle(t, s, MessageUncertain)
			moveTest(t, s, "turn", MessageCompleted)
		}, MessageUncertain},
		{"the host dies", func(t *testing.T, s *Store) {
			for range 2 {
				if err := s.LoseSteer(ctx, "s", nil); err != nil {
					t.Fatal(err)
				}
			}
		}, MessageUncertain},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := testPath(t)
			s := openTest(t, path, Options{})
			addTest(t, s, "turn", "first", "add")
			takeTest(t, s)
			if m := steerTest(t, s, "add"); m.Turn != "turn" || m.Message != "add" {
				t.Fatalf("%+v", m)
			}
			c.then(t, s)
			closeTest(t, s)
			s = openTest(t, path, Options{})
			m := queuedTest(t, s, "add")
			if m.State != c.want || (len(m.Text) == 0) != (c.want == MessageCompleted) {
				t.Errorf("%s with %d bytes, want %s", m.State, len(m.Text), c.want)
			}
			if (m.Turn == "") != (c.want == MessageIntent) {
				t.Errorf("%s in the turn %q", m.State, m.Turn)
			}
			// An addition with no known outcome holds what comes next, even when
			// its turn has ended or was answered for.
			if r := receiptTest(t, s, "turn"); r.State == MessageUncertain {
				moveTest(t, s, "turn", MessageArrived)
			}
			_, err := s.TakeQueued(ctx, "s", Take{}, recordTest)
			if c.want == MessageUncertain && !errors.Is(err, ErrMessageHeld) {
				t.Errorf("the next message: %v", err)
			}
			if c.want == MessageCompleted && err != nil {
				t.Errorf("the next message: %v", err)
			}
		})
	}
}

func TestAdditionNeedsARunningTurn(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	addTest(t, s, "turn", "a", "b")
	take := func(id string, steer bool) (QueuedMessage, error) {
		return s.TakeQueued(ctx, "s", Take{ID: id, Revision: queuedTest(t, s, id).Revision, Steer: steer}, recordTest)
	}
	// No turn runs, so it gets one; and one that was taken before can be added
	// to a turn later, under an ID of its own.
	if m, err := take("b", true); err != nil || m.Turn != "" || m.State != MessageIntent {
		t.Fatalf("%+v %v", m, err)
	}
	m := must(s.TakeQueued(ctx, "s", Take{}, recordTest))(t)
	moveTest(t, s, m.Message, MessageSending)
	if _, err := take("b", true); !errors.Is(err, ErrMessageBusy) {
		t.Errorf("a turn that is only on its way: %v", err)
	}
	moveTest(t, s, m.Message, MessageAcknowledged)
	if _, err := take("b", false); !errors.Is(err, ErrMessageBusy) {
		t.Errorf("a provider that takes no additions: %v", err)
	}
	if m := steerTest(t, s, "b"); m.Message != "b#2" || receiptTest(t, s, "b").State != MessageWithdrawn {
		t.Errorf("%+v", m)
	}
	if _, err := take("a", true); !errors.Is(err, ErrMessageBusy) {
		t.Errorf("a second addition before the first is answered: %v", err)
	}
	must(s.SettleSteer(ctx, "s", "b", MessageAcknowledged, nil))(t)
	steerTest(t, s, "a")
	records := readAll(t, s, "s")
	if last := records[len(records)-1]; last.Kind != "queue.steering" || last.Turn != "a" || string(last.Payload) != "sent a" {
		t.Errorf("the last record is %s of %s", last.Kind, last.Turn)
	}
}

func TestOwnerAnswersForAMessage(t *testing.T) {
	ctx := context.Background()
	for _, steer := range []bool{false, true} {
		prepare := func(t *testing.T) (*Store, string) {
			s := openTest(t, testPath(t), Options{})
			addTest(t, s, "turn", "add", "next")
			takeTest(t, s)
			if !steer {
				moveTest(t, s, "turn", MessageUncertain)
				return s, "turn"
			}
			steerTest(t, s, "add")
			must(s.SettleSteer(ctx, "s", "add", MessageUncertain, nil))(t)
			moveTest(t, s, "turn", MessageCompleted)
			return s, "add"
		}
		t.Run(fmt.Sprintf("send again, addition=%v", steer), func(t *testing.T) {
			s, id := prepare(t)
			if _, err := s.RepeatQueued(ctx, "s2", id, "new", recordTest); !errors.Is(err, ErrNoMessage) {
				t.Errorf("from another session: %v", err)
			}
			if _, err := s.RepeatQueued(ctx, "s", id, "next", recordTest); !errors.Is(err, ErrMessageConflict) {
				t.Errorf("under an ID in use: %v", err)
			}
			for range 2 {
				m, err := s.RepeatQueued(ctx, "s", id, "new", recordTest)
				if err != nil || m.State != MessageIntent || m.Repeats != id || string(m.Text) != "text of "+id {
					t.Fatalf("%+v %v", m, err)
				}
			}
			if r := receiptTest(t, s, "new"); r.Repeats != id {
				t.Errorf("the new receipt repeats %q", r.Repeats)
			}
			if old := queuedTest(t, s, id); old.State != MessageResent || old.RepeatedBy != "new" || len(old.Text) != 0 {
				t.Errorf("the old message %+v", old)
			}
			if _, err := s.RepeatQueued(ctx, "s", id, "third", recordTest); !errors.Is(err, ErrMessageState) {
				t.Errorf("a second repeat: %v", err)
			}
			if _, err := s.SteerArrived(ctx, "s", id); err == nil {
				t.Error("a second answer was taken")
			}
			// It goes first, and can be edited like any other.
			must(s.EditQueued(ctx, "s", "new", 1, Payload("again")))(t)
			if m := takeTest(t, s); m.Message != "new#2" || string(m.Text) != "again" || receiptTest(t, s, "new#2").Repeats != id {
				t.Errorf("sent %+v", m)
			}
		})
	}
	t.Run("an addition arrived", func(t *testing.T) {
		s := openTest(t, testPath(t), Options{})
		addTest(t, s, "turn", "add", "next")
		takeTest(t, s)
		steerTest(t, s, "add")
		if _, err := s.SteerArrived(ctx, "s", "add"); !errors.Is(err, ErrMessageState) {
			t.Errorf("before the outcome was lost: %v", err)
		}
		must(s.SettleSteer(ctx, "s", "add", MessageUncertain, nil))(t)
		moveTest(t, s, "turn", MessageCompleted)
		if _, err := s.SteerArrived(ctx, "s", "turn"); !errors.Is(err, ErrNoMessage) {
			t.Errorf("a message that is no addition: %v", err)
		}
		for range 2 {
			if m, err := s.SteerArrived(ctx, "s", "add"); err != nil || m.State != MessageArrived || len(m.Text) != 0 {
				t.Errorf("%+v %v", m, err)
			}
		}
		if _, err := s.RepeatQueued(ctx, "s", "add", "new", recordTest); !errors.Is(err, ErrMessageState) {
			t.Errorf("a second answer: %v", err)
		}
		if m := takeTest(t, s); m.ID != "next" {
			t.Errorf("then came %q", m.ID)
		}
	})
}

func TestStoppedQueue(t *testing.T) {
	ctx := context.Background()
	path := testPath(t)
	s := openTest(t, path, Options{})
	stop := func(want string) {
		t.Helper()
		if r, found, err := s.StopQueue(ctx, "s"); err != nil || r.ID != want || found != (want != "") {
			t.Fatalf("stopped with %q under way, %v %v", r.ID, found, err)
		}
	}
	stop("")
	addTest(t, s, "a", "b")
	must(s.TakeQueued(ctx, "s", Take{}, recordTest))(t)
	stop("") // it was taken, but not sent
	if _, _, err := s.MoveMessage(ctx, "a", MessageChange{To: MessageSending, Generation: 1}); !errors.Is(err, ErrMessageState) {
		t.Fatalf("a stopped message could be sent: %v", err)
	}
	closeTest(t, s)
	s = openTest(t, path, Options{})
	wantLineup(t, s, "a=text of a held, b=text of b held")
	if _, err := s.TakeQueued(ctx, "s", Take{}, recordTest); !errors.Is(err, ErrNoMessage) {
		t.Errorf("a held message was taken: %v", err)
	}
	// What the owner writes later is not held, and a named one goes out.
	addTest(t, s, "c")
	if m := takeTest(t, s); m.ID != "c" {
		t.Errorf("after the stop came %q", m.ID)
	}
	stop("c")
	moveTest(t, s, "c", MessageCompleted)
	b := must(s.TakeQueued(ctx, "s", Take{ID: "b", Revision: 1}, recordTest))(t)
	if b.Held {
		t.Error("a message that was asked for is still held")
	}
	// Stopped while it is being sent, and then it comes back.
	moveTest(t, s, b.Message, MessageSending)
	stop("b")
	moveTest(t, s, b.Message, MessageIntent)
	wantLineup(t, s, "a=text of a held, b=text of b held")
	for range 2 {
		if err := s.ContinueQueue(ctx, "s"); err != nil {
			t.Fatal(err)
		}
	}
	wantLineup(t, s, "a=text of a, b=text of b")
}

// queueRace lets both sides act on one waiting message at once, many times.
func queueRace(t *testing.T, sides [2]func(s *Store, id string) bool, check func(s *Store, id string, won [2]bool)) {
	t.Helper()
	s := openTest(t, testPath(t), Options{})
	var total [2]int
	for round := range 60 {
		id := "m" + strconv.Itoa(round)
		addTest(t, s, id)
		start := make(chan struct{})
		var won [2]bool
		var group sync.WaitGroup
		for i, side := range sides {
			group.Go(func() {
				<-start
				// Each side gets a head start of 0 to 450 µs in turn. Without
				// it the scheduler lets the same side win every time.
				if i == round%2 {
					time.Sleep(time.Duration(round/2%10) * 50 * time.Microsecond)
				}
				won[i] = side(s, id)
			})
		}
		close(start)
		group.Wait()
		check(s, id, won)
		for i := range won {
			if won[i] {
				total[i]++
			}
		}
		// Leave nothing for the next round.
		switch m := queuedTest(t, s, id); m.State {
		case MessageSending:
			moveTest(t, s, m.Message, MessageCompleted)
		case MessageIntent:
			must(s.RemoveQueued(context.Background(), "s", id, m.Revision))(t)
		}
	}
	t.Logf("wins %v", total)
}

func TestQueueOnlyOneSideWins(t *testing.T) {
	ctx := context.Background()
	send := func(s *Store, id string) bool {
		m, err := s.TakeQueued(ctx, "s", Take{ID: id, Revision: 1}, recordTest)
		if err != nil {
			return false
		}
		r, moved, err := s.MoveMessage(ctx, m.Message, MessageChange{To: MessageSending, Generation: 1})
		return moved && err == nil && string(r.Text) == "text of "+id
	}
	edit := func(text string) func(*Store, string) bool {
		return func(s *Store, id string) bool {
			_, err := s.EditQueued(ctx, "s", id, 1, Payload(text))
			return err == nil
		}
	}
	remove := func(s *Store, id string) bool {
		_, err := s.RemoveQueued(ctx, "s", id, 1)
		return err == nil
	}
	for name, sides := range map[string][2]func(*Store, string) bool{
		"two senders": {send, send}, "send and edit": {send, edit("new")},
		"send and remove": {send, remove}, "two editors": {edit("terminal"), edit("web")},
	} {
		t.Run(name, func(t *testing.T) {
			queueRace(t, sides, func(_ *Store, id string, won [2]bool) {
				if won[0] == won[1] {
					t.Fatalf("%s: both sides report %v", id, won[0])
				}
			})
		})
	}
	// Stop always succeeds. Either it knows about the message, or the message
	// was not sent and is held.
	t.Run("send and stop", func(t *testing.T) {
		var under bool
		queueRace(t, [2]func(*Store, string) bool{send, func(s *Store, _ string) bool {
			_, found, err := s.StopQueue(ctx, "s")
			under = found
			return err == nil
		}}, func(s *Store, id string, won [2]bool) {
			m := queuedTest(t, s, id)
			sent := m.State == MessageSending
			if !won[1] || won[0] != sent {
				t.Fatalf("%s is %s, the sides report %v", id, m.State, won)
			}
			// A message asked for by its ID after the stop is sent and not held.
			if !sent && !m.Held || sent && under != m.Held {
				t.Fatalf("%s is %s, held %v, seen by the stop %v", id, m.State, m.Held, under)
			}
		})
	})
}

// The exact text is in the journal only while it is needed.
func TestQueueForgetsTexts(t *testing.T) {
	const canary = "canary-7d10b2"
	ctx := context.Background()
	path := testPath(t)
	s := openTest(t, path, Options{})
	for _, id := range []string{"sent", "added", "removed", "edited"} {
		must(s.AddQueued(ctx, "s", id, false, Payload(canary)))(t)
	}
	takeTest(t, s)
	steerTest(t, s, "added")
	must(s.SettleSteer(ctx, "s", "added", MessageAcknowledged, nil))(t)
	must(s.RemoveQueued(ctx, "s", "removed", 1))(t)
	must(s.EditQueued(ctx, "s", "edited", 1, Payload("clean")))(t)
	_, err := s.EditQueued(ctx, "s", "sent", 1, Payload(canary))
	open := must(s.OpenQueued(ctx, "s"))(t)
	if err == nil || strings.Contains(fmt.Sprintf("%v %+v %#v", err, open, open), canary) {
		t.Errorf("the text can be seen: %v %+v", err, open)
	}
	moveTest(t, s, "sent", MessageCompleted)
	wantLineup(t, s, "edited=clean")
	closeTest(t, s)
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(content), canary) {
		t.Error("a closed message is still in the file")
	}
}

const queueKillEnv = "MARSHAL_HOSTLOG_TEST_QUEUE_KILL"

// queueScript makes every kind of change to a queue. Each step is one write.
var queueScript = []func(context.Context, *Store) error{
	func(ctx context.Context, s *Store) error { return addScript(ctx, s, "a") },
	func(ctx context.Context, s *Store) error { return addScript(ctx, s, "b") },
	func(ctx context.Context, s *Store) error { return addScript(ctx, s, "c") },
	func(ctx context.Context, s *Store) error { return addScript(ctx, s, "d") },
	func(ctx context.Context, s *Store) error {
		_, err := s.EditQueued(ctx, "s", "b", 1, Payload("other b"))
		return err
	},
	func(ctx context.Context, s *Store) error {
		_, err := s.RemoveQueued(ctx, "s", "d", 1)
		return err
	},
	func(ctx context.Context, s *Store) error { return takeScript(ctx, s, Take{}) },
	func(ctx context.Context, s *Store) error {
		_, err := s.EditQueued(ctx, "s", "a", 1, Payload("other a"))
		return err
	},
	func(ctx context.Context, s *Store) error { return takeScript(ctx, s, Take{}) },
	func(ctx context.Context, s *Store) error { return moveScript(ctx, s, MessageSending) },
	func(ctx context.Context, s *Store) error { return moveScript(ctx, s, MessageAcknowledged) },
	func(ctx context.Context, s *Store) error {
		return takeScript(ctx, s, Take{ID: "c", Revision: 1, Steer: true})
	},
	func(ctx context.Context, s *Store) error {
		_, err := s.SettleSteer(ctx, "s", "c", MessageAcknowledged, nil)
		return err
	},
	func(ctx context.Context, s *Store) error { return moveScript(ctx, s, MessageUncertain) },
	func(ctx context.Context, s *Store) error {
		_, err := s.RepeatQueued(ctx, "s", "c", "c2", recordTest)
		return err
	},
	func(ctx context.Context, s *Store) error {
		_, _, err := s.StopQueue(ctx, "s")
		return err
	},
	func(ctx context.Context, s *Store) error { return s.ContinueQueue(ctx, "s") },
}

func addScript(ctx context.Context, s *Store, id string) error {
	_, err := s.AddQueued(ctx, "s", id, false, Payload(id))
	return err
}

func takeScript(ctx context.Context, s *Store, take Take) error {
	_, err := s.TakeQueued(ctx, "s", take, recordTest)
	return err
}

func moveScript(ctx context.Context, s *Store, to MessageState) error {
	_, _, err := s.MoveMessage(ctx, "a#2", MessageChange{To: to, Generation: 1})
	return err
}

// queueStory is the queue after each step of the script.
var queueStory = []string{
	"",
	"a=a",
	"a=a, b=b",
	"a=a, b=b, c=c",
	"a=a, b=b, c=c, d=d",
	"a=a, b=other b, c=c, d=d",
	"a=a, b=other b, c=c",
	"a=a, b=other b, c=c",
	"a=other a, b=other b, c=c",
	"a=other a, b=other b, c=c",
	"a=other a sending, b=other b, c=c",
	"a=other a acknowledged, b=other b, c=c",
	"a=other a acknowledged, b=other b, c=c sending",
	"a=other a acknowledged, b=other b, c=c acknowledged",
	"a=other a uncertain, b=other b, c=c uncertain",
	"c2=c, a=other a uncertain, b=other b",
	"c2=c held, a=other a uncertain, b=other b held",
	"c2=c, a=other a uncertain, b=other b",
}

// TestQueueKillHelper is not a test of its own: it is the process that
// TestQueueSurvivesAKillAtEveryStep kills.
func TestQueueKillHelper(t *testing.T) {
	args := strings.Split(os.Getenv(queueKillEnv), "|")
	if len(args) != 3 {
		t.Skip("runs only as a helper")
	}
	ctx := context.Background()
	at, _ := strconv.Atoi(args[1])
	count, _ := strconv.Atoi(args[2])
	armed := false
	s, err := Open(ctx, args[0], Options{Project: testProject, step: func(string) {
		if armed {
			if count--; count == 0 {
				_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
				select {}
			}
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	for i, change := range queueScript[:at+1] {
		armed = i == at
		if err := change(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	// The change has fewer steps than count.
	fmt.Println("finished")
}

// A process is killed at every step of every kind of change. What it leaves is
// the queue as it was before the change or after it, never anything else.
func TestQueueSurvivesAKillAtEveryStep(t *testing.T) {
	if len(queueStory) != len(queueScript)+1 {
		t.Fatal("the story does not match the script")
	}
	for i := range queueScript {
		t.Run(strconv.Itoa(i+1), func(t *testing.T) {
			t.Parallel()
			before, after := 0, 0
			for n := 1; ; n++ {
				path := filepath.Join(t.TempDir(), FileName)
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestQueueKillHelper$")
				cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%s|%d|%d", queueKillEnv, path, i, n))
				output, err := cmd.CombinedOutput()
				finished := err == nil && strings.Contains(string(output), "finished")
				if !finished && !wasKilled(err) {
					t.Fatalf("step %d: the process was not killed: %v\n%s", n, err, output)
				}
				s := openTest(t, path, Options{})
				got := lineup(t, s)
				closeTest(t, s)
				if finished {
					if got != queueStory[i+1] {
						t.Errorf("the change ends with %q, want %q", got, queueStory[i+1])
					}
					break
				}
				switch {
				case got == queueStory[i+1] && (after > 0 || got != queueStory[i]):
					after++
				case got == queueStory[i] && after == 0:
					before++
				default:
					t.Errorf("killed at step %d: the queue is %q", n, got)
				}
			}
			if before == 0 || (after == 0 && queueStory[i] != queueStory[i+1]) {
				t.Errorf("%d kills before the change and %d after it", before, after)
			}
		})
	}
}
