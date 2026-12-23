package sessiontest

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

const (
	// patience is how long the suite waits for something that has to happen.
	patience = 10 * time.Second
	// quiet is how long it watches for something that must not happen.
	quiet = 50 * time.Millisecond
)

// Control plays the provider's side of the session under test.
type Control interface {
	// CrashAt ends the process the next time it reaches the step.
	CrashAt(Step)
	// Say writes one piece of assistant text.
	Say(text string)
	// Ask makes a tool call that needs permission. The channel gives the
	// answer the provider gets.
	Ask(call string) <-chan chattransport.Decision
	// Finish ends the running turn with a result.
	Finish()
	// Late makes the present process say text and finish its turn only while
	// the next Resume replaces it.
	Late(text string)
	// Launches lists every started process by the session it was asked to
	// continue; a fresh session is "".
	Launches() []string
	// Received lists the text of every message the provider got.
	Received() []string
}

// FactsControl is a Control whose provider can report facts. Run needs it, and
// the two below.
type FactsControl interface {
	// Report makes the present process say these facts and no others.
	Report(chattransport.Facts)
	// LateFacts makes the present process say these facts only while the next
	// Resume replaces it.
	LateFacts(chattransport.Facts)
}

// UsageControl is a Control whose provider can say what a turn used.
type UsageControl interface {
	// FinishUsing ends the running turn with a result. The provider counts in
	// its own way; the values are those of this turn alone.
	FinishUsing(outputTokens, modelMs int64)
}

// WithdrawControl is a Control whose provider can take back a request.
type WithdrawControl interface {
	// TakeBack takes back every permission request that waits.
	TakeBack()
}

// Subject is one unstarted driver with its scripted provider.
type Subject struct {
	Driver  chattransport.SessionDriver
	Session chattransport.Session // passed to Start
	Control Control
}

// Factory makes a new Subject whose first process has the given generation.
type Factory func(t *testing.T, generation uint64) Subject

// Run checks the rules every session driver has to keep.
func Run(t *testing.T, factory Factory) {
	for _, c := range []struct {
		name string
		test func(*testing.T, Factory)
	}{
		{"starts once", startsOnce},
		{"resumes once per generation", resumesOnce},
		{"runs one turn at a time", oneTurn},
		{"refuses what cannot be sent", refusesBadTurns},
		{"refuses unsupported actions", refusesUnsupported},
		{"shows output before the permission request", permissionOrder},
		{"answers only a waiting request", answersOnce},
		{"a request dies with its process", staleRequest},
		{"ignores late events of an old generation", lateEvents},
		{"silence is not a result", silence},
		{"crashes", crashes},
		{"closes twice", closesTwice},
		{"unknown is not zero", unknownIsNotZero},
		{"a refused choice changes nothing", refusedChoice},
	} {
		t.Run(c.name, func(t *testing.T) { c.test(t, factory) })
	}
	// These rules need a Control that can play them. One that cannot would leave
	// the rule unchecked without a word, so it fails.
	control := subject(t, factory, 1).Control
	_, facts := control.(FactsControl)
	_, figures := control.(UsageControl)
	_, withdraws := control.(WithdrawControl)
	for _, c := range []struct {
		name  string
		plays bool
		test  func(*testing.T, Factory)
	}{
		{"known facts stay apart from unknown ones", facts, knownFacts},
		{"facts of an old process are not applied", facts, staleFacts},
		{"counts each turn alone", figures, usagePerTurn},
		{"a request can be taken back", withdraws, takenBack},
	} {
		if !c.plays {
			t.Errorf("not checked, the control does not play it: %s", c.name)
			continue
		}
		t.Run(c.name, func(t *testing.T) { c.test(t, factory) })
	}
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	t.Cleanup(cancel)
	return ctx
}

func subject(t *testing.T, factory Factory, generation uint64) Subject {
	t.Helper()
	s := factory(t, generation)
	t.Cleanup(func() { _ = s.Driver.Close() })
	return s
}

func started(t *testing.T, factory Factory) Subject {
	t.Helper()
	s := subject(t, factory, 1)
	if err := s.Driver.Start(background(t), s.Session); err != nil {
		t.Fatalf("start: %v", err)
	}
	return s
}

func send(t *testing.T, s Subject, id, text string) {
	t.Helper()
	if err := s.Driver.Send(background(t), chattransport.Turn{ID: id, Text: text, Owner: true}, chattransport.Delivery{}); err != nil {
		t.Fatalf("send %s: %v", id, err)
	}
}

func wantRefused(t *testing.T, what string, err, reason error) {
	t.Helper()
	if !errors.Is(err, chattransport.ErrRefused) {
		t.Fatalf("%s: want a refusal, got %v", what, err)
	}
	if reason != nil && !errors.Is(err, reason) {
		t.Fatalf("%s: want %q, got %v", what, reason, err)
	}
}

// until reads the stream up to and including the first match.
func until(t *testing.T, s Subject, what string, match func(chattransport.Observation) bool) []chattransport.Observation {
	t.Helper()
	var seen []chattransport.Observation
	deadline := time.After(patience)
	for {
		select {
		case o, ok := <-s.Driver.Events():
			if !ok {
				t.Fatalf("the stream closed before %s; saw %s", what, describe(seen))
			}
			if (o.Event == nil) == (o.Ask == nil) {
				t.Fatalf("an observation needs exactly one of event and request: %+v", o)
			}
			if (o.Facts != nil) != kind(chattransport.EventFacts)(o) || (o.Withdrawn != "") != kind(chattransport.EventAskWithdrawn)(o) ||
				o.Usage != nil && !kind(chattransport.EventResult)(o) {
				t.Fatalf("an observation carries what its event does not name: %+v %+v", o, o.Event)
			}
			if o.At.After(time.Now()) {
				t.Fatalf("an observation from the future: %v", o.At)
			}
			seen = append(seen, o)
			if match(o) {
				return seen
			}
		case <-deadline:
			t.Fatalf("no %s; saw %s", what, describe(seen))
		}
	}
}

func describe(seen []chattransport.Observation) []string {
	var out []string
	for _, o := range seen {
		if o.Ask != nil {
			out = append(out, "ask")
		} else {
			out = append(out, string(o.Event.Kind)+":"+o.Event.Text)
		}
	}
	return out
}

func kind(k chattransport.EventKind) func(chattransport.Observation) bool {
	return func(o chattransport.Observation) bool { return o.Event != nil && o.Event.Kind == k }
}

func isAsk(o chattransport.Observation) bool { return o.Ask != nil }

func text(want string) func(chattransport.Observation) bool {
	return func(o chattransport.Observation) bool {
		return o.Event != nil && o.Event.Kind == chattransport.EventText && o.Event.Text == want
	}
}

func last(seen []chattransport.Observation) chattransport.Observation { return seen[len(seen)-1] }

func wantLaunches(t *testing.T, s Subject, want ...string) {
	t.Helper()
	if got := s.Control.Launches(); !slices.Equal(got, want) {
		t.Fatalf("started processes %q, want %q", got, want)
	}
}

func notAnswered(t *testing.T, answer <-chan chattransport.Decision) {
	t.Helper()
	select {
	case d := <-answer:
		t.Fatalf("the provider got an answer nobody gave: %+v", d)
	case <-time.After(quiet):
	}
}

// notAllowed accepts a "no" or silence. The process is gone in both cases.
func notAllowed(t *testing.T, answer <-chan chattransport.Decision) {
	t.Helper()
	select {
	case d := <-answer:
		if d.Allow {
			t.Fatal("the request was allowed although nobody allowed it")
		}
	case <-time.After(quiet):
	}
}

func startsOnce(t *testing.T, factory Factory) {
	s := subject(t, factory, 7)
	s.Session.SessionID = "saved-session"
	const callers = 8
	errs := make(chan error, callers)
	ctx := background(t)
	for range callers {
		go func() { errs <- s.Driver.Start(ctx, s.Session) }()
	}
	won := 0
	for range callers {
		if err := <-errs; err == nil {
			won++
		} else {
			wantRefused(t, "second start", err, chattransport.ErrAlreadyStarted)
		}
	}
	if won != 1 {
		t.Fatalf("%d of %d concurrent starts succeeded", won, callers)
	}
	wantRefused(t, "later start", s.Driver.Start(ctx, s.Session), chattransport.ErrAlreadyStarted)
	wantLaunches(t, s, "saved-session")
	send(t, s, "turn-1", "hello")
	s.Control.Say("hi")
	if o := last(until(t, s, "text", text("hi"))); o.Generation != 7 {
		t.Fatalf("generation %d, want the given 7", o.Generation)
	}
}

func resumesOnce(t *testing.T, factory Factory) {
	s := subject(t, factory, 1)
	if !s.Driver.Capabilities().Resume {
		t.Skip("the driver does not resume")
	}
	ctx := background(t)
	wantRefused(t, "resume before start", s.Driver.Resume(ctx, chattransport.SessionRef{ID: "x"}), chattransport.ErrNotRunning)
	if err := s.Driver.Start(ctx, s.Session); err != nil {
		t.Fatal(err)
	}
	wantRefused(t, "resume of nothing", s.Driver.Resume(ctx, chattransport.SessionRef{}), nil)
	wantLaunches(t, s, "")
	if err := s.Driver.Resume(ctx, chattransport.SessionRef{ID: "session-b"}); err != nil {
		t.Fatal(err)
	}
	wantLaunches(t, s, "", "session-b")
	exits := 0
	send(t, s, "turn-1", "hello")
	s.Control.Finish()
	seen := until(t, s, "result", kind(chattransport.EventResult))
	for _, o := range seen {
		if kind(chattransport.EventExit)(o) {
			exits++
			if o.Generation != 1 {
				t.Fatalf("exit of generation %d, want 1", o.Generation)
			}
		}
	}
	if o := last(seen); o.Generation != 2 || o.Turn != "turn-1" || o.Event.IsError {
		t.Fatalf("result %+v %+v", o, o.Event)
	}
	if exits > 1 {
		t.Fatalf("the replaced process ended %d times", exits)
	}
}

func oneTurn(t *testing.T, factory Factory) {
	s := started(t, factory)
	send(t, s, "turn-1", "first")
	wantRefused(t, "second turn", s.Driver.Send(background(t), chattransport.Turn{ID: "turn-2", Text: "second"}, chattransport.Delivery{}), chattransport.ErrTurnBusy)
	s.Control.Say("one")
	s.Control.Say("two")
	s.Control.Finish()
	seen := until(t, s, "result", kind(chattransport.EventResult))
	var said []string
	for _, o := range seen {
		if o.Generation != 1 {
			t.Fatalf("generation %d, want 1", o.Generation)
		}
		if kind(chattransport.EventText)(o) {
			said = append(said, o.Event.Text)
			if o.Turn != "turn-1" {
				t.Fatalf("text belongs to turn %q", o.Turn)
			}
		}
	}
	if !slices.Equal(said, []string{"one", "two"}) {
		t.Fatalf("text %q", said)
	}
	if o := last(seen); o.Turn != "turn-1" || o.Event.IsError {
		t.Fatalf("result %+v %+v", o, o.Event)
	}
	// The refused message never left; after the result the next one can.
	send(t, s, "turn-3", "third")
	s.Control.Finish()
	until(t, s, "second result", kind(chattransport.EventResult))
	if got := s.Control.Received(); !slices.Equal(got, []string{"first", "third"}) {
		t.Fatalf("the provider received %q", got)
	}
	wantLaunches(t, s, "")
}

func refusesBadTurns(t *testing.T, factory Factory) {
	s := subject(t, factory, 1)
	ctx := background(t)
	ok := chattransport.Turn{ID: "turn-1", Text: "hello"}
	wantRefused(t, "send before start", s.Driver.Send(ctx, ok, chattransport.Delivery{}), chattransport.ErrNotRunning)
	if err := s.Driver.Start(ctx, s.Session); err != nil {
		t.Fatal(err)
	}
	wantRefused(t, "no text", s.Driver.Send(ctx, chattransport.Turn{ID: "turn-1", Text: " \n"}, chattransport.Delivery{}), nil)
	wantRefused(t, "no ID", s.Driver.Send(ctx, chattransport.Turn{Text: "hello"}, chattransport.Delivery{}), nil)
	wantRefused(t, "addition to no turn", s.Driver.Send(ctx, ok, chattransport.Delivery{Steer: "turn-0"}), nil)
	over, cancel := context.WithCancel(ctx)
	cancel()
	wantRefused(t, "cancelled", s.Driver.Send(over, ok, chattransport.Delivery{}), context.Canceled)
	if got := s.Control.Received(); len(got) != 0 {
		t.Fatalf("a refused message reached the provider: %q", got)
	}
	send(t, s, "turn-1", "hello") // and none of it left the driver busy
}

func refusesUnsupported(t *testing.T, factory Factory) {
	s := started(t, factory)
	caps := s.Driver.Capabilities()
	ctx := background(t)
	send(t, s, "turn-1", "hello")
	ref := chattransport.SessionRef{ID: "session-b"}
	for _, c := range []struct {
		name      string
		supported bool
		call      func() error
	}{
		{"limits", caps.Limits, func() error { _, err := s.Driver.Limits(ctx); return err }},
		{"fork", caps.Fork, func() error { _, err := s.Driver.Fork(ctx, ref); return err }},
		{"steer", caps.Steer, func() error {
			return s.Driver.Send(ctx, chattransport.Turn{ID: "turn-2", Text: "also"}, chattransport.Delivery{Steer: "turn-1"})
		}},
		{"decide", caps.Permissions, func() error {
			return s.Driver.Decide(ctx, chattransport.PermissionAsk{ID: "unknown"}, chattransport.Decision{Allow: true})
		}},
		{"interrupt", caps.Interrupt, func() error { return s.Driver.Interrupt(ctx, "turn-1") }},
		{"resume", caps.Resume, func() error { return s.Driver.Resume(ctx, ref) }},
	} {
		err := c.call()
		if !c.supported {
			wantRefused(t, c.name, err, chattransport.ErrUnsupported)
		} else if errors.Is(err, chattransport.ErrUnsupported) {
			t.Fatalf("%s is declared but refused: %v", c.name, err)
		}
	}
	if !caps.Steer && len(s.Control.Received()) != 1 {
		t.Fatalf("a refused addition reached the provider: %q", s.Control.Received())
	}
}

func asking(t *testing.T, factory Factory) Subject {
	t.Helper()
	s := started(t, factory)
	if !s.Driver.Capabilities().Permissions {
		t.Skip("the driver has no permission requests")
	}
	send(t, s, "turn-1", "run the checks")
	return s
}

func permissionOrder(t *testing.T, factory Factory) {
	s := asking(t, factory)
	s.Control.Say("I will run the checks.")
	s.Control.Ask("call-1")
	seen := until(t, s, "permission request", isAsk)
	said := slices.IndexFunc(seen, text("I will run the checks."))
	used := slices.IndexFunc(seen, func(o chattransport.Observation) bool {
		return kind(chattransport.EventToolUse)(o) && o.Call == "call-1"
	})
	if said < 0 || used < said || used == len(seen)-1 {
		t.Fatalf("want text, tool call, request; got %s", describe(seen))
	}
	if o := last(seen); o.Generation != 1 || o.Turn != "turn-1" || o.Call != "call-1" || o.Ask.ID == "" {
		t.Fatalf("request %+v %+v", o, o.Ask)
	}
}

func answersOnce(t *testing.T, factory Factory) {
	s := asking(t, factory)
	ctx := background(t)
	for _, allow := range []bool{true, false} {
		answer := s.Control.Ask("call-1") // the same call twice is two requests
		ask := *last(until(t, s, "permission request", isAsk)).Ask
		wantRefused(t, "unknown request", s.Driver.Decide(ctx, chattransport.PermissionAsk{ID: "unknown"}, chattransport.Decision{Allow: true}), chattransport.ErrNotPending)
		notAnswered(t, answer)
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for range cap(errs) {
			wg.Go(func() { errs <- s.Driver.Decide(ctx, ask, chattransport.Decision{Allow: allow, Message: "because"}) })
		}
		wg.Wait()
		first, second := <-errs, <-errs
		if first != nil {
			first, second = second, first
		}
		if first != nil {
			t.Fatalf("no answer was accepted: %v, %v", first, second)
		}
		wantRefused(t, "second answer", second, chattransport.ErrNotPending)
		select {
		case d := <-answer:
			if d.Allow != allow {
				t.Fatalf("the provider got %+v, want allow=%v", d, allow)
			}
		case <-time.After(patience):
			t.Fatal("the answer never reached the provider")
		}
	}
}

func staleRequest(t *testing.T, factory Factory) {
	s := asking(t, factory)
	if !s.Driver.Capabilities().Resume {
		t.Skip("the driver does not resume")
	}
	ctx := background(t)
	old := s.Control.Ask("call-1")
	stale := *last(until(t, s, "permission request", isAsk)).Ask
	if err := s.Driver.Resume(ctx, chattransport.SessionRef{ID: "session-b"}); err != nil {
		t.Fatal(err)
	}
	send(t, s, "turn-2", "again")
	fresh := s.Control.Ask("call-1") // the provider reuses its call ID
	now := last(until(t, s, "new permission request", isAsk))
	if now.Generation != 2 || now.Ask.ID == stale.ID {
		t.Fatalf("the new request cannot be told from the old one: %+v %+v", now, now.Ask)
	}
	wantRefused(t, "answer to the old request", s.Driver.Decide(ctx, stale, chattransport.Decision{Allow: true}), chattransport.ErrNotPending)
	notAllowed(t, old)
	notAnswered(t, fresh)
}

func lateEvents(t *testing.T, factory Factory) {
	s := started(t, factory)
	if !s.Driver.Capabilities().Resume {
		t.Skip("the driver does not resume")
	}
	send(t, s, "turn-1", "first")
	s.Control.Late("from the old process")
	if err := s.Driver.Resume(background(t), chattransport.SessionRef{ID: "session-b"}); err != nil {
		t.Fatal(err)
	}
	send(t, s, "turn-2", "second")
	seen := until(t, s, "end of the old process", kind(chattransport.EventExit))
	if !slices.ContainsFunc(seen, text("from the old process")) || !slices.ContainsFunc(seen, kind(chattransport.EventResult)) {
		t.Fatalf("the late events are missing: %s", describe(seen))
	}
	for _, o := range seen {
		old := text("from the old process")(o) || kind(chattransport.EventResult)(o) || kind(chattransport.EventExit)(o)
		if old && (o.Generation != 1 || o.Turn == "turn-2") {
			t.Fatalf("a late event counts for generation %d, turn %q", o.Generation, o.Turn)
		}
	}
	// The old result and exit did not end the new turn or its process.
	wantRefused(t, "send during turn-2", s.Driver.Send(background(t), chattransport.Turn{ID: "turn-3", Text: "third"}, chattransport.Delivery{}), chattransport.ErrTurnBusy)
	s.Control.Finish()
	if o := last(until(t, s, "result", kind(chattransport.EventResult))); o.Generation != 2 || o.Turn != "turn-2" {
		t.Fatalf("result %+v", o)
	}
}

func silence(t *testing.T, factory Factory) {
	s := started(t, factory)
	send(t, s, "turn-1", "hello")
	deadline := time.After(quiet)
	for waiting := true; waiting; {
		select {
		case o, ok := <-s.Driver.Events():
			if !ok || kind(chattransport.EventResult)(o) || kind(chattransport.EventExit)(o) {
				t.Fatalf("a silent provider was given an outcome: %+v %+v", o, o.Event)
			}
		case <-deadline:
			waiting = false
		}
	}
	wantRefused(t, "send while silent", s.Driver.Send(background(t), chattransport.Turn{ID: "turn-2", Text: "well?"}, chattransport.Delivery{}), chattransport.ErrTurnBusy)
}

func crashes(t *testing.T, factory Factory) {
	for _, step := range []Step{StepStart, StepSend, StepReceived, StepOutput, StepAsk, StepDecide, StepResult, StepResume} {
		t.Run(string(step), func(t *testing.T) { crash(t, factory, step) })
	}
}

func crash(t *testing.T, factory Factory, step Step) {
	s := subject(t, factory, 1)
	ctx := background(t)
	caps := s.Driver.Capabilities()
	if (step == StepAsk || step == StepDecide) && !caps.Permissions || step == StepResume && !caps.Resume {
		t.Skip("the driver never reaches this step")
	}
	turn := chattransport.Turn{ID: "turn-1", Text: "hello"}
	generation, arrived := uint64(1), true

	s.Control.CrashAt(step)
	err := s.Driver.Start(ctx, s.Session)
	launched := err == nil
	if step == StepStart {
		turn, arrived = chattransport.Turn{}, false
	} else if err != nil {
		t.Fatal(err)
	}
	var answer <-chan chattransport.Decision
	switch step {
	case StepStart:
	case StepSend, StepReceived:
		arrived = step == StepReceived
		// Whatever Send returns, it must not promise that nothing was sent.
		if err := s.Driver.Send(ctx, turn, chattransport.Delivery{}); errors.Is(err, chattransport.ErrRefused) {
			t.Fatalf("an uncertain delivery was called a refusal: %v", err)
		} else if err == nil && !arrived {
			t.Fatal("a message that never arrived was called sent")
		}
	default:
		send(t, s, turn.ID, turn.Text)
		switch step {
		case StepOutput:
			s.Control.Say("never said")
		case StepAsk:
			answer = s.Control.Ask("call-1")
		case StepDecide:
			answer = s.Control.Ask("call-1")
			ask := *last(until(t, s, "permission request", isAsk)).Ask
			_ = s.Driver.Decide(ctx, ask, chattransport.Decision{Allow: true})
			answer = nil // the owner did allow it
		case StepResult:
			s.Control.Finish()
		case StepResume:
			s.Control.Finish()
			until(t, s, "result", kind(chattransport.EventResult))
			turn = chattransport.Turn{}
			launched = s.Driver.Resume(ctx, chattransport.SessionRef{ID: "session-b"}) == nil
			generation = 2
		}
	}
	if launched {
		seen := until(t, s, "exit", func(o chattransport.Observation) bool {
			return kind(chattransport.EventExit)(o) && o.Generation == generation
		})
		if slices.ContainsFunc(seen, kind(chattransport.EventResult)) {
			t.Fatalf("a crashed turn got a result: %s", describe(seen))
		}
		if o := last(seen); o.Turn != chattransport.TurnID(turn.ID) || turn.ID != "" && !o.Event.IsError {
			t.Fatalf("exit %+v %+v, want turn %q", o, o.Event, turn.ID)
		}
	}
	if answer != nil {
		notAllowed(t, answer)
	}
	next := chattransport.Turn{ID: "turn-9", Text: "after the crash"}
	wantRefused(t, "send after the crash", s.Driver.Send(ctx, next, chattransport.Delivery{}), chattransport.ErrNotRunning)
	want := []string{}
	if arrived {
		want = append(want, "hello")
	}
	if got := s.Control.Received(); !slices.Equal(got, want) {
		t.Fatalf("the provider received %q, want %q", got, want)
	}
	// Nothing was restarted or repeated behind the host's back, and one
	// explicit launch brings the session back.
	before := len(s.Control.Launches())
	if launched || step == StepResume {
		if !caps.Resume {
			return
		}
		err = s.Driver.Resume(ctx, chattransport.SessionRef{ID: "session-c"})
	} else {
		err = s.Driver.Start(ctx, s.Session)
	}
	if err != nil {
		t.Fatalf("starting again: %v", err)
	}
	if got := s.Control.Launches(); len(got) != before+1 {
		t.Fatalf("one launch started %d processes: %q", len(got)-before, got)
	}
	send(t, s, next.ID, next.Text)
	s.Control.Finish()
	if o := last(until(t, s, "result", kind(chattransport.EventResult))); o.Turn != "turn-9" || o.Event.IsError {
		t.Fatalf("result %+v %+v", o, o.Event)
	}
	if got := s.Control.Received(); !slices.Equal(got, append(want, next.Text)) {
		t.Fatalf("the provider received %q", got)
	}
}

func closesTwice(t *testing.T, factory Factory) {
	t.Run("before start", func(t *testing.T) {
		s := subject(t, factory, 1)
		closeAll(t, s)
		wantRefused(t, "start", s.Driver.Start(background(t), s.Session), chattransport.ErrDriverClosed)
		wantLaunches(t, s)
	})
	t.Run("during a turn", func(t *testing.T) {
		s := started(t, factory)
		send(t, s, "turn-1", "hello")
		var answer <-chan chattransport.Decision
		var ask chattransport.PermissionAsk
		caps := s.Driver.Capabilities()
		if caps.Permissions {
			answer = s.Control.Ask("call-1")
			ask = *last(until(t, s, "permission request", isAsk)).Ask
		}
		closeAll(t, s)
		deadline := time.After(patience)
		for open := true; open; {
			select {
			case o, ok := <-s.Driver.Events():
				open = ok
				if ok && kind(chattransport.EventResult)(o) {
					t.Fatal("closing gave the turn a result")
				}
			case <-deadline:
				t.Fatal("the stream did not close")
			}
		}
		ctx := background(t)
		wantRefused(t, "send", s.Driver.Send(ctx, chattransport.Turn{ID: "turn-2", Text: "more"}, chattransport.Delivery{}), chattransport.ErrDriverClosed)
		if caps.Resume {
			wantRefused(t, "resume", s.Driver.Resume(ctx, chattransport.SessionRef{ID: "x"}), chattransport.ErrDriverClosed)
		}
		if caps.Permissions {
			wantRefused(t, "decide", s.Driver.Decide(ctx, ask, chattransport.Decision{Allow: true}), nil)
			notAllowed(t, answer)
		}
		wantLaunches(t, s, "")
	})
}

// closeAll closes from several goroutines and then once more.
func closeAll(t *testing.T, s Subject) {
	t.Helper()
	errs := make(chan error, 4)
	for range cap(errs) {
		go func() { errs <- s.Driver.Close() }()
	}
	for range cap(errs) {
		select {
		case err := <-errs:
			if err != nil {
				t.Fatalf("close: %v", err)
			}
		case <-time.After(patience):
			t.Fatal("close does not return")
		}
	}
	if err := s.Driver.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
}

func number(n int64) *int64 { return &n }

// offered are facts with something to choose.
func offered() chattransport.Facts {
	return chattransport.Facts{
		Model: chattransport.ModelFacts{Current: "model-a", List: []chattransport.ModelOption{{ID: "model-a", Name: "A"}, {ID: "model-b", Name: "B"}}},
		Level: chattransport.LevelFacts{Current: "low", List: []string{"low", "high"}},
	}
}

func unknownIsNotZero(t *testing.T, factory Factory) {
	s := started(t, factory)
	send(t, s, "turn-1", "hello")
	s.Control.Finish()
	if o := last(until(t, s, "result", kind(chattransport.EventResult))); o.Usage != nil {
		t.Fatalf("a provider that gave no figures used %+v", o.Usage)
	}
}

func knownFacts(t *testing.T, factory Factory) {
	s := started(t, factory)
	control := s.Control.(FactsControl)
	control.Report(offered())
	f := last(until(t, s, "facts", kind(chattransport.EventFacts))).Facts
	if f.Model.Current != "model-a" || len(f.Model.List) != 2 {
		t.Fatalf("models %+v", f.Model)
	}
	if f.Context != (chattransport.ContextFacts{}) || f.SignIn != chattransport.SignInUnknown || f.Commands != nil ||
		f.Helpers != nil || f.Steps != nil || f.Servers != nil || f.Mode.List != nil || f.Model.ChosenBy == chattransport.ChosenByOwner {
		t.Fatalf("the provider did not say all of this: %+v", f)
	}
	known := offered()
	known.Context = chattransport.ContextFacts{Used: number(0), Size: number(1000)}
	control.Report(known)
	f = last(until(t, s, "facts", kind(chattransport.EventFacts))).Facts
	if f.Context.Used == nil || *f.Context.Used != 0 || f.Context.Size == nil || *f.Context.Size != 1000 {
		t.Fatalf("a known zero was lost: %+v", f.Context)
	}
}

func refusedChoice(t *testing.T, factory Factory) {
	s := subject(t, factory, 1)
	ctx := background(t)
	pick := func(option chattransport.Option, value string) error {
		return chattransport.Configure(ctx, s.Driver, chattransport.Choice{Option: option, Value: value})
	}
	if _, ok := s.Driver.(chattransport.Configurer); !ok {
		wantRefused(t, "choice", pick(chattransport.OptionModel, "model-b"), chattransport.ErrUnsupported)
		return
	}
	control, ok := s.Control.(FactsControl)
	if !ok {
		t.Fatal("a driver that takes choices has to be tested with a FactsControl")
	}
	wantRefused(t, "choice before start", pick(chattransport.OptionModel, "model-b"), chattransport.ErrNotRunning)
	if err := s.Driver.Start(ctx, s.Session); err != nil {
		t.Fatal(err)
	}
	wantRefused(t, "choice without a list", pick(chattransport.OptionModel, "model-b"), chattransport.ErrNotOffered)
	control.Report(offered())
	before := last(until(t, s, "facts", kind(chattransport.EventFacts))).Facts
	wantRefused(t, "model that is not listed", pick(chattransport.OptionModel, "model-c"), chattransport.ErrNotOffered)
	wantRefused(t, "level that is not listed", pick(chattransport.OptionLevel, "highest"), chattransport.ErrNotOffered)
	wantRefused(t, "mode without a list", pick(chattransport.OptionMode, "plan"), chattransport.ErrNotOffered)
	wantRefused(t, "no value", pick(chattransport.OptionModel, ""), chattransport.ErrNotOffered)
	wantRefused(t, "unknown option", pick("colour", "model-b"), chattransport.ErrNotOffered)
	if err := pick(chattransport.OptionLevel, "high"); err != nil {
		t.Fatal(err)
	}
	// The next report is the one of the accepted choice, and only that differs.
	after := last(until(t, s, "facts", kind(chattransport.EventFacts))).Facts
	if after.Level.Current != "high" || after.Model.Current != before.Model.Current || after.Model.ChosenBy != before.Model.ChosenBy {
		t.Fatalf("after refused choices and one level: %+v %+v", after.Model, after.Level)
	}
	if err := pick(chattransport.OptionModel, "model-b"); err != nil {
		t.Fatal(err)
	}
	after = last(until(t, s, "facts", kind(chattransport.EventFacts))).Facts
	if after.Model.Current != "model-b" || after.Model.ChosenBy != chattransport.ChosenByOwner {
		t.Fatalf("chosen model: %+v", after.Model)
	}
}

func staleFacts(t *testing.T, factory Factory) {
	s := started(t, factory)
	control := s.Control.(FactsControl)
	if !s.Driver.Capabilities().Resume {
		t.Skip("the driver does not resume")
	}
	var view chattransport.FactsView
	apply := func(seen []chattransport.Observation) {
		for _, o := range seen {
			view.Apply(o)
		}
	}
	control.Report(offered())
	apply(until(t, s, "facts", kind(chattransport.EventFacts)))
	if f, generation := view.Facts(); f.Model.Current != "model-a" || generation != 1 {
		t.Fatalf("facts of process %d: %+v", generation, f)
	}
	late := offered()
	late.Model.Current = "model-b"
	control.LateFacts(late)
	if err := s.Driver.Resume(background(t), chattransport.SessionRef{ID: "session-b"}); err != nil {
		t.Fatal(err)
	}
	send(t, s, "turn-2", "hello")
	s.Control.Say("from the new process")
	exited, spoke, heard := false, false, false
	apply(until(t, s, "both processes", func(o chattransport.Observation) bool {
		exited = exited || kind(chattransport.EventExit)(o)
		spoke = spoke || text("from the new process")(o)
		if o.Facts != nil && o.Facts.Model.Current == "model-b" {
			heard = true
			if o.Generation != 1 {
				t.Fatalf("late facts count for generation %d", o.Generation)
			}
		}
		return exited && spoke
	}))
	if !heard {
		t.Fatal("the late facts are missing")
	}
	if f, generation := view.Facts(); generation != 2 || f.Model.Current != "" || f.Model.List != nil {
		t.Fatalf("facts of the old process were applied to process %d: %+v", generation, f)
	}
	if _, ok := s.Driver.(chattransport.Configurer); ok {
		err := chattransport.Configure(background(t), s.Driver, chattransport.Choice{Option: chattransport.OptionModel, Value: "model-b"})
		wantRefused(t, "choice from the old list", err, chattransport.ErrNotOffered)
	}
}

func usagePerTurn(t *testing.T, factory Factory) {
	s := started(t, factory)
	control := s.Control.(UsageControl)
	for _, turn := range []struct {
		id         string
		tokens, ms int64
	}{{"turn-1", 20, 1000}, {"turn-2", 300, 5000}} {
		send(t, s, turn.id, "hello")
		control.FinishUsing(turn.tokens, turn.ms)
		used := last(until(t, s, "result", kind(chattransport.EventResult))).Usage
		if used == nil || used.OutputTokens == nil || *used.OutputTokens != turn.tokens {
			t.Fatalf("%s used %+v, want %d tokens", turn.id, used, turn.tokens)
		}
		rate, ok := used.Rate()
		if used.ModelMs == nil {
			if ok {
				t.Fatalf("%s has a rate of %v without a model time", turn.id, rate)
			}
			continue
		}
		if want := float64(turn.tokens) * 1000 / float64(turn.ms); *used.ModelMs != turn.ms || !ok || rate != want {
			t.Fatalf("%s: %d ms and %v tokens per second, want %d and %v", turn.id, *used.ModelMs, rate, turn.ms, want)
		}
	}
}

func takenBack(t *testing.T, factory Factory) {
	s := asking(t, factory)
	control := s.Control.(WithdrawControl)
	answer := s.Control.Ask("call-1")
	ask := *last(until(t, s, "permission request", isAsk)).Ask
	control.TakeBack()
	o := last(until(t, s, "withdrawal", kind(chattransport.EventAskWithdrawn)))
	if o.Withdrawn != ask.ID || o.Generation != 1 || o.Turn != "turn-1" {
		t.Fatalf("withdrawal %+v of request %q", o, ask.ID)
	}
	wantRefused(t, "answer to a withdrawn request", s.Driver.Decide(background(t), ask, chattransport.Decision{Allow: true}), chattransport.ErrNotPending)
	notAllowed(t, answer)
	s.Control.Finish()
	if o := last(until(t, s, "result", kind(chattransport.EventResult))); o.Turn != "turn-1" {
		t.Fatalf("result %+v", o)
	}
}
