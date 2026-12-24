//go:build governed

package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

// The governed edition: Marshal's own connection where the adapter cannot be used.

// Each reason of the order of choice, for a new conversation.
func TestConnectionOfANewConversation(t *testing.T) {
	const own = "Claude Code is running on Marshal's own connection: "
	refused := errors.New("no such model")
	for name, c := range map[string]struct {
		set        func(*bridgeBench)
		connection string
		notes      []string
		did        string
		fails      error
	}{
		"the adapter":               {connection: "ACP 2.18.0", did: "opened 2.18.0"},
		"the owner chose the other": {set: func(b *bridgeBench) { b.wanted = false }, connection: "direct"},
		"a setting is not carried": {set: func(b *bridgeBench) { b.convert = notCarried("the option --chrome") }, connection: "direct",
			notes: []string{own + "the option --chrome cannot be used over the ACP adapter."}},
		"no adapter": {set: func(b *bridgeBench) { b.problem = &ACPAdapterProblem{Line: own + "this machine has no Node.js."} }, connection: "direct",
			notes: []string{own + "this machine has no Node.js."}},
		"the only version fails": {set: func(b *bridgeBench) { b.versions, b.open = []string{"2.17.0"}, refused }, connection: "direct",
			notes: []string{own + "the ACP adapter 2.17.0 did not open the conversation (no such model)."}, did: "failed 2.17.0, closed 2.17.0"},
		"a rule of the company": {set: func(b *bridgeBench) { b.open = errCompany }, connection: "direct",
			notes: []string{own + "the ACP adapter 2.18.0 did not open the conversation (the company decides)."}, did: "closed 2.18.0"},
		"the launch does not fit": {set: func(b *bridgeBench) { b.build = refused }, connection: "direct",
			notes: []string{own + "the ACP adapter 2.18.0 did not open the conversation (this launch does not fit the adapter: no such model)."}, did: "closed 2.18.0"},
		"the version before works": {set: func(b *bridgeBench) { b.open = refused }, connection: "ACP 2.17.0",
			notes: []string{"Claude Code adapter 2.18.0 did not start. Marshal went back to 2.17.0."}, did: "failed 2.18.0, closed 2.18.0, opened 2.17.0"},
		"signed out": {set: func(b *bridgeBench) { b.open = fmt.Errorf("claude: %w", acp.ErrSignIn) }, fails: acp.ErrSignIn, did: "closed 2.18.0"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBridgeBench(t)
			if c.set != nil {
				c.set(b)
			}
			chat, err := b.launch(serveTestHost(t, diffTestRepo(t)), HostLaunch{ID: "own"})
			if c.fails != nil {
				if !errors.Is(err, c.fails) || len(b.direct.Launches()) != 0 {
					t.Errorf("%v; Marshal's own connection started %d times", err, len(b.direct.Launches()))
				}
			} else if err != nil {
				t.Fatal(err)
			} else {
				chat.over(c.connection)
				chat.talk("one", "question one", "answer one")
				chat.notes(c.notes...)
				if g := chat.State().Conversation.Generation; g != 1 {
					t.Errorf("the first process has the number %d", g)
				}
			}
			if did := strings.TrimSuffix(b.done(), ", done 2.17.0"); strings.TrimSuffix(did, ", done 2.18.0") != c.did {
				t.Errorf("the source was told %q, want %q", b.done(), c.did)
			}
		})
	}
}

// A conversation of an earlier version, or one that began on Marshal's own
// connection, stays there without a word.
func TestConversationStaysOnItsConnection(t *testing.T) {
	b := newBridgeBench(t)
	root := diffTestRepo(t)
	first := serveTestHost(t, root)
	b.wanted = false
	b.chat(first, HostLaunch{ID: "own"}).talk("one", "question one", "answer one")
	b.chat(first, HostLaunch{ID: "earlier", ProviderSession: "of-1.0"}).over("direct")
	first.end()

	b.wanted = true
	second := serveTestHost(t, root)
	chat := b.chat(second, HostLaunch{ID: "own"})
	chat.over("direct")
	if got := chat.talk("two", "question two", "answer two"); got != "question two" {
		t.Errorf("the provider was told %q", got)
	}
	chat.notes()
	b.chat(second, HostLaunch{ID: "theirs", ProviderSession: "a-session"}).over("direct")
	if len(b.adapter.Launches()) != 0 {
		t.Error("the adapter was started for a session it does not know")
	}
}

// When the adapter cannot go on, Marshal's own connection does, and is told the
// conversation from Marshal's record. A host that ends in between loses nothing.
func TestOwnConnectionTakesOver(t *testing.T) {
	for _, shares := range []bool{false, true} {
		t.Run(fmt.Sprintf("shares sessions %v", shares), func(t *testing.T) {
			b := newBridgeBench(t)
			b.shares = shares
			b.register()
			root := diffTestRepo(t)
			first := serveTestHost(t, root)
			b.chat(first, HostLaunch{ID: "own"}).talk("one", "question one", "answer one")
			first.end()

			why := "Claude Code is running on Marshal's own connection: this machine has no Node.js."
			b.problem = &ACPAdapterProblem{Line: why}
			second := serveTestHost(t, root)
			chat := b.chat(second, HostLaunch{ID: "own"})
			chat.over("direct")
			chat.notes(why)
			second.end()

			third := serveTestHost(t, root)
			chat = b.chat(third, HostLaunch{ID: "own"})
			got := chat.talk("two", "question two", "answer two")
			if told := strings.Count(got, "answer one") == 1 && strings.Contains(got, "question one"); told == shares {
				t.Errorf("the provider was told %q", got)
			}
			if got := chat.talk("three", "question three", "answer three"); got != "question three" {
				t.Errorf("after its answer the provider was told %q", got)
			}
			chat.notes(why)
			start, shown := "fake-session-1", "one|two|three"
			if !shares {
				start, shown = "", "one|continued with Claude · 1 earlier turn given to it|two|three"
			}
			if got := b.direct.Launches(); got[0] != start || got[1] != "fake-session-1" {
				t.Errorf("Marshal's own connection started as %q", got)
			}
			if got := strings.Join(chat.shownTurns(), "|"); got != shown {
				t.Errorf("the owner reads\n%s\nwant\n%s", got, shown)
			}
		})
	}
}

// The same in a host that goes on: the message that wakes the conversation takes
// the earlier turns along, and later processes stay where they are.
func TestOwnConnectionTakesOverForAMessage(t *testing.T) {
	b := newBridgeBench(t)
	chat := b.chat(serveTestHost(t, diffTestRepo(t)), HostLaunch{ID: "own"})
	chat.talk("one", "question one", "answer one")
	crash := func(id string) {
		chat.send(id, "question "+id)
		chat.received(id)
		chat.driver.Say("part of answer " + id)
		chat.driver.script.Fail(sessiontest.StepOutput, sessiontest.Crash)
		chat.driver.Say("lost")
		chat.until("the end of the process", func() bool { return !chat.State().Running })
		chat.arrived(id)
	}
	crash("two")
	b.versions, b.open = []string{"2.17.0"}, errors.New("no such session")
	chat.send("three", "question three")
	chat.driver = &hostChatDriver{script: b.direct}
	chat.received("three")
	chat.driver = b.current()
	got := chat.answered("three", "answer three")
	for _, text := range []string{"question one", "answer one", "question two", "question three"} {
		if strings.Count(got, text) != 1 {
			t.Errorf("%q is not there once:\n%s", text, got)
		}
	}
	chat.over("direct")
	crash("four")
	chat.send("five", "question five")
	chat.received("five")
	if got := chat.answered("five", "answer five"); got != "question five" {
		t.Errorf("the provider was told %q", got)
	}
	if got := b.direct.Launches(); !slices.Equal(got, []string{"", "fake-session-1"}) {
		t.Errorf("Marshal's own connection started as %q", got)
	}
	if g := chat.State().Conversation.Generation; g != 3 {
		t.Errorf("the newest process has the number %d", g)
	}
}

// A provider that names its session only with the first message can lose its host
// before that. The conversation still opens and is told what was said.
func TestTakeOverBeforeTheSessionHasAName(t *testing.T) {
	b := newBridgeBench(t)
	root := diffTestRepo(t)
	first := serveTestHost(t, root)
	b.chat(first, HostLaunch{ID: "own"}).talk("one", "question one", "answer one")
	c := first.Sessions().known["own"]
	c.ProviderSession, c.Connection, c.Afresh = "", "direct", true
	if err := first.Sessions().note(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	first.end()
	second := serveTestHost(t, root)
	if got := b.chat(second, HostLaunch{ID: "own"}).talk("two", "question two", "answer two"); !strings.Contains(got, "answer one") {
		t.Errorf("the provider was told %q", got)
	}
	if len(b.adapter.Launches()) != 1 {
		t.Error("the adapter was started again")
	}
}

// The adapter is used from the start, until the owner turns it off.
func TestClaudeOverACPUnlessTurnedOff(t *testing.T) {
	for name, c := range map[string]struct {
		on, set bool
		over    string
	}{"nobody chose": {over: "ACP 0.119.2"}, "off": {set: true, over: connectionDirect}, "on": {on: true, set: true, over: "ACP 0.119.2"}} {
		t.Run(name, func(t *testing.T) {
			b := newClaudeBench(t, "plain")
			t.Cleanup(SetACPAdapters(SwitchClaudeOverACP(standInAdapters{}, func() (bool, bool) { return c.on, c.set })))
			chat := b.chat(HostLaunch{})
			if got := chat.State().Conversation.Connection; got != c.over {
				t.Errorf("the connection is %q, want %q", got, c.over)
			}
			if adapter, direct := len(b.wrote("start")), len(b.direct.Launches()); adapter+direct != 1 || adapter == 1 != (c.over != connectionDirect) {
				t.Errorf("the adapter started %d times, Marshal's own connection %d times", adapter, direct)
			}
			if text := chat.transcriptText(); strings.Contains(text, "own connection") {
				t.Errorf("the owner reads about it: %s", text)
			}
		})
	}
}

// Without an adapter the conversation goes on over Marshal's own connection, and
// the owner reads why.
func TestClaudeFallsBackByItself(t *testing.T) {
	const why = "Claude Code is running on Marshal's own connection: this machine has no Node.js."
	b := newClaudeBench(t, "plain")
	t.Cleanup(SetACPAdapters(claudeACPSwitch{standInAdapters{problem: why}, func() (bool, bool) { return false, false }}))
	chat := b.chat(HostLaunch{})
	if got := chat.State().Conversation.Connection; got != connectionDirect || !strings.Contains(chat.transcriptText(), why) {
		t.Errorf("the connection is %q, and the owner reads: %s", got, chat.transcriptText())
	}
}

// What Claude Code itself refuses says nothing about the version of the adapter.
func TestClaudeRefusalDoesNotBlameTheAdapter(t *testing.T) {
	blamed := 0
	b := newClaudeBench(t, "good-then-crash")
	b.next("session-gone")
	t.Cleanup(SetACPAdapters(claudeACPSwitch{standInAdapters{blamed: &blamed}, switchedOn}))
	chat := b.chat(HostLaunch{})
	chat.say("one")
	b.turns(1)
	chat.idle()
	chat.say("two")
	chat.until("the message is uncertain", func() bool { return chat.receipt("two") == hostlog.MessageUncertain })
	if err := chat.Arrived(t.Context(), "two"); err != nil {
		t.Fatal(err)
	}
	chat.say("three")
	chat.until("the message goes out", func() bool { return len(b.direct.Received()) == 1 })
	if blamed != 0 {
		t.Error("a session that Claude Code does not have made the version bad")
	}
	refused := func(err error) bool { return hostBridges["claude"].anyVersion(fmt.Errorf("start: %w", err)) }
	if !refused(chattransport.ErrNotOffered) || !refused(acp.ErrSessionGone) || refused(errors.New("the adapter ended")) {
		t.Error("the wrong refusals are kept from the version")
	}
}

func TestClaudeSwitchLeavesOthersAlone(t *testing.T) {
	s := claudeACPSwitch{standInAdapters{}, func() (bool, bool) { return false, true }}
	if s.Wanted("claude") || !s.Wanted("codex") {
		t.Errorf("claude %v, codex %v", s.Wanted("claude"), s.Wanted("codex"))
	}
}

// When Claude Code no longer knows the session, the conversation goes on with
// what Marshal kept of it, and the owner reads why the connection changed.
func TestClaudeLostSessionOverACP(t *testing.T) {
	b := newClaudeBench(t, "good-then-crash")
	b.next("session-gone")
	chat := b.chat(HostLaunch{})
	chat.say("one")
	b.turns(1)
	chat.idle()
	chat.say("two")
	chat.until("the message is uncertain", func() bool { return chat.receipt("two") == hostlog.MessageUncertain })
	if err := chat.Arrived(t.Context(), "two"); err != nil {
		t.Fatal(err)
	}
	chat.say("three")
	chat.until("the message goes out", func() bool { return len(b.direct.Received()) == 1 })
	got := b.direct.Received()[0].Text
	if !strings.Contains(got, "text of one") || !strings.Contains(got, "text of three") {
		t.Errorf("the next session was told: %s", got)
	}
	if text := chat.transcriptText(); !strings.Contains(text, "own connection") {
		t.Errorf("the owner does not read why: %s", text)
	}
}

func switchedOn() (on, set bool) { return true, true }

// Codex over the adapter that does not leave approvals to the owner is closed,
// and Marshal's own connection says why it took over.
func TestCodexWithoutTheOwnerGoesDirect(t *testing.T) {
	var newest *codexBench
	why := func(c *carriedChat) {
		t.Helper()
		c.over("direct")
		c.until("the reason", func() bool { return strings.Contains(c.transcriptText(), acp.ErrNotOwnersMode.Error()) })
		if newest.failed != 0 {
			t.Error("the version of the adapter was blamed")
		}
	}
	b := newCodexBench(t, "mode-stuck")
	newest, b.deaf = b, true
	c := b.newChat()
	why(c)
	if len(b.direct.Launches()) != 1 || len(b.wrote("turn")) != 0 || len(b.wrote("end")) != 1 {
		t.Errorf("own connection %d, turns %d, adapters ended %d", len(b.direct.Launches()), len(b.wrote("turn")), len(b.wrote("end")))
	}

	b = newCodexBench(t, "crash-in-text", "mode-other-after-resume-codex")
	newest = b
	c = b.newChat()
	c.over("ACP 2.17.0")
	c.send("one", "question one")
	c.until("the end of the process", func() bool { return !c.State().Running })
	c.arrived("one")
	c.send("two", "question two")
	c.received("two")
	why(c)
	if got := b.direct.Received(); len(got) != 1 || !strings.Contains(got[0].Text, "question one") || !strings.Contains(got[0].Text, "question two") {
		t.Errorf("the provider was told %+v", got)
	}
	if len(b.wrote("turn")) != 1 || len(b.wrote("end")) != 2 {
		t.Errorf("turns %q, adapters ended %d", b.wrote("turn"), len(b.wrote("end")))
	}
}

func TestSwitchCodexOverACP(t *testing.T) {
	for _, c := range []struct{ on, set, want bool }{{false, false, codexOverACPByDefault}, {true, true, true}, {false, true, false}} {
		s := SwitchCodexOverACP(&codexBench{}, func() (bool, bool) { return c.on, c.set })
		if s.Wanted("codex") != c.want || !s.Wanted("claude") {
			t.Errorf("%+v: %v", c, s.Wanted("codex"))
		}
	}
	b := newCodexBench(t, "plain")
	defer SetACPAdapters(SwitchCodexOverACP(b, func() (bool, bool) { return false, true }))()
	b.newChat().over("direct")
	if len(b.asked) != 0 {
		t.Error("an adapter was looked for although the owner chose the other connection")
	}
}

// The process of Codex starts with its own model and takes the owner's a moment
// later, over the adapter and over Marshal's own connection. Nobody changed the
// model, so no line says so. A choice that does not take is told.
func TestReopenedConversationTellsNoModelChange(t *testing.T) {
	for name, offers := range map[string]bool{"it takes the choice": true, "it does not": false} {
		t.Run(name, func(t *testing.T) {
			b := newCodexBench(t, "settings", "settings")
			root := diffTestRepo(t)
			h := serveTestHost(t, root)
			c := b.chat(h, HostLaunch{ID: "own"})
			c.over("ACP 2.17.0")
			c.chooses(control.ChooseModel{Model: "gpt-5.5"})
			c.send("one", "question one")
			c.ends("one")
			h.end()

			h = serveTestHost(t, root)
			c = b.chat(h, HostLaunch{ID: "own"})
			c.over("ACP 2.17.0")
			c.until("the chosen model", func() bool { return c.State().Facts.Model.Current == "gpt-5.5" })
			h.end()

			own := newOwnCodex(t, b)
			own.models = []chattransport.ModelOption{{ID: "synthetic-first"}}
			if offers {
				own.models = append(own.models, chattransport.ModelOption{ID: "gpt-5.5"})
			}
			t.Cleanup(SetACPAdapters(SwitchCodexOverACP(withoutNode{b}, nil)))
			h = serveTestHost(t, root)
			c = b.chat(h, HostLaunch{ID: "own"})
			c.over("direct")
			c.until("the reason", func() bool { return strings.Contains(c.transcriptText(), noNode) })
			want := 0
			if !offers {
				want = 1
				c.until("the other model", func() bool {
					return strings.Contains(c.transcriptText(), "→ synthetic-first")
				})
			}
			if text := c.transcriptText(); strings.Count(text, "The model changed") != want {
				t.Errorf("the owner reads %s", text)
			}
		})
	}
}
