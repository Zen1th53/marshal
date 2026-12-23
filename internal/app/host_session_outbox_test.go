package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

func openOutboxJournal(t *testing.T, path string, limit int64) *hostlog.Store {
	t.Helper()
	journal, err := hostlog.Open(context.Background(), path, hostlog.Options{Project: "project-1", MaxBytes: limit})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = journal.Close() })
	return journal
}

// outboxHost is one conversation with a fake provider.
type outboxHost struct {
	*SessionOutbox
	t          *testing.T
	journal    *hostlog.Store
	provider   *sessiontest.Provider
	driver     *sessiontest.Driver
	generation uint64
}

func newOutboxHost(t *testing.T) *outboxHost {
	t.Helper()
	h := &outboxHost{t: t, journal: openOutboxJournal(t, filepath.Join(t.TempDir(), hostlog.FileName), 0), provider: sessiontest.NewProvider(chattransport.Capabilities{Resume: true})}
	h.open("s")
	h.launch()
	return h
}

func (h *outboxHost) open(session string) {
	h.t.Helper()
	o, err := OpenSessionOutbox(context.Background(), h.journal, session, []string{"known-secret-value"})
	if err != nil {
		h.t.Fatal(err)
	}
	h.SessionOutbox = o
}

// launch starts the next provider process with a new driver.
func (h *outboxHost) launch() {
	h.t.Helper()
	h.generation++
	h.driver = h.provider.Driver(chattransport.DriverOptions{Generation: h.generation})
	if err := h.driver.Start(context.Background(), chattransport.Session{}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *outboxHost) prepare(id string, notice bool) {
	h.t.Helper()
	if r, err := h.Prepare(context.Background(), OutboxMessage{ID: id, Text: "text of " + id, Notice: notice}); err != nil || r.State != hostlog.MessageIntent {
		h.t.Fatalf("prepare %s: %s %v", id, r.State, err)
	}
}

func (h *outboxHost) deliver(id string) (hostlog.Receipt, error) {
	return h.Deliver(context.Background(), h.driver, h.generation, id)
}

func (h *outboxHost) observe() {
	h.t.Helper()
	for {
		select {
		case seen, ok := <-h.driver.Events():
			if !ok {
				return
			}
			if err := h.Observe(context.Background(), seen); err != nil {
				h.t.Fatal(err)
			}
		default:
			return
		}
	}
}

func (h *outboxHost) state(id string) hostlog.MessageState {
	h.t.Helper()
	r, err := h.journal.Receipt(context.Background(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	return r.State
}

func (h *outboxHost) want(id string, state hostlog.MessageState) {
	h.t.Helper()
	if got := h.state(id); got != state {
		h.t.Errorf("%s is %s, want %s", id, got, state)
	}
}

func (h *outboxHost) received() (ids []string) {
	for _, turn := range h.provider.Received() {
		ids = append(ids, turn.ID)
	}
	return ids
}

func TestOutboxSendsOnceAndCompletes(t *testing.T) {
	h := newOutboxHost(t)
	h.prepare("m", false)
	if r, err := h.deliver("m"); err != nil || r.State != hostlog.MessageAcknowledged {
		t.Fatalf("deliver: %s %v", r.State, err)
	}
	h.driver.Say("working")
	h.driver.Finish()
	h.observe()
	h.want("m", hostlog.MessageCompleted)
	// A client that lost the answer asks for the same thing again.
	r, err := h.Prepare(context.Background(), OutboxMessage{ID: "m", Text: "text of m"})
	if err != nil || r.State != hostlog.MessageCompleted {
		t.Errorf("again: %s %v", r.State, err)
	}
	if r, err := h.deliver("m"); err != nil || r.State != hostlog.MessageCompleted {
		t.Errorf("deliver again: %s %v", r.State, err)
	}
	if _, err := h.Prepare(context.Background(), OutboxMessage{ID: "m", Text: "other text"}); !errors.Is(err, hostlog.ErrMessageConflict) {
		t.Errorf("the same ID with other text: %v", err)
	}
	turns := h.provider.Received()
	if len(turns) != 1 || turns[0].Text != "text of m" || !turns[0].Owner {
		t.Errorf("the provider got %+v", turns)
	}
}

func TestOutboxOutcomes(t *testing.T) {
	for _, c := range []struct {
		name     string
		step     sessiontest.Step
		fault    sessiontest.Fault
		owner    hostlog.MessageState
		notice   hostlog.MessageState
		received int
	}{
		{"refused", sessiontest.StepSend, sessiontest.Refuse, hostlog.MessageRefused, hostlog.MessageRefused, 0},
		{"lost on its way", sessiontest.StepSend, sessiontest.Crash, hostlog.MessageUncertain, hostlog.MessageInterrupted, 0},
		{"lost after it arrived", sessiontest.StepReceived, sessiontest.Crash, hostlog.MessageUncertain, hostlog.MessageInterrupted, 1},
		{"provider error", sessiontest.StepReceived, sessiontest.Refuse, hostlog.MessageCompleted, hostlog.MessageCompleted, 1},
		{"lost during the answer", sessiontest.StepOutput, sessiontest.Crash, hostlog.MessageUncertain, hostlog.MessageInterrupted, 1},
		{"lost before the result", sessiontest.StepResult, sessiontest.Crash, hostlog.MessageUncertain, hostlog.MessageInterrupted, 1},
	} {
		for _, notice := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s notice=%v", c.name, notice), func(t *testing.T) {
				h := newOutboxHost(t)
				h.prepare("m", notice)
				h.prepare("next", false)
				h.provider.Fail(c.step, c.fault)
				_, _ = h.deliver("m")
				h.driver.Say("working")
				h.driver.Finish()
				h.observe()
				want := c.owner
				if notice {
					want = c.notice
				}
				h.want("m", want)
				if n := len(h.provider.Received()); n != c.received {
					t.Errorf("the provider got %d messages", n)
				}
				h.launch()
				r, err := h.deliver("next")
				if want == hostlog.MessageUncertain {
					if !errors.Is(err, hostlog.ErrMessageHeld) || r.State != hostlog.MessageIntent {
						t.Errorf("the next message: %s %v", r.State, err)
					}
				} else if err != nil || r.State != hostlog.MessageAcknowledged {
					t.Errorf("the next message: %s %v", r.State, err)
				}
			})
		}
	}
}

func TestOutboxOwnerAnswers(t *testing.T) {
	ctx := context.Background()
	uncertain := func(t *testing.T) *outboxHost {
		h := newOutboxHost(t)
		h.prepare("m", false)
		h.provider.Fail(sessiontest.StepSend, sessiontest.Crash)
		if _, err := h.deliver("m"); err == nil {
			t.Fatal("a lost send gave no error")
		}
		h.observe()
		h.launch()
		h.prepare("next", false)
		// Neither time, another try, a notice nor a restart gets around it.
		h.prepare("notice", true)
		for range 2 {
			if r, err := h.deliver("m"); err != nil || r.State != hostlog.MessageUncertain {
				t.Fatalf("the uncertain message: %s %v", r.State, err)
			}
			for _, id := range []string{"next", "notice"} {
				if _, err := h.deliver(id); !errors.Is(err, hostlog.ErrMessageHeld) {
					t.Fatalf("%s: %v", id, err)
				}
			}
			h.open("s")
		}
		if _, err := h.Withdraw(ctx, "m"); !errors.Is(err, hostlog.ErrMessageState) {
			t.Fatalf("withdraw: %v", err)
		}
		if got := h.received(); len(got) != 0 {
			t.Fatalf("sent %v", got)
		}
		return h
	}
	t.Run("it arrived", func(t *testing.T) {
		h := uncertain(t)
		if r, err := h.Arrived(ctx, "m"); err != nil || r.State != hostlog.MessageArrived {
			t.Fatalf("%s %v", r.State, err)
		}
		if _, err := h.SendAgain(ctx, "m", "again"); !errors.Is(err, hostlog.ErrMessageState) {
			t.Errorf("a second answer: %v", err)
		}
		if _, err := h.deliver("next"); err != nil {
			t.Error(err)
		}
		if got := h.received(); !slices.Equal(got, []string{"next"}) {
			t.Errorf("sent %v", got)
		}
	})
	t.Run("send again", func(t *testing.T) {
		h := uncertain(t)
		for range 2 {
			if r, err := h.SendAgain(ctx, "m", "again"); err != nil || r.State != hostlog.MessageIntent || r.Repeats != "m" {
				t.Fatalf("%+v %v", r, err)
			}
		}
		if _, err := h.Arrived(ctx, "m"); !errors.Is(err, hostlog.ErrMessageState) {
			t.Errorf("a second answer: %v", err)
		}
		if _, err := h.deliver("again"); err != nil {
			t.Error(err)
		}
		turns := h.provider.Received()
		if len(turns) != 1 || turns[0].ID != "again" || turns[0].Text != "text of m" {
			t.Errorf("sent %+v", turns)
		}
	})
}

func TestOutboxWithdraw(t *testing.T) {
	h := newOutboxHost(t)
	h.prepare("m", false)
	if r, err := h.Withdraw(context.Background(), "m"); err != nil || r.State != hostlog.MessageWithdrawn {
		t.Fatalf("%s %v", r.State, err)
	}
	if r, err := h.deliver("m"); err != nil || r.State != hostlog.MessageWithdrawn || len(h.provider.Received()) != 0 {
		t.Errorf("a withdrawn message: %s %v, sent %v", r.State, err, h.received())
	}
}

// Nothing an older process says changes a message, and nothing said late
// answers for the owner.
func TestOutboxIgnoresLateEvents(t *testing.T) {
	h := newOutboxHost(t)
	h.prepare("m", false)
	if _, err := h.deliver("m"); err != nil {
		t.Fatal(err)
	}
	h.driver.Late("too late")
	if err := h.driver.Resume(context.Background(), chattransport.SessionRef{ID: "x"}); err != nil {
		t.Fatal(err)
	}
	h.generation++
	h.observe()
	h.want("m", hostlog.MessageUncertain)
	if _, err := h.Arrived(context.Background(), "m"); err != nil {
		t.Fatal(err)
	}
	h.prepare("next", false)
	if _, err := h.deliver("next"); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []chattransport.EventKind{chattransport.EventResult, chattransport.EventExit} {
		if err := h.Observe(context.Background(), chattransport.Observation{Generation: 1, Turn: "next", Event: &chattransport.Event{Kind: kind}}); err != nil {
			t.Fatal(err)
		}
	}
	h.want("next", hostlog.MessageAcknowledged)
	// Events that name no message, or an unknown one, are not ours.
	for _, turn := range []chattransport.TurnID{"", "unknown"} {
		if err := h.Observe(context.Background(), chattransport.Observation{Generation: h.generation, Turn: turn, Event: &chattransport.Event{Kind: chattransport.EventResult}}); err != nil {
			t.Errorf("turn %q: %v", turn, err)
		}
	}
	h.want("next", hostlog.MessageAcknowledged)
	h.driver.Finish()
	h.observe()
	h.want("next", hostlog.MessageCompleted)
}

func TestOutboxKeepsMessagesOfADeadProcess(t *testing.T) {
	h := newOutboxHost(t)
	h.prepare("m", false)
	if err := h.Ended(context.Background(), h.generation); err != nil {
		t.Fatal(err)
	}
	if r, err := h.deliver("m"); !errors.Is(err, chattransport.ErrNotRunning) || r.State != hostlog.MessageIntent {
		t.Fatalf("%s %v", r.State, err)
	}
	h.launch()
	if r, err := h.deliver("m"); err != nil || r.State != hostlog.MessageAcknowledged {
		t.Errorf("%s %v", r.State, err)
	}
}

// "Not now" is no refusal of the message: it stays saved with its exact text
// and goes out later.
func TestOutboxKeepsMessagesThatCameAtABadTime(t *testing.T) {
	ctx := context.Background()
	t.Run("the process died and nobody has seen it yet", func(t *testing.T) {
		h := newOutboxHost(t)
		h.prepare("m", false)
		h.provider.Fail(sessiontest.StepOutput, sessiontest.Crash)
		h.driver.Say("between two messages")
		if r, err := h.deliver("m"); !errors.Is(err, chattransport.ErrNotRunning) || r.State != hostlog.MessageIntent || string(r.Text) != "text of m" {
			t.Fatalf("%+v %v", r, err)
		}
		h.observe()
		h.launch()
		if r, err := h.deliver("m"); err != nil || r.State != hostlog.MessageAcknowledged {
			t.Errorf("%s %v", r.State, err)
		}
	})
	t.Run("the provider is still busy with an uncertain message", func(t *testing.T) {
		h := newOutboxHost(t)
		h.prepare("m", false)
		h.provider.Fail(sessiontest.StepSend, sessiontest.Silent)
		short := newSendDeadline(ctx)
		if r, err := h.Deliver(short, short.driver(h.driver), 1, "m"); err == nil || r.State != hostlog.MessageUncertain {
			t.Fatalf("%s %v", r.State, err)
		}
		if _, err := h.SendAgain(ctx, "m", "again"); err != nil {
			t.Fatal(err)
		}
		if r, err := h.deliver("again"); !errors.Is(err, chattransport.ErrTurnBusy) || r.State != hostlog.MessageIntent || string(r.Text) != "text of m" {
			t.Fatalf("%+v %v", r, err)
		}
		h.launch()
		if r, err := h.deliver("again"); err != nil || r.State != hostlog.MessageAcknowledged {
			t.Errorf("%s %v", r.State, err)
		}
		if got := h.received(); !slices.Equal(got, []string{"again"}) {
			t.Errorf("sent %v", got)
		}
	})
}

// sendDeadline is a context whose time runs out 30 ms after the message is on its
// way to the provider. A deadline for the whole delivery can pass on a slow disk
// while the message is still being saved, and then nothing is sent.
type sendDeadline struct {
	context.Context
	over chan struct{}
}

func newSendDeadline(ctx context.Context) *sendDeadline {
	return &sendDeadline{ctx, make(chan struct{})}
}

func (c *sendDeadline) Done() <-chan struct{} { return c.over }

func (c *sendDeadline) Err() error {
	select {
	case <-c.over:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func (c *sendDeadline) driver(d chattransport.SessionDriver) chattransport.SessionDriver {
	return sendDeadlineDriver{d, c}
}

type sendDeadlineDriver struct {
	chattransport.SessionDriver
	deadline *sendDeadline
}

func (d sendDeadlineDriver) Send(ctx context.Context, turn chattransport.Turn, o chattransport.Delivery) error {
	time.AfterFunc(30*time.Millisecond, func() { close(d.deadline.over) })
	return d.SessionDriver.Send(ctx, turn, o)
}

// callDriver runs a function in the place of Send.
type callDriver struct {
	chattransport.SessionDriver
	send func(context.Context) error
}

func (d callDriver) Send(ctx context.Context, _ chattransport.Turn, _ chattransport.Delivery) error {
	return d.send(ctx)
}

// The provider can finish or end before the call that sent the message returns.
func TestOutboxEventsDuringTheCall(t *testing.T) {
	event := func(kind chattransport.EventKind) chattransport.Observation {
		return chattransport.Observation{Generation: 1, Turn: "m", Event: &chattransport.Event{Kind: kind}}
	}
	result, exit := event(chattransport.EventResult), event(chattransport.EventExit)
	newer := event(chattransport.EventSession)
	newer.Generation, newer.Turn = 2, ""
	for _, c := range []struct {
		name   string
		events []chattransport.Observation
		sent   error
		want   hostlog.MessageState
	}{
		{"finished", []chattransport.Observation{result}, nil, hostlog.MessageCompleted},
		{"finished and ended", []chattransport.Observation{result, exit}, nil, hostlog.MessageCompleted},
		{"finished, then the call failed", []chattransport.Observation{result}, errors.New("pipe"), hostlog.MessageCompleted},
		{"ended", []chattransport.Observation{exit}, nil, hostlog.MessageUncertain},
		{"replaced, then finished late", []chattransport.Observation{newer, result}, nil, hostlog.MessageUncertain},
		{"ended and refused", []chattransport.Observation{exit}, chattransport.Refuse(chattransport.ErrNotRunning), hostlog.MessageIntent},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newOutboxHost(t)
			h.prepare("m", false)
			r, err := h.Deliver(context.Background(), callDriver{h.driver, func(ctx context.Context) error {
				for _, seen := range c.events {
					if err := h.Observe(ctx, seen); err != nil {
						t.Error(err)
					}
				}
				return c.sent
			}}, 1, "m")
			if r.State != c.want || !errors.Is(err, c.sent) {
				t.Errorf("%s %v, want %s", r.State, err, c.want)
			}
			h.want("m", c.want)
		})
	}
}

// The client leaves while its message is on the way. The outcome is still saved.
func TestOutboxSavesTheOutcomeForALostClient(t *testing.T) {
	h := newOutboxHost(t)
	for id, c := range map[string]struct {
		sent error
		want hostlog.MessageState
	}{
		"arrived":  {nil, hostlog.MessageAcknowledged},
		"unknown":  {context.Canceled, hostlog.MessageUncertain},
		"declined": {chattransport.Refuse(context.Canceled), hostlog.MessageIntent},
	} {
		h.open(id)
		h.prepare(id, false)
		ctx, leave := context.WithCancel(context.Background())
		r, _ := h.Deliver(ctx, callDriver{h.driver, func(context.Context) error { leave(); return c.sent }}, 1, id)
		if r.State != c.want {
			t.Errorf("%s: %s, want %s", id, r.State, c.want)
		}
		h.want(id, c.want)
	}
	// A provider that never answers is no answer.
	h.open("silent")
	h.prepare("silent", false)
	h.provider.Fail(sessiontest.StepSend, sessiontest.Silent)
	ctx := newSendDeadline(context.Background())
	if r, err := h.Deliver(ctx, ctx.driver(h.driver), 1, "silent"); r.State != hostlog.MessageUncertain || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("silent: %s %v", r.State, err)
	}
}

// The outcome cannot be saved. The message is never called sent, is not sent
// again, and is settled with the end of its process.
func TestOutboxWithAnUnsavedOutcome(t *testing.T) {
	for _, ended := range []bool{false, true} {
		t.Run(fmt.Sprintf("ended=%v", ended), func(t *testing.T) {
			h := newOutboxHost(t)
			h.prepare("m", false)
			working := h.journal
			broken := openOutboxJournal(t, filepath.Join(t.TempDir(), hostlog.FileName), 0)
			_ = broken.Close()
			r, err := h.Deliver(context.Background(), callDriver{h.driver, func(ctx context.Context) error {
				if ended {
					if err := h.Ended(ctx, 1); err != nil {
						t.Error(err)
					}
				}
				h.SessionOutbox.journal = broken
				return nil
			}}, 1, "m")
			if err == nil || r.State == hostlog.MessageAcknowledged {
				t.Fatalf("%s %v", r.State, err)
			}
			h.SessionOutbox.journal = working
			h.want("m", hostlog.MessageSending)
			if r, err := h.deliver("m"); err != nil || r.State != hostlog.MessageSending || len(h.provider.Received()) != 0 {
				t.Errorf("again: %s %v, sent %v", r.State, err, h.received())
			}
			if err := h.Ended(context.Background(), 1); err != nil {
				t.Fatal(err)
			}
			h.want("m", hostlog.MessageUncertain)
		})
	}
}

func TestOutboxKeepsConversationsApart(t *testing.T) {
	ctx := context.Background()
	h := newOutboxHost(t)
	h.prepare("m", false)
	h.open("other")
	if _, err := h.deliver("m"); !errors.Is(err, hostlog.ErrNoMessage) {
		t.Errorf("deliver: %v", err)
	}
	if _, err := h.Withdraw(ctx, "m"); !errors.Is(err, hostlog.ErrNoMessage) {
		t.Errorf("withdraw: %v", err)
	}
	if _, err := h.SendAgain(ctx, "m", "again"); !errors.Is(err, hostlog.ErrNoMessage) {
		t.Errorf("send again: %v", err)
	}
	if err := h.Observe(ctx, chattransport.Observation{Generation: 1, Turn: "m", Event: &chattransport.Event{Kind: chattransport.EventResult}}); err != nil {
		t.Error(err)
	}
	if open, err := h.Open(ctx); err != nil || len(open) != 0 {
		t.Errorf("open: %v %v", open, err)
	}
	h.want("m", hostlog.MessageIntent)
}

// The provider gets the exact text; the journal's records and errors never do.
func TestOutboxMasksWhatItRecords(t *testing.T) {
	ctx := context.Background()
	h := newOutboxHost(t)
	token := "ghp_" + strings.Repeat("aB3dE6", 6)
	text := "use " + token + " and known-secret-value please"
	if _, err := h.Prepare(ctx, OutboxMessage{ID: "m", Text: text}); err != nil {
		t.Fatal(err)
	}
	_, err := h.Deliver(ctx, callDriver{h.driver, func(ctx context.Context) error {
		_ = h.driver.Send(ctx, chattransport.Turn{ID: "m", Text: text}, chattransport.Delivery{})
		return errors.New("write failed after " + token + " known-secret-value")
	}}, 1, "m")
	if err == nil || strings.Contains(err.Error(), token) || strings.Contains(err.Error(), "known-secret-value") {
		t.Errorf("the error: %v", err)
	}
	again, err := h.SendAgain(ctx, "m", "again")
	if err != nil || string(again.Text) != text {
		t.Fatalf("the text to send again changed: %v", err)
	}
	page, err := h.journal.Read(ctx, hostlog.Cursor{Session: "s"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	var first, last outboxRecord
	for _, r := range page.Records {
		if payload := string(r.Payload); strings.Contains(payload, token) || strings.Contains(payload, "known-secret-value") {
			t.Errorf("a %s record has the secret", r.Kind)
		}
	}
	if err := errors.Join(json.Unmarshal(page.Records[0].Payload, &first), json.Unmarshal(page.Records[len(page.Records)-1].Payload, &last)); err != nil {
		t.Fatal(err)
	}
	if first.From != "owner" || !strings.HasPrefix(first.Text, "use ") || !strings.HasSuffix(first.Text, " please") || last.Repeats != "m" {
		t.Errorf("records %+v %+v", first, last)
	}
}

type hostStop struct{ step string }

// outboxRound is one conversation of the crash test with everything a client
// was told about it.
type outboxRound struct {
	t        *testing.T
	path     string
	session  string
	provider *sessiontest.Provider
	next     uint64            // generation of the next process
	texts    map[string]string // by message ID
	notices  map[string]bool
	order    []string // what the clients keep asking to send
	origin   map[string]string
	told     map[string]hostlog.MessageState
	stopAt   string
	stopIn   int // stops at this occurrence of stopAt
	stopped  bool
	fault    *outboxFault
	faultIn  int // the send during which it happens
	seen     map[string]int
}

type outboxFault struct {
	step sessiontest.Step
	kind sessiontest.Fault
	name string
}

// tell notes what a client was told.
func (r *outboxRound) tell(receipt hostlog.Receipt) { r.told[receipt.ID] = receipt.State }

func (r *outboxRound) count(id string) (n int) {
	for _, turn := range r.provider.Received() {
		if turn.ID == id {
			n++
			if turn.Text != r.texts[id] {
				r.t.Fatalf("%s arrived with another text", id)
			}
		}
	}
	return n
}

// check compares every receipt with what the provider really got.
func (r *outboxRound) check(journal *hostlog.Store, underWay bool) {
	r.t.Helper()
	// An owner's message with a known end is not taken back by a crash.
	progress := map[hostlog.MessageState]int{hostlog.MessageIntent: 1, hostlog.MessageSending: 2, hostlog.MessageAcknowledged: 3}
	rank := func(s hostlog.MessageState) int {
		if n := progress[s]; n > 0 {
			return n
		}
		return 4
	}
	for id := range r.texts {
		receipt, err := journal.Receipt(context.Background(), id)
		if errors.Is(err, hostlog.ErrNoMessage) {
			if state, told := r.told[id]; told || r.count(id) != 0 {
				r.t.Fatalf("the receipt of %s is lost; it was %q and arrived %d times", id, state, r.count(id))
			}
			continue
		}
		if err != nil {
			r.t.Fatal(err)
		}
		if rank(receipt.State) < rank(r.told[id]) && r.told[id] != "" {
			r.t.Fatalf("%s went back from %s to %s", id, r.told[id], receipt.State)
		}
		n := r.count(id)
		ok := n <= 1
		switch receipt.State {
		case hostlog.MessageIntent, hostlog.MessageRefused, hostlog.MessageWithdrawn:
			ok = n == 0
		case hostlog.MessageCompleted, hostlog.MessageArrived:
			ok = n == 1
		case hostlog.MessageAcknowledged:
			ok = n == 1 && underWay
		case hostlog.MessageSending:
			ok = ok && underWay
		}
		if !ok {
			r.t.Fatalf("%s is %s and arrived %d times (stop at %q)", id, receipt.State, n, r.stopAt)
		}
		r.seen[string(receipt.State)]++
	}
}

// live runs one host until everything is closed, the host is stopped, or the
// tries run out. It reports whether everything is closed.
func (r *outboxRound) live() (done bool) {
	ctx := context.Background()
	journal := openOutboxJournal(r.t, r.path, 0)
	var driver *sessiontest.Driver
	defer func() {
		// A stopped host takes its provider with it. What the outbox knew in
		// memory is gone; only the files stay.
		if driver != nil {
			_ = driver.Close()
		}
		if stop := recover(); stop != nil {
			if _, ok := stop.(hostStop); !ok {
				panic(stop)
			}
			r.stopped = true
			r.seen["stop "+r.stopAt]++
			r.check(journal, true)
		}
		_ = journal.Close()
	}()
	o, err := OpenSessionOutbox(ctx, journal, r.session, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	r.check(journal, false)
	o.step = func(name string) {
		if name == r.stopAt && !r.stopped {
			if r.stopIn--; r.stopIn == 0 {
				panic(hostStop{name})
			}
		}
	}
	generation := uint64(0)
	observe := func() {
		for driver != nil {
			select {
			case seen := <-driver.Events():
				if err := o.Observe(ctx, seen); err != nil {
					r.t.Fatal(err)
				}
				if seen.Event != nil && seen.Event.Kind == chattransport.EventExit {
					_ = driver.Close()
					driver = nil
				}
			default:
				return
			}
		}
	}
	for range 12 {
		if driver == nil {
			generation = r.next
			r.next++
			driver = r.provider.Driver(chattransport.DriverOptions{Generation: generation})
			if err := driver.Start(ctx, chattransport.Session{}); err != nil {
				r.t.Fatal(err)
			}
			observe()
		}
		// Clients ask again for everything they ever asked for.
		for _, id := range r.order {
			receipt, err := o.Prepare(ctx, OutboxMessage{ID: id, Text: r.texts[id], Notice: r.notices[id]})
			if err != nil {
				r.t.Fatal(err)
			}
			r.tell(receipt)
		}
		open, err := o.Open(ctx)
		if err != nil {
			r.t.Fatal(err)
		}
		if len(open) == 0 {
			r.check(journal, false)
			return true
		}
		message := open[0]
		if i := slices.IndexFunc(open, func(r hostlog.Receipt) bool { return r.State == hostlog.MessageUncertain }); i >= 0 {
			message = open[i]
			for _, waiting := range slices.Delete(open, i, i+1) {
				if _, err := o.Deliver(ctx, driver, generation, waiting.ID); !errors.Is(err, hostlog.ErrMessageHeld) {
					r.t.Fatalf("%s was not held: %v", waiting.ID, err)
				}
			}
			// The owner looks and tells the truth.
			if r.count(message.ID) > 0 {
				receipt, err := o.Arrived(ctx, message.ID)
				if err != nil {
					r.t.Fatal(err)
				}
				r.tell(receipt)
				continue
			}
			again := message.ID + "+"
			r.texts[again], r.notices[again], r.origin[again] = r.texts[message.ID], message.Notice, r.origin[message.ID]
			receipt, err := o.SendAgain(ctx, message.ID, again)
			if err != nil {
				r.t.Fatal(err)
			}
			r.tell(receipt)
			message = receipt
		}
		if r.faultIn--; r.fault != nil && r.faultIn == 0 {
			r.provider.Fail(r.fault.step, r.fault.kind)
			r.seen["fault "+r.fault.name]++
		}
		receipt, _ := o.Deliver(ctx, driver, generation, message.ID)
		r.tell(receipt)
		r.check(journal, true)
		if driver != nil {
			driver.Say("working")
			driver.Finish()
		}
		observe()
	}
	return false
}

// The provider or the host stops at each step between saving a message and its
// result, 1,000 times. Clients repeat every request after every restart. No
// message may arrive twice, and no message a client was told about may lose its
// receipt. With an owner who answers truthfully every message of the owner that
// was not refused arrives exactly once.
func TestOutboxLosesAndDoublesNothing(t *testing.T) {
	const runs, parts = 1000, 8
	seen := make([]map[string]int, parts)
	t.Run("runs", func(t *testing.T) {
		for part := range parts {
			seen[part] = map[string]int{}
			t.Run(fmt.Sprint(part), func(t *testing.T) {
				t.Parallel()
				path := filepath.Join(t.TempDir(), hostlog.FileName)
				random := rand.New(rand.NewPCG(1, uint64(part)))
				for run := part; run < runs; run += parts {
					outboxCrashRun(t, path, run/parts+part*7, random, seen[part])
				}
			})
		}
	})
	total := map[string]int{}
	for _, part := range seen {
		for what, n := range part {
			total[what] += n
		}
	}
	t.Logf("%d runs: %v", total["runs"], total)
	if total["runs"] != runs && !t.Failed() {
		t.Errorf("%d runs", total["runs"])
	}
	for _, state := range []hostlog.MessageState{
		hostlog.MessageIntent, hostlog.MessageSending, hostlog.MessageAcknowledged, hostlog.MessageCompleted, hostlog.MessageUncertain,
		hostlog.MessageRefused, hostlog.MessageInterrupted, hostlog.MessageArrived, hostlog.MessageResent,
	} {
		if total[string(state)] == 0 {
			t.Errorf("no run reached %s", state)
		}
	}
	for _, stop := range outboxStops[1:] {
		if total["stop "+stop] == 0 {
			t.Errorf("no host stopped at %q", stop)
		}
	}
	for _, fault := range outboxFaults[1:] {
		if total["fault "+fault.name] == 0 {
			t.Errorf("the fault %q never happened", fault.name)
		}
	}
}

var (
	outboxStops  = []string{"", "prepared", "claimed", "sent", "settled", "completed", "repeated"}
	outboxFaults = []*outboxFault{
		nil,
		{sessiontest.StepSend, sessiontest.Crash, "crash before it arrives"},
		{sessiontest.StepSend, sessiontest.Refuse, "refusal"},
		{sessiontest.StepReceived, sessiontest.Crash, "crash after it arrived"},
		{sessiontest.StepReceived, sessiontest.Refuse, "provider error"},
		{sessiontest.StepOutput, sessiontest.Crash, "crash during the answer"},
		{sessiontest.StepResult, sessiontest.Crash, "crash before the result"},
	}
)

// outboxCrashRun is one run: three messages, one place where the host stops and
// one thing that goes wrong with the provider.
func outboxCrashRun(t *testing.T, path string, run int, random *rand.Rand, seen map[string]int) {
	r := &outboxRound{
		t: t, path: path, session: fmt.Sprintf("s%d", run), next: 1,
		provider: sessiontest.NewProvider(chattransport.Capabilities{}),
		texts:    map[string]string{}, notices: map[string]bool{}, origin: map[string]string{},
		told: map[string]hostlog.MessageState{}, seen: seen,
		stopAt: outboxStops[run%len(outboxStops)], stopIn: 1 + random.IntN(3),
		fault: outboxFaults[run/len(outboxStops)%len(outboxFaults)], faultIn: 1 + random.IntN(3),
	}
	if r.stopAt == "repeated" {
		r.stopIn = 1
	}
	for i := range 3 {
		id := fmt.Sprintf("%s-m%d", r.session, i)
		r.order = append(r.order, id)
		r.texts[id], r.notices[id], r.origin[id] = "text of "+id, random.IntN(3) == 0, id
	}
	lives := 0
	for !r.live() {
		if lives++; lives > 4 {
			t.Fatalf("run %d does not come to an end", run)
		}
	}
	arrived := map[string]int{}
	for _, turn := range r.provider.Received() {
		arrived[r.origin[turn.ID]]++
	}
	journal := openOutboxJournal(t, path, 0)
	defer journal.Close()
	for _, id := range r.order {
		receipt, err := journal.Receipt(context.Background(), id)
		for err == nil && receipt.RepeatedBy != "" {
			receipt, err = journal.Receipt(context.Background(), receipt.RepeatedBy)
		}
		if err != nil {
			t.Fatalf("run %d: %s: %v", run, id, err)
		}
		want := 1
		if receipt.State == hostlog.MessageRefused {
			want = 0
		}
		if n := arrived[id]; n != want && !(r.notices[id] && n == 0 && receipt.State == hostlog.MessageInterrupted) {
			t.Fatalf("run %d: %s ended as %s and arrived %d times", run, id, receipt.State, n)
		}
	}
	seen["runs"]++
}
