package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/usage"
)

// limitTime is a clock that only the test moves. A wait for a time ends when
// the clock has reached it, also when the wait begins after that.
type limitTime struct {
	mu    sync.Mutex
	now   time.Time
	moved chan struct{}
}

func newLimitTime(h *servedHost) *limitTime {
	l := &limitTime{now: time.Now().Round(time.Second), moved: make(chan struct{})}
	s := h.Sessions()
	s.now = func() time.Time { l.mu.Lock(); defer l.mu.Unlock(); return l.now }
	s.limitWait = func(ctx context.Context, until time.Time) bool {
		for {
			l.mu.Lock()
			now, moved := l.now, l.moved
			l.mu.Unlock()
			if !now.Before(until) {
				return true
			}
			select {
			case <-ctx.Done():
				return false
			case <-moved:
			}
		}
	}
	return l
}

func (l *limitTime) set(at time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = at
	close(l.moved)
	l.moved = make(chan struct{})
}

// refusingDriver is limitDriver that also gives the provider's words when it
// refuses the call that sends a message.
type refusingDriver struct{ limitDriver }

func (d refusingDriver) Send(ctx context.Context, turn chattransport.Turn, how chattransport.Delivery) error {
	err := d.limitDriver.Send(ctx, turn, how)
	if errors.Is(err, sessiontest.ErrInjected) {
		return chattransport.Refuse(errors.New(<-d.words))
	}
	return err
}

func openLimitChatAs(t *testing.T, h *servedHost, id string, script *sessiontest.Provider) *limitChat {
	t.Helper()
	c := &limitChat{hostChat: &hostChat{t: t, host: h, driver: &hostChatDriver{script: script}}, words: make(chan string, 1)}
	session, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: id, Provider: "fake", Driver: func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
		c.driver.Driver = script.Driver(o)
		return refusingDriver{limitDriver{c.driver.Driver, c.words}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	c.HostSession = session
	return c
}

// waitsUntil requires that the queue shows a wait for a limit that resets then.
func (c *limitChat) waitsUntil(at time.Time) {
	c.t.Helper()
	var limit *control.QueueLimit
	c.until("the limit is shown", func() bool { limit = c.shownLimit(); return limit != nil })
	if limit.Until == nil || !limit.Until.Equal(at) {
		c.t.Fatalf("shown %+v, want %s", limit, at)
	}
}

func (c *limitChat) sendNow(id string) {
	c.t.Helper()
	if _, err := c.SendNow(c.t.Context(), id, 1); err != nil {
		c.t.Fatal(err)
	}
}

func TestLimitResetReadsTheRefusal(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	now := time.Date(2026, 10, 29, 20, 0, 0, 0, time.Local)
	reset := now.Add(90 * time.Minute)
	unreported := openLimitChatAs(t, h, "unreported", sessiontest.NewProvider(chattransport.Capabilities{}))
	spent := sessiontest.NewProvider(chattransport.Capabilities{Limits: true})
	spent.SetLimits(usage.Quota{Provider: "fake", Known: true, Windows: []usage.Window{{Label: "5h", ResetsAt: reset}}})
	reported := openLimitChatAs(t, h, "reported", spent)

	type want struct {
		until   time.Time
		limited bool
	}
	unknown := want{limited: true}
	in := func(d time.Duration) want { return want{now.Add(d), true} }
	cases := []struct {
		name, text string
		chat       *limitChat
		want       want
	}{
		{"claude session", "You've hit your session limit", unreported, unknown},
		{"claude usage", "Claude AI usage limit reached", unreported, unknown},
		{"claude rejected", "rate limit rejected (five_hour), resets at " + now.Add(2*time.Hour).Format(time.RFC3339), unreported, in(2 * time.Hour)},
		{"codex", "You've hit your usage limit. Resets in 3h", unreported, in(3 * time.Hour)},
		{"codex without a time", "You've hit your usage limit.", unreported, unknown},
		{"opencode go", "OpenCode Go usage limit reached", unreported, unknown},
		{"opencode free", "You've used today's free messages", unreported, in(4 * time.Hour)},
		{"credits", "insufficient credits", unreported, unknown},
		{"the provider's own figure is the better one", "You've hit your usage limit. Resets in 3h", reported, want{reset, true}},
		{"a word about usage and a spent window", "usage is not available", reported, want{reset, true}},

		{"asked too often, with a time", "Too many requests, retry after 30s", unreported, in(30 * time.Second)},
		{"asked too often", "Too many requests", unreported, want{}},
		{"asked too often, as a status", "429 rate limit exceeded", unreported, want{}},

		// The windows of this account are spent as well, so only the sign-in decides.
		{"signed out", "401 unauthorized: sign in to check your quota", reported, want{}},
		{"sign-in expired", "usage limit unknown: token expired, please log in", reported, want{}},
		{"signed out, no figures", "authentication failed: no usage limit could be read, resets in 2 hours", unreported, want{}},

		{"another failure", "the model answered with an error", reported, want{}},

		{"claude 5 hours", "5-hour limit reached ∙ resets 3pm", unreported, in(19 * time.Hour)},
		{"a time that has just come", "You've hit your session limit · resets 8pm", unreported, in(time.Minute)},
		{"a time that passed two minutes ago", "You've hit your session limit · resets 7:58pm", unreported, in(24*time.Hour - 2*time.Minute)},
		{"claude 5 hours without a time", "5-hour limit reached", unreported, unknown},
		{"claude week", "Opus weekly limit reached", unreported, unknown},
		{"in words", "You've hit your limit. Try again in 2 hours", unreported, in(2 * time.Hour)},
		{"asked too often, in like words", "Rate limit reached", unreported, want{}},
		{"agy", "Individual quota reached. Resets in 100h11m27s.", unreported, in(100*time.Hour + 11*time.Minute + 27*time.Second)},
		{"agy without a time", "Individual quota reached.", unreported, unknown},
		{"opencode with the time", "You've used today's free messages. Try again after 2026-10-30 05:03.", unreported, in(9*time.Hour + 3*time.Minute)},
		{"opencode with a zone", "You've used today's free messages. Try again after " + now.Add(3*time.Hour).UTC().Format("2006-01-02T15:04:05Z"), unreported, in(3 * time.Hour)},
		{"opencode with a time that is over", "You've used today's free messages. Try again after 2026-10-29 05:03.", unreported, in(4 * time.Hour)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			until, limited := tc.chat.limitReset(tc.text, now)
			if limited != tc.want.limited || !until.Equal(tc.want.until) {
				t.Errorf("%q: %v %s, want %v %s", tc.text, limited, until, tc.want.limited, tc.want.until)
			}
		})
	}
}

func TestSpentUntilLooksAtTheModelsOwnLimit(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	early, late := now.Add(time.Hour), now.Add(48*time.Hour)
	window := func(label string, left float64, resets time.Time) usage.Window {
		return usage.Window{Label: label, LeftPercent: left, ResetsAt: resets}
	}
	named := func(left float64, resets time.Time) usage.Window {
		w := window("Spark 5h", left, resets)
		w.LimitID, w.LimitModel = "codex_spark", "gpt-5.3-codex-spark"
		return w
	}
	codex := func(w ...usage.Window) usage.Quota { return usage.Quota{Provider: "codex", Known: true, Windows: w} }
	agy := func(w ...usage.Window) usage.Quota { return usage.Quota{Provider: "agy", Known: true, Windows: w} }
	unread := codex(window("5h", 0, early))
	unread.Known = false
	for _, tc := range []struct {
		name  string
		quota usage.Quota
		model string
		want  time.Time
	}{
		{"main limit spent, a named one with more time", codex(window("5h", 0, early), named(0, late)), "gpt-6.3-astra", early},
		{"only the named limit spent, another model", codex(window("5h", 40, early), named(0, late)), "gpt-6.3-astra", time.Time{}},
		{"only the named limit spent, a model with a like name", codex(window("5h", 40, early), named(0, late)), "gpt-5.3-codex", time.Time{}},
		{"the named limit of the model", codex(window("5h", 40, early), named(0, late)), "gpt-5.3-codex-spark", late},
		{"the named limit has room, the main one is spent", codex(window("5h", 0, late), named(30, early)), "gpt-5.3-codex-spark", time.Time{}},
		{"no model known, the main limit counts", codex(window("5h", 0, early), named(0, late)), "", early},

		{"the group of the model", agy(window("Gemini 5h", 0, early), window("Claude and GPT wk", 0, late)), "gemini-4-neon-high", early},
		{"another group is spent", agy(window("Gemini 5h", 40, early), window("Claude and GPT wk", 0, late)), "gemini-4-neon-high", time.Time{}},
		{"the model has a group of its own", agy(window("Gemini 5h", 0, early), window("Gemini 4 Argon wk", 0, late)), "gemini-4-argon-high", late},

		{"the last of several windows", codex(window("5h", 0, early), window("wk", 0, late)), "", late},
		{"a window with room does not hold", codex(window("5h", 0, early), window("wk", 1, late)), "", early},
		{"a window that has reset does not hold", codex(window("5h", 0, now), window("wk", 20, late)), "", time.Time{}},
		{"figures that are not known", unread, "", time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := spentUntil(tc.quota, tc.model, now); !got.Equal(tc.want) {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

// The provider can refuse a message in the call itself. The ones behind it must
// not be sent into the same refusal.
func TestLimitRefusalOfTheCallHoldsTheQueue(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	clock := newLimitTime(h)
	chat := openLimitChatAs(t, h, "chat", sessiontest.NewProvider(chattransport.Capabilities{Resume: true}))
	for _, id := range []string{"one", "two", "three", "four"} {
		chat.say(id)
	}
	chat.received("one")
	chat.words <- "You've hit your usage limit. Resets in 3h"
	chat.driver.script.Fail(sessiontest.StepSend, sessiontest.Refuse)
	chat.driver.Finish()
	chat.waitsUntil(clock.now.Add(3 * time.Hour))
	chat.until("the refusal is recorded", func() bool { return chat.receipt("two") == hostlog.MessageRefused })
	chat.idle()
	chat.receivedAre("one")

	clock.set(clock.now.Add(4 * time.Hour))
	chat.received("three")
	chat.driver.Finish()
	chat.received("four")
	chat.receivedAre("one", "three", "four")
}

func TestSendNowDuringAKnownWait(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(*limitChat)
		held bool // the wait goes on
	}{
		{"it works, so the wait is over", func(c *limitChat) { c.driver.Finish() }, false},
		{"refused without a time, so the known reset stays", func(c *limitChat) { c.refuse("two", "You've hit your limit") }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hostTestHome(t)
			h := serveTestHost(t, diffTestRepo(t))
			clock := newLimitTime(h)
			chat := openLimitChatAs(t, h, "chat", sessiontest.NewProvider(chattransport.Capabilities{Resume: true}))
			for _, id := range []string{"one", "two", "three"} {
				chat.say(id)
			}
			chat.received("one")
			reset := clock.now.Add(2 * time.Hour)
			chat.refuse("one", "usage limit reached, resets in 2 hours")
			chat.waitsUntil(reset)
			chat.idle()
			chat.sendNow("two")
			chat.received("two")
			tc.end(chat)
			if tc.held {
				chat.waitsUntil(reset)
				chat.idle()
				chat.receivedAre("one", "two")
				clock.set(reset.Add(time.Minute))
			}
			chat.received("three")
			if limit := chat.shownLimit(); limit != nil {
				t.Errorf("still shown: %+v", limit)
			}
			chat.receivedAre("one", "two", "three")
		})
	}
}

func TestProviderThatEndsDuringALimitIsStartedOnce(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	clock := newLimitTime(h)
	script := sessiontest.NewProvider(chattransport.Capabilities{Resume: true})
	chat := openLimitChatAs(t, h, "chat", script)
	chat.say("one")
	chat.received("one")
	chat.say("two")
	chat.say("three")
	reset := clock.now.Add(2 * time.Hour)
	chat.refuse("one", "usage limit reached, resets in 2 hours")
	chat.waitsUntil(reset)
	script.Fail(sessiontest.StepOutput, sessiontest.Crash)
	chat.driver.Say("lost")
	chat.until("the process ends", func() bool { return !chat.State().Running })
	chat.Wake()
	chat.idle()
	if starts := script.Launches(); len(starts) != 1 {
		t.Fatalf("started during the wait: %q", starts)
	}
	clock.set(reset.Add(time.Minute))
	chat.received("two")
	chat.driver.Finish()
	chat.received("three")
	chat.receivedAre("one", "two", "three")
	if starts := script.Launches(); len(starts) != 2 {
		t.Errorf("starts: %q", starts)
	}
}

func TestEachConversationWaitsForItsOwnLimit(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	clock := newLimitTime(h)
	start := clock.now
	open := func(id, words string) *limitChat {
		chat := openLimitChatAs(t, h, id, sessiontest.NewProvider(chattransport.Capabilities{Resume: true}))
		chat.say(id + "-one")
		chat.received(id + "-one")
		chat.say(id + "-two")
		chat.refuse(id+"-one", words)
		return chat
	}
	short := open("short", "usage limit reached, resets in 2 hours")
	long := open("long", "usage limit reached, resets in 9 hours")
	short.waitsUntil(start.Add(2 * time.Hour))
	long.waitsUntil(start.Add(9 * time.Hour))

	clock.set(start.Add(3 * time.Hour))
	short.received("short-two")
	long.waitsUntil(start.Add(9 * time.Hour))
	long.idle()
	long.receivedAre("long-one")

	clock.set(start.Add(10 * time.Hour))
	long.received("long-two")
	short.receivedAre("short-one", "short-two")
	long.receivedAre("long-one", "long-two")
}
