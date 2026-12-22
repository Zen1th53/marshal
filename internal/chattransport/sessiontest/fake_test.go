package sessiontest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/usage"
)

var everything = chattransport.Capabilities{Steer: true, Interrupt: true, Permissions: true, Resume: true, Fork: true, Limits: true}

// fakeControl adapts the fake to the suite.
type fakeControl struct {
	*Provider
	*Driver
}

func (c fakeControl) CrashAt(step Step) { c.Fail(step, Crash) }
func (c fakeControl) Received() []string {
	var out []string
	for _, t := range c.Provider.Received() {
		out = append(out, t.Text)
	}
	return out
}

func TestFakeConforms(t *testing.T) {
	for name, caps := range map[string]chattransport.Capabilities{
		"everything": everything, "nothing optional": {}, "like claude": {Permissions: true, Resume: true},
	} {
		t.Run(name, func(t *testing.T) {
			Run(t, func(t *testing.T, generation uint64) Subject {
				p := NewProvider(caps)
				d := p.Driver(chattransport.DriverOptions{Generation: generation})
				return Subject{Driver: d, Control: fakeControl{p, d}}
			})
		})
	}
}

func startFake(t *testing.T) (*Provider, *Driver) {
	t.Helper()
	p := NewProvider(everything)
	d := p.Driver(chattransport.DriverOptions{})
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Start(context.Background(), chattransport.Session{}); err != nil {
		t.Fatal(err)
	}
	if o := <-d.Events(); o.Event == nil || o.Event.Kind != chattransport.EventSession {
		t.Fatalf("first observation %+v", o)
	}
	return p, d
}

var hello = chattransport.Turn{ID: "turn-1", Text: "hello"}

// Every call can be refused, and a refusal leaves the session usable.
func TestFakeRefusesAtEachCall(t *testing.T) {
	ctx := context.Background()
	p := NewProvider(everything)
	d := p.Driver(chattransport.DriverOptions{})
	defer d.Close()
	p.SetLimits(usage.Quota{Provider: "fake"})
	ref := chattransport.SessionRef{ID: "s"}
	var ask chattransport.PermissionAsk
	for _, c := range []struct {
		step Step
		call func() error
	}{
		{StepStart, func() error { return d.Start(ctx, chattransport.Session{}) }},
		{StepSend, func() error { return d.Send(ctx, hello, chattransport.Delivery{}) }},
		{StepDecide, func() error {
			if ask.ID == "" {
				d.Ask("call-1")
				for ask.ID == "" {
					if o := <-d.Events(); o.Ask != nil {
						ask = *o.Ask
					}
				}
			}
			return d.Decide(ctx, ask, chattransport.Decision{Allow: true})
		}},
		{StepInterrupt, func() error { return d.Interrupt(ctx, "turn-1") }},
		{StepFork, func() error { _, err := d.Fork(ctx, ref); return err }},
		{StepLimits, func() error { _, err := d.Limits(ctx); return err }},
		{StepConfigure, func() error {
			d.Report(offered())
			return d.Configure(ctx, chattransport.Choice{Option: chattransport.OptionModel, Value: "model-b"})
		}},
		{StepResume, func() error { return d.Resume(ctx, ref) }},
	} {
		p.Fail(c.step, Refuse)
		if err := c.call(); !errors.Is(err, ErrInjected) || !errors.Is(err, chattransport.ErrRefused) {
			t.Fatalf("%s: %v", c.step, err)
		}
		if err := c.call(); err != nil {
			t.Fatalf("%s after the refusal: %v", c.step, err)
		}
	}
}

// A provider that has the message reports its failure on the stream.
func TestFakeReportsFailuresOfTheProvider(t *testing.T) {
	for step, want := range map[Step]chattransport.EventKind{
		StepReceived: chattransport.EventResult, StepOutput: chattransport.EventError,
		StepAsk: chattransport.EventToolUse, StepResult: chattransport.EventResult,
	} {
		p, d := startFake(t)
		p.Fail(step, Refuse)
		if err := d.Send(context.Background(), hello, chattransport.Delivery{}); err != nil {
			t.Fatal(err)
		}
		switch step {
		case StepOutput:
			d.Say("x")
		case StepAsk:
			d.Ask("call-1")
		case StepResult:
			d.Finish()
		}
		o := <-d.Events()
		if step == StepAsk { // the call is seen, then its failure
			if o.Event.Kind != want {
				t.Fatalf("%s: %+v", step, o.Event)
			}
			o, want = <-d.Events(), chattransport.EventToolResult
		}
		if o.Event == nil || o.Event.Kind != want || !o.Event.IsError || o.Turn != "turn-1" {
			t.Fatalf("%s: %+v %+v", step, o, o.Event)
		}
	}
}

// Silence holds a call until its context ends. Whether the provider has the
// message depends on the step, and in both cases the caller cannot tell.
func TestFakeSilence(t *testing.T) {
	for step, arrived := range map[Step]int{StepSend: 0, StepReceived: 1} {
		p, d := startFake(t)
		p.Fail(step, Silent)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		err := d.Send(ctx, hello, chattransport.Delivery{})
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, chattransport.ErrRefused) {
			t.Fatalf("%s: %v", step, err)
		}
		if got := len(p.Received()); got != arrived {
			t.Fatalf("%s: the provider has %d messages, want %d", step, got, arrived)
		}
	}
	p, d := startFake(t)
	if err := d.Send(context.Background(), hello, chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
	p.Fail(StepResult, Silent)
	d.Finish()
	select {
	case o := <-d.Events():
		t.Fatalf("a silent provider said %+v", o)
	case <-time.After(20 * time.Millisecond):
	}
	// Closing frees a waiting call.
	p.Fail(StepLimits, Silent)
	freed := make(chan error, 1)
	go func() { _, err := d.Limits(context.Background()); freed <- err }()
	time.Sleep(10 * time.Millisecond)
	_ = d.Close()
	if err := <-freed; !errors.Is(err, chattransport.ErrDriverClosed) {
		t.Fatalf("waiting call: %v", err)
	}
}

func TestFakeDelay(t *testing.T) {
	p, d := startFake(t)
	const wait = 30 * time.Millisecond
	p.Fail(StepSend, Delay(wait))
	begin := time.Now()
	if err := d.Send(context.Background(), hello, chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
	p.Fail(StepResult, Delay(wait))
	d.Finish()
	if o := <-d.Events(); o.Event == nil || o.Event.Kind != chattransport.EventResult || o.Event.IsError {
		t.Fatalf("result %+v", o)
	}
	if took := time.Since(begin); took < 2*wait {
		t.Fatalf("two delays took %v", took)
	}
}

func TestFakeSteerInterruptForkLimits(t *testing.T) {
	ctx := context.Background()
	p, d := startFake(t)
	if err := d.Send(ctx, hello, chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
	more := chattransport.Turn{ID: "turn-2", Text: "also"}
	if err := d.Send(ctx, more, chattransport.Delivery{Steer: "turn-0"}); !errors.Is(err, chattransport.ErrRefused) {
		t.Fatalf("addition to another turn: %v", err)
	}
	if err := d.Send(ctx, more, chattransport.Delivery{Steer: "turn-1"}); err != nil {
		t.Fatal(err)
	}
	if got := p.Received(); len(got) != 2 || got[1].ID != "turn-2" {
		t.Fatalf("received %+v", got)
	}
	if err := d.Interrupt(ctx, "turn-2"); !errors.Is(err, chattransport.ErrRefused) {
		t.Fatalf("interrupt of another turn: %v", err)
	}
	if err := d.Interrupt(ctx, "turn-1"); err != nil {
		t.Fatal(err)
	}
	if o := <-d.Events(); o.Turn != "turn-1" || o.Event == nil || o.Event.Kind != chattransport.EventResult || !o.Event.IsError {
		t.Fatalf("interrupted turn %+v", o)
	}
	one, err := d.Fork(ctx, chattransport.SessionRef{ID: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if two, err := d.Fork(ctx, chattransport.SessionRef{ID: "s"}); err != nil || one == two || one.ID == "s" {
		t.Fatalf("copies %v %v %v", one, two, err)
	}
	p.SetLimits(usage.Quota{Provider: "fake"})
	if q, err := d.Limits(ctx); err != nil || q.Provider != "fake" {
		t.Fatalf("limits %+v %v", q, err)
	}
}

// A test can lose its host: the driver is dropped, the provider still knows
// what it received, and the next driver counts on from the recorded number.
func TestFakeProviderOutlivesItsDriver(t *testing.T) {
	ctx := context.Background()
	p, d := startFake(t)
	p.Fail(StepReceived, Crash)
	if err := d.Send(ctx, hello, chattransport.Delivery{}); err == nil || errors.Is(err, chattransport.ErrRefused) {
		t.Fatalf("send %v", err)
	}
	next := p.Driver(chattransport.DriverOptions{Generation: 2})
	defer next.Close()
	if err := next.Start(ctx, chattransport.Session{SessionID: "fake-session-1"}); err != nil {
		t.Fatal(err)
	}
	if o := <-next.Events(); o.Generation != 2 || o.Event.SessionID != "fake-session-1" {
		t.Fatalf("observation %+v %+v", o, o.Event)
	}
	if got := p.Received(); len(got) != 1 || got[0] != hello {
		t.Fatalf("received %+v", got)
	}
}

// next reads one observation of the given kind.
func next(t *testing.T, d *Driver, want chattransport.EventKind) chattransport.Observation {
	t.Helper()
	o := <-d.Events()
	if o.Event == nil || o.Event.Kind != want || o.At.IsZero() {
		t.Fatalf("want %s, got %+v %+v", want, o, o.Event)
	}
	return o
}

// A provider can refuse a choice it offered, or end while it takes one. Neither
// puts a report on the stream.
func TestFakeChoiceThatFails(t *testing.T) {
	ctx := context.Background()
	p, d := startFake(t)
	pick := chattransport.Choice{Option: chattransport.OptionModel, Value: "model-b"}
	d.Report(offered())
	next(t, d, chattransport.EventFacts)
	p.Fail(StepConfigure, Refuse)
	if err := d.Configure(ctx, pick); !errors.Is(err, chattransport.ErrRefused) {
		t.Fatalf("refused by the provider: %v", err)
	}
	p.Fail(StepConfigure, Crash)
	if err := d.Configure(ctx, pick); err == nil || errors.Is(err, chattransport.ErrRefused) {
		t.Fatalf("the provider ended: %v", err)
	}
	next(t, d, chattransport.EventExit)
	if err := d.Configure(ctx, pick); !errors.Is(err, chattransport.ErrNotRunning) {
		t.Fatalf("after the end: %v", err)
	}
}

func TestFakeThinksAndFinishesWithUsage(t *testing.T) {
	_, d := startFake(t)
	if err := d.Send(context.Background(), hello, chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
	d.Think("hm")
	if o := next(t, d, chattransport.EventThinking); o.Event.Text != "hm" || o.Turn != "turn-1" {
		t.Fatalf("thinking %+v %+v", o, o.Event)
	}
	d.FinishUsing(20, 1000)
	if rate, ok := next(t, d, chattransport.EventResult).Usage.Rate(); !ok || rate != 20 {
		t.Fatalf("rate %v %v", rate, ok)
	}
}
