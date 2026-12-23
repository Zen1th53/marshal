package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

// queueHost is a conversation with a queue and a fake provider.
type queueHost struct {
	*outboxHost
	queue *SessionQueue
}

func newQueueHost(t *testing.T, caps chattransport.Capabilities) *queueHost {
	t.Helper()
	h := newOutboxHost(t)
	h.provider = sessiontest.NewProvider(caps)
	q := &queueHost{outboxHost: h}
	q.reopen()
	return q
}

// reopen is a new host: what the old one had in memory is gone, and so is its
// provider process.
func (h *queueHost) reopen() {
	h.t.Helper()
	_ = h.driver.Close()
	h.open("s")
	q, err := OpenSessionQueue(context.Background(), h.SessionOutbox)
	if err != nil {
		h.t.Fatal(err)
	}
	h.queue = q
	h.launch()
}

func (h *queueHost) add(ids ...string) {
	h.t.Helper()
	for _, id := range ids {
		if _, err := h.queue.Add(context.Background(), OutboxMessage{ID: id, Text: "text of " + id}); err != nil {
			h.t.Fatal(err)
		}
	}
}

func (h *queueHost) next() (hostlog.QueuedMessage, error) {
	return h.queue.Next(context.Background(), h.driver, h.generation)
}

func (h *queueHost) sendNow(id string) (hostlog.QueuedMessage, error) {
	h.t.Helper()
	return h.queue.SendNow(context.Background(), h.driver, h.generation, id, h.queued(id).Revision)
}

func (h *queueHost) queued(id string) hostlog.QueuedMessage {
	h.t.Helper()
	m, err := h.journal.Queued(context.Background(), "s", id)
	if err != nil {
		h.t.Fatal(err)
	}
	return m
}

func (h *queueHost) finish() {
	h.t.Helper()
	h.driver.Finish()
	h.observe()
}

func (h *queueHost) wantReceived(want ...string) {
	h.t.Helper()
	var got []string
	for _, turn := range h.provider.Received() {
		got = append(got, turn.ID+"="+turn.Text)
	}
	if !slices.Equal(got, want) {
		h.t.Errorf("the provider got %q, want %q", got, want)
	}
}

func (h *queueHost) wantState(id string, want hostlog.MessageState) {
	h.t.Helper()
	if m := h.queued(id); m.State != want {
		h.t.Errorf("%s is %s, want %s", id, m.State, want)
	}
}

func TestSessionQueueSendsInOrder(t *testing.T) {
	ctx := context.Background()
	h := newQueueHost(t, chattransport.Capabilities{})
	if _, err := h.next(); !errors.Is(err, hostlog.ErrNoMessage) {
		t.Fatalf("an empty queue: %v", err)
	}
	h.add("a", "b", "c", "d")
	if m, err := h.next(); err != nil || m.State != hostlog.MessageAcknowledged {
		t.Fatalf("%+v %v", m, err)
	}
	// While the agent works, the others can still be changed.
	if _, err := h.next(); !errors.Is(err, hostlog.ErrMessageBusy) {
		t.Errorf("a second turn: %v", err)
	}
	if _, err := h.queue.Edit(ctx, "b", 1, "other b"); err != nil {
		t.Error(err)
	}
	if _, err := h.queue.Remove(ctx, "c", 1); err != nil {
		t.Error(err)
	}
	if _, err := h.queue.Edit(ctx, "a", 1, "too late"); !errors.Is(err, hostlog.ErrMessageState) {
		t.Errorf("editing a sent message: %v", err)
	}
	h.finish()
	h.reopen()
	for range 2 {
		if _, err := h.next(); err != nil {
			t.Fatal(err)
		}
		h.finish()
	}
	h.wantReceived("a=text of a", "b#2=other b", "d=text of d")
	if open, err := h.queue.Open(ctx); err != nil || len(open) != 0 {
		t.Errorf("open: %+v %v", open, err)
	}
	h.add("a") // a client that lost the answer
	if _, err := h.next(); !errors.Is(err, hostlog.ErrNoMessage) {
		t.Errorf("a repeated request was queued again: %v", err)
	}
}

func TestSessionQueueRefusesWhatItCouldNeverSend(t *testing.T) {
	h := newQueueHost(t, chattransport.Capabilities{})
	h.add("a")
	for name, text := range map[string]string{
		"blank": " \n", "long": strings.Repeat("x", hostlog.MaxPayload),
		"long once it is recorded": strings.Repeat("\n", hostlog.MaxPayload/2),
	} {
		if _, err := h.queue.Add(context.Background(), OutboxMessage{ID: "x", Text: text}); !errors.Is(err, hostlog.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := h.queue.Edit(context.Background(), "a", 1, text); !errors.Is(err, hostlog.ErrInvalid) {
			t.Errorf("%s as an edit: %v", name, err)
		}
	}
	for i := range hostlog.MaxQueued - 1 {
		h.add(fmt.Sprint(i))
	}
	if _, err := h.queue.Add(context.Background(), OutboxMessage{ID: "x", Text: "x"}); !errors.Is(err, hostlog.ErrQueueFull) {
		t.Errorf("a full queue: %v", err)
	}
}

// The message goes back to its place, with its text, and can still be changed.
func TestSessionQueueAtABadTime(t *testing.T) {
	h := newQueueHost(t, chattransport.Capabilities{})
	h.add("a", "b")
	h.provider.Fail(sessiontest.StepOutput, sessiontest.Crash)
	h.driver.Say("the process ends and nobody has seen it")
	if m, err := h.next(); !errors.Is(err, chattransport.ErrNotRunning) || m.ID != "a" || m.State != hostlog.MessageIntent {
		t.Fatalf("%+v %v", m, err)
	}
	if _, err := h.queue.Edit(context.Background(), "a", 1, "other a"); err != nil {
		t.Fatal(err)
	}
	h.launch()
	for range 2 {
		if _, err := h.next(); err != nil {
			t.Fatal(err)
		}
		h.finish()
	}
	h.wantReceived("a#2=other a", "b=text of b")
}

// The owner acts between the moment a message is taken and the moment it is sent.
func TestSessionQueueWhileAMessageIsBeingSent(t *testing.T) {
	ctx := context.Background()
	act := map[string]func(*queueHost, uint64) error{
		"edit": func(h *queueHost, revision uint64) error {
			_, err := h.queue.Edit(ctx, "a", revision, "other a")
			return err
		},
		"remove": func(h *queueHost, revision uint64) error {
			_, err := h.queue.Remove(ctx, "a", revision)
			return err
		},
		"stop": func(h *queueHost, _ uint64) error { return h.queue.Stop(ctx, h.driver) },
	}
	for name, change := range act {
		t.Run(name+" before the send", func(t *testing.T) {
			h := newQueueHost(t, chattransport.Capabilities{Interrupt: true})
			h.add("a")
			h.queue.step = func(step string) {
				if step == "taken" {
					if err := change(h, 1); err != nil {
						t.Error(err)
					}
				}
			}
			m, err := h.next()
			if err != nil || m.State == hostlog.MessageAcknowledged {
				t.Errorf("%+v %v", m, err)
			}
			h.wantReceived()
			h.queue.step = func(string) {}
			switch name {
			case "edit":
				if _, err := h.next(); err != nil {
					t.Error(err)
				}
				h.wantReceived("a#2=other a")
			case "remove":
				h.wantState("a", hostlog.MessageWithdrawn)
			case "stop":
				if _, err := h.next(); !errors.Is(err, hostlog.ErrNoMessage) {
					t.Errorf("after the stop: %v", err)
				}
			}
		})
		t.Run(name+" during the send", func(t *testing.T) {
			h := newQueueHost(t, chattransport.Capabilities{Interrupt: true})
			h.add("a", "b")
			var got error
			m, err := h.queue.Next(ctx, callDriver{h.driver, func(ctx context.Context) error {
				got = change(h, 1) // the provider does not have it yet
				return h.driver.Send(ctx, chattransport.Turn{ID: "a", Text: "text of a"}, chattransport.Delivery{})
			}}, h.generation)
			if err != nil || m.State != hostlog.MessageAcknowledged {
				t.Fatalf("%+v %v", m, err)
			}
			h.wantReceived("a=text of a")
			h.observe()
			if name != "stop" {
				if !errors.Is(got, hostlog.ErrMessageState) {
					t.Errorf("%s: %v", name, got)
				}
				h.wantState("a", hostlog.MessageAcknowledged)
				return
			}
			// The turn that began after the stop was interrupted all the same.
			if got != nil {
				t.Error(got)
			}
			h.wantState("a", hostlog.MessageCompleted)
			if !h.queued("b").Held {
				t.Error("the next message is not held")
			}
		})
	}
}

func TestSessionQueueStop(t *testing.T) {
	ctx := context.Background()
	h := newQueueHost(t, chattransport.Capabilities{Interrupt: true})
	if err := h.queue.Stop(ctx, h.driver); err != nil {
		t.Fatalf("nothing to stop: %v", err)
	}
	h.add("a", "b", "c")
	if _, err := h.next(); err != nil {
		t.Fatal(err)
	}
	if err := h.queue.Stop(ctx, h.driver); err != nil {
		t.Fatal(err)
	}
	h.observe()
	h.wantState("a", hostlog.MessageCompleted)
	h.reopen()
	if _, err := h.next(); !errors.Is(err, hostlog.ErrNoMessage) {
		t.Errorf("after the stop: %v", err)
	}
	h.add("d")
	if _, err := h.next(); err != nil {
		t.Error(err)
	}
	h.finish()
	if err := h.queue.Continue(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := h.next(); err != nil {
		t.Error(err)
	}
	h.wantReceived("a=text of a", "d=text of d", "b=text of b")
	// A provider that cannot be interrupted: the owner is told, and nothing
	// follows the running turn.
	h.provider = sessiontest.NewProvider(chattransport.Capabilities{})
	h.finish()
	h.launch()
	if _, err := h.next(); err != nil {
		t.Fatal(err)
	}
	h.add("e")
	if err := h.queue.Stop(ctx, h.driver); !errors.Is(err, chattransport.ErrUnsupported) {
		t.Errorf("stop: %v", err)
	}
	h.finish()
	if _, err := h.next(); !errors.Is(err, hostlog.ErrNoMessage) {
		t.Errorf("after the stop: %v", err)
	}
}

// The owner acts at the same moment as Next. Either nothing is sent, or the
// owner is told that it was too late, and a stop interrupts what was sent. That
// is an ordinary outcome for Next, not an error.
func TestSessionQueueOwnerAgainstNext(t *testing.T) {
	ctx := context.Background()
	for name, act := range map[string]func(*queueHost, string) error{
		"stop": func(h *queueHost, _ string) error { return h.queue.Stop(ctx, h.driver) },
		"edit": func(h *queueHost, id string) error {
			_, err := h.queue.Edit(ctx, id, 1, "edited")
			return err
		},
		"remove": func(h *queueHost, id string) error {
			_, err := h.queue.Remove(ctx, id, 1)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newQueueHost(t, chattransport.Capabilities{Interrupt: true})
			sent := 0
			for round := range 60 {
				id := fmt.Sprintf("m%d", round)
				h.add(id)
				start := make(chan struct{})
				var group sync.WaitGroup
				var acted error
				group.Go(func() {
					<-start
					if _, err := h.next(); err != nil && !errors.Is(err, hostlog.ErrNoMessage) {
						t.Error(err)
					}
				})
				group.Go(func() {
					<-start
					// Reach every moment of the send, whatever the disk's speed.
					time.Sleep(time.Duration(round) * 50 * time.Microsecond)
					acted = act(h, id)
				})
				close(start)
				group.Wait()
				h.observe()
				m := h.queued(id)
				under := m.State == hostlog.MessageAcknowledged || m.State == hostlog.MessageCompleted
				if under {
					sent++
				}
				if name == "stop" {
					if acted != nil || m.State != hostlog.MessageCompleted && !(m.State == hostlog.MessageIntent && m.Held) {
						t.Fatalf("%s is %s, held %v, %v", id, m.State, m.Held, acted)
					}
				} else if edited := m.Message == id+"#2"; under && !edited != errors.Is(acted, hostlog.ErrMessageState) || !under && acted != nil {
					t.Fatalf("%s is %s as %q, %v", id, m.State, m.Message, acted)
				}
				if m.State == hostlog.MessageIntent {
					if _, err := h.queue.Remove(ctx, id, m.Revision); err != nil {
						t.Fatal(err)
					}
				}
				h.finish()
			}
			if got := len(h.provider.Received()); got != sent {
				t.Errorf("the provider got %d messages, the queue says %d", got, sent)
			}
			t.Logf("%d of 60 were sent", sent)
		})
	}
}

func TestSendNow(t *testing.T) {
	h := newQueueHost(t, chattransport.Capabilities{})
	h.add("a", "b", "c")
	if _, err := h.sendNow("b"); err != nil {
		t.Fatal(err)
	}
	// This provider takes no additions, and nobody interrupts it.
	if _, err := h.sendNow("c"); !errors.Is(err, hostlog.ErrMessageBusy) {
		t.Errorf("during a turn: %v", err)
	}
	if _, err := h.queue.SendNow(context.Background(), h.driver, h.generation, "", 0); !errors.Is(err, hostlog.ErrNoMessage) {
		t.Errorf("no message: %v", err)
	}
	h.wantState("b", hostlog.MessageAcknowledged)
	for range 2 {
		h.finish()
		if _, err := h.next(); err != nil {
			t.Fatal(err)
		}
	}
	h.wantReceived("b=text of b", "a=text of a", "c=text of c")
}

func TestSendNowAddsToTheRunningTurn(t *testing.T) {
	ctx := context.Background()
	steering := chattransport.Capabilities{Steer: true, Interrupt: true}
	running := func(t *testing.T) *queueHost {
		h := newQueueHost(t, steering)
		h.add("turn", "next", "add")
		if _, err := h.next(); err != nil {
			t.Fatal(err)
		}
		return h
	}
	t.Run("it ends with its turn", func(t *testing.T) {
		h := running(t)
		if m, err := h.sendNow("add"); err != nil || m.Turn != "turn" || m.State != hostlog.MessageAcknowledged {
			t.Fatalf("%+v %v", m, err)
		}
		h.finish()
		h.wantState("add", hostlog.MessageCompleted)
		if _, err := h.next(); err != nil {
			t.Error(err)
		}
		h.wantReceived("turn=text of turn", "add=text of add", "next=text of next")
	})
	t.Run("the turn ended first", func(t *testing.T) {
		h := running(t)
		h.driver.Finish() // and nobody has seen it yet
		if m, err := h.sendNow("add"); !errors.Is(err, chattransport.ErrRefused) || m.State != hostlog.MessageIntent {
			t.Fatalf("%+v %v", m, err)
		}
		h.observe()
		for range 2 {
			if _, err := h.next(); err != nil {
				t.Fatal(err)
			}
			h.finish()
		}
		h.wantReceived("turn=text of turn", "next=text of next", "add=text of add")
	})
	// The provider dies. The addition is never sent again by itself, whether it
	// had arrived or not, and the owner answers for it.
	for _, c := range []struct {
		name  string
		lose  func(*queueHost)
		count int
	}{
		{"lost on its way", func(h *queueHost) {
			h.provider.Fail(sessiontest.StepSend, sessiontest.Crash)
			if _, err := h.sendNow("add"); err == nil {
				h.t.Error("no error")
			}
		}, 0},
		{"lost after it arrived", func(h *queueHost) {
			h.provider.Fail(sessiontest.StepReceived, sessiontest.Crash)
			if _, err := h.sendNow("add"); err == nil {
				h.t.Error("no error")
			}
		}, 1},
		{"lost with its turn", func(h *queueHost) {
			if _, err := h.sendNow("add"); err != nil {
				h.t.Error(err)
			}
			h.provider.Fail(sessiontest.StepOutput, sessiontest.Crash)
			h.driver.Say("working")
		}, 1},
		{"the host stopped during the call", func(h *queueHost) {
			defer func() { _ = recover() }()
			h.queue.step = func(step string) {
				if step == "steered" {
					panic(hostStop{step})
				}
			}
			_, _ = h.sendNow("add")
		}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := running(t)
			c.lose(h)
			h.observe()
			h.reopen()
			h.wantState("add", hostlog.MessageUncertain)
			for _, message := range []string{"turn", "add"} {
				if m, err := h.next(); !errors.Is(err, hostlog.ErrMessageHeld) {
					t.Fatalf("before the answer for %s: %+v %v", message, m, err)
				}
				if _, err := h.sendNow("next"); !errors.Is(err, hostlog.ErrMessageHeld) {
					t.Fatalf("send now before the answer for %s: %v", message, err)
				}
				var err error
				if h.count(message) == 0 {
					_, err = h.queue.SendAgain(ctx, message, message+"-again")
				} else {
					err = h.queue.Arrived(ctx, message)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			for {
				_, err := h.next()
				if errors.Is(err, hostlog.ErrNoMessage) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				h.finish()
			}
			if c.count == 0 {
				h.wantReceived("turn=text of turn", "add-again=text of add", "next=text of next")
			} else {
				h.wantReceived("turn=text of turn", "add=text of add", "next=text of next")
			}
		})
	}
}

func (h *queueHost) count(message string) (n int) {
	for _, id := range h.received() {
		if id == message {
			n++
		}
	}
	return n
}

// A notice of Marshal gets a turn of its own. If that is lost, nobody has to
// answer for it and nothing waits.
func TestLostNoticeHoldsNoQueue(t *testing.T) {
	h := newQueueHost(t, chattransport.Capabilities{Steer: true})
	h.add("turn")
	if _, err := h.queue.Add(context.Background(), OutboxMessage{ID: "notice", Text: "text of notice", Notice: true}); err != nil {
		t.Fatal(err)
	}
	h.add("next")
	if _, err := h.next(); err != nil {
		t.Fatal(err)
	}
	if _, err := h.sendNow("notice"); !errors.Is(err, hostlog.ErrMessageBusy) {
		t.Errorf("a notice during a turn: %v", err)
	}
	h.wantState("notice", hostlog.MessageIntent)
	h.finish()
	h.provider.Fail(sessiontest.StepReceived, sessiontest.Crash)
	if _, err := h.next(); err == nil {
		t.Error("a lost notice gave no error")
	}
	h.observe()
	h.reopen()
	h.wantState("notice", hostlog.MessageInterrupted)
	if _, err := h.next(); err != nil {
		t.Errorf("after the lost notice: %v", err)
	}
	h.wantReceived("turn=text of turn", "notice=text of notice", "next=text of next")
}

// The outcome of an addition cannot be saved. The next request settles it.
func TestSendNowWithAnUnsavedOutcome(t *testing.T) {
	h := newQueueHost(t, chattransport.Capabilities{Steer: true})
	h.add("turn", "add", "next")
	if _, err := h.next(); err != nil {
		t.Fatal(err)
	}
	working := h.journal
	broken := openOutboxJournal(t, t.TempDir()+"/"+hostlog.FileName, 0)
	_ = broken.Close()
	h.queue.step = func(step string) {
		if step == "steered" {
			h.SessionOutbox.journal = broken
		}
	}
	if m, err := h.sendNow("add"); err == nil || m.State != hostlog.MessageSending {
		t.Fatalf("%+v %v", m, err)
	}
	h.SessionOutbox.journal = working
	h.finish()
	if _, err := h.next(); !errors.Is(err, hostlog.ErrMessageHeld) {
		t.Errorf("the next message: %v", err)
	}
	h.wantState("add", hostlog.MessageUncertain)
	h.wantReceived("turn=text of turn", "add=text of add")
}

// The provider gets the exact text. The journal's records and the errors have
// none of the secrets in it.
func TestSessionQueueMasksWhatItRecords(t *testing.T) {
	ctx := context.Background()
	h := newQueueHost(t, chattransport.Capabilities{Steer: true})
	token := "ghp_" + strings.Repeat("aB3dE6", 6)
	text := "use " + token + " and known-secret-value please"
	for _, id := range []string{"turn", "add"} {
		if _, err := h.queue.Add(ctx, OutboxMessage{ID: id, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.next(); err != nil {
		t.Fatal(err)
	}
	_, err := h.queue.SendNow(ctx, steerDriver{h.driver, func() error {
		return errors.New("write failed after " + token + " known-secret-value")
	}}, h.generation, "add", 1)
	if err == nil || strings.Contains(err.Error(), token) || strings.Contains(err.Error(), "known-secret-value") {
		t.Errorf("the error: %v", err)
	}
	h.finish()
	if m, err := h.queue.SendAgain(ctx, "add", "again"); err != nil || string(m.Text) != text {
		t.Fatalf("the text to send again changed: %v", err)
	}
	if _, err := h.next(); err != nil {
		t.Fatal(err)
	}
	h.wantReceived("turn="+text, "again="+text)
	page, err := h.journal.Read(ctx, hostlog.Cursor{Session: "s"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	shown := 0
	for _, r := range page.Records {
		payload := string(r.Payload)
		if strings.Contains(payload, token) || strings.Contains(payload, "known-secret-value") {
			t.Errorf("a %s record has the secret", r.Kind)
		}
		if strings.Contains(payload, `"text":"use `) {
			shown++
		}
	}
	if shown != 3 {
		t.Errorf("%d records show a masked text, want one for each message sent", shown)
	}
}

// steerDriver runs a function in the place of an addition.
type steerDriver struct {
	chattransport.SessionDriver
	send func() error
}

func (d steerDriver) Send(context.Context, chattransport.Turn, chattransport.Delivery) error {
	return d.send()
}
