package app

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/usage"
)

// limitClock is a clock that stands still like a computer that sleeps, until
// the test wakes it at another time.
type limitClock struct {
	mu   sync.Mutex
	now  time.Time
	tick chan struct{}
}

func (l *limitClock) use(h *servedHost) {
	h.Sessions().now = func() time.Time { l.mu.Lock(); defer l.mu.Unlock(); return l.now }
	h.Sessions().limitWait = func(ctx context.Context, _ time.Time) bool {
		l.mu.Lock()
		tick := l.tick
		l.mu.Unlock()
		select {
		case <-ctx.Done():
			return false
		case <-tick:
			return true
		}
	}
}

func (l *limitClock) wakeAt(at time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = at
	close(l.tick)
	l.tick = make(chan struct{})
}

// limitDriver is the scripted driver with the words of a provider that says no.
type limitDriver struct {
	*sessiontest.Driver
	words chan string
}

func (d limitDriver) Events() <-chan chattransport.Observation {
	out := make(chan chattransport.Observation)
	go func() {
		defer close(out)
		for seen := range d.Driver.Events() {
			if seen.Event != nil && seen.Event.Text == sessiontest.ErrInjected.Error() {
				event := *seen.Event
				event.Text = <-d.words
				seen.Event = &event
			}
			out <- seen
		}
	}()
	return out
}

// limitChat is a conversation whose provider can reach its limit.
type limitChat struct {
	*hostChat
	words chan string
}

func openLimitChat(t *testing.T, h *servedHost, script *sessiontest.Provider) *limitChat {
	t.Helper()
	c := &limitChat{hostChat: &hostChat{t: t, host: h, driver: &hostChatDriver{script: script}}, words: make(chan string, 1)}
	session, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: "chat", Provider: "fake", Driver: func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
		c.driver.Driver = script.Driver(o)
		return limitDriver{c.driver.Driver, c.words}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	c.HostSession = session
	return c
}

// refuse ends the running turn as a provider at its limit does.
func (c *limitChat) refuse(turn, words string) {
	c.t.Helper()
	c.words <- words
	c.driver.script.Fail(sessiontest.StepResult, sessiontest.Refuse)
	c.driver.Finish()
	c.until(turn+" ends", func() bool {
		return c.receipt(turn) == hostlog.MessageCompleted && c.State().Turn != chattransport.TurnID(turn)
	})
}

func (c *limitChat) shownLimit() *control.QueueLimit {
	c.t.Helper()
	reply, err := c.host.operation(c.ID(), control.ListQueue{})
	if err != nil {
		c.t.Fatal(err)
	}
	return reply.Queue.Limit
}

// What waits for a limit says so, survives a new host, and goes out once after
// the last reset; a second limit makes it wait again; a removed message is gone.
func TestMessagesWaitForTheLimit(t *testing.T) {
	hostTestHome(t)
	root := diffTestRepo(t)
	h := serveTestHost(t, root)
	start := time.Now().Round(time.Second)
	clock := &limitClock{now: start, tick: make(chan struct{})}
	clock.use(h)
	script := sessiontest.NewProvider(chattransport.Capabilities{Resume: true, Limits: true})
	chat := openLimitChat(t, h, script)
	short, week := start.Add(time.Hour), start.Add(48*time.Hour)
	script.SetLimits(usage.Quota{Provider: "fake", Known: true, Windows: []usage.Window{
		{Label: "5h", ResetsAt: short}, {Label: "wk", ResetsAt: week}}})
	for _, id := range []string{"one", "two", "three", "four"} {
		chat.say(id)
	}
	chat.received("one")
	chat.refuse("one", "You've hit your session limit")
	if limit := chat.shownLimit(); limit == nil || limit.Until == nil || !limit.Until.Equal(week) {
		t.Fatalf("shown: %+v", limit)
	}
	if _, err := h.operation("chat", control.RemoveQueued{Message: "three", Revision: 1}); err != nil {
		t.Fatal(err)
	}
	clock.wakeAt(short.Add(time.Minute)) // the week is still spent
	time.Sleep(50 * time.Millisecond)
	chat.receivedAre("one")

	h.end()
	h = serveTestHost(t, root)
	clock.use(h)
	chat = openLimitChat(t, h, script)
	time.Sleep(50 * time.Millisecond)
	chat.receivedAre("one")
	if chat.shownLimit() == nil {
		t.Error("the new host does not know the limit")
	}

	clock.wakeAt(week.Add(time.Minute))
	chat.received("two")
	if limit := chat.shownLimit(); limit != nil {
		t.Errorf("still shown: %+v", limit)
	}
	chat.refuse("two", "usage limit reached, resets in 2 hours")
	time.Sleep(50 * time.Millisecond)
	chat.receivedAre("one", "two")
	clock.wakeAt(week.Add(3 * time.Hour))
	chat.received("four")
	chat.refuse("four", "an error that says nothing about it")
	chat.say("five")
	chat.received("five")
	chat.receivedAre("one", "two", "four", "five")
}

func TestLimitWithoutAReset(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := openLimitChat(t, h, sessiontest.NewProvider(chattransport.Capabilities{Resume: true}))
	chat.say("one")
	chat.received("one")
	chat.say("two")
	chat.refuse("one", "You've hit your limit")
	if limit := chat.shownLimit(); limit == nil || limit.Until != nil {
		t.Fatalf("shown: %+v", limit)
	}
	chat.receivedAre("one")
	chat.idle()
	if _, err := chat.SendNow(t.Context(), "two", 1); err != nil {
		t.Fatal(err)
	}
	chat.received("two")
	chat.refuse("two", "You've hit your limit")
	chat.say("three") // nothing waited, so this is the owner's own try
	chat.received("three")
	if state := chat.receipt("two"); state != hostlog.MessageCompleted || strings.Count(strings.Join(chat.got(), " "), "two") != 1 {
		t.Errorf("two is %s, sent %q", state, chat.got())
	}
}
