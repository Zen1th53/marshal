//go:build !governed

package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

// The default edition: a conversation runs over the ACP adapter, or it does not
// start and the owner reads what is missing.

// Each reason for which a new conversation does not start, and that nothing else
// is started in its place.
func TestNothingTakesOverAConversation(t *testing.T) {
	refused := errors.New("no such model")
	for name, c := range map[string]struct {
		set    func(*bridgeBench)
		reason string // empty: it starts
		over   string
		other  bool // another Marshal is the way on
		is     error
		did    string
	}{
		"the adapter":              {over: "ACP 2.18.0", did: "opened 2.18.0"},
		"an old switch":            {set: func(b *bridgeBench) { b.wanted = false }, over: "ACP 2.18.0", did: "opened 2.18.0"},
		"the version before works": {set: func(b *bridgeBench) { b.open = refused }, over: "ACP 2.17.0", did: "failed 2.18.0, closed 2.18.0, opened 2.17.0"},
		"a setting is not carried": {set: func(b *bridgeBench) { b.convert = notCarried("the option --chrome") }, other: true,
			reason: "Claude Code did not start: the option --chrome cannot be used over the ACP adapter."},
		"no adapter": {set: func(b *bridgeBench) {
			b.problem = &ACPAdapterProblem{Line: "Claude Code did not start: this machine has no Node.js."}
		}, reason: "Claude Code did not start: this machine has no Node.js."},
		"the only version fails": {set: func(b *bridgeBench) { b.versions, b.open = []string{"2.17.0"}, refused }, did: "failed 2.17.0, closed 2.17.0",
			reason: "Claude Code did not start: the ACP adapter 2.17.0 did not open the conversation (no such model)."},
		"a rule of the company": {set: func(b *bridgeBench) { b.open = errCompany }, is: errCompany, did: "closed 2.18.0",
			reason: "Claude Code did not start: the ACP adapter 2.18.0 did not open the conversation (the company decides)."},
		"signed out": {set: func(b *bridgeBench) { b.open = fmt.Errorf("claude: %w", acp.ErrSignIn) }, is: acp.ErrSignIn, did: "closed 2.18.0"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBridgeBench(t)
			if c.set != nil {
				c.set(b)
			}
			chat, err := b.launch(serveTestHost(t, diffTestRepo(t)), HostLaunch{ID: "own"})
			var refusal *HostRefusal
			switch {
			case c.over != "":
				if err != nil {
					t.Fatal(err)
				}
				chat.over(c.over)
			case err == nil:
				t.Fatalf("it started over %q", chat.State().Conversation.Connection)
			case c.reason != "" && (!errors.As(err, &refusal) || refusal.Reason != c.reason || (len(refusal.SwitchTo) > 0) != c.other):
				t.Errorf("the refusal: %+v (%v)", refusal, err)
			}
			if c.is != nil && !errors.Is(err, c.is) {
				t.Errorf("the reason is lost: %v", err)
			}
			if n := len(b.direct.Launches()); n != 0 || b.done() != c.did {
				t.Errorf("another connection started %d times; the source was told %q", n, b.done())
			}
		})
	}
}

// A conversation of an earlier version lives in a session of the connection that
// is gone. It opens over the adapter in a new session, which is told what was
// said, and goes on there.
func TestEarlierConversationGoesOnOverTheAdapter(t *testing.T) {
	b := newBridgeBench(t)
	root := diffTestRepo(t)
	first := serveTestHost(t, root)
	b.chat(first, HostLaunch{ID: "own"}).talk("one", "question one", "answer one")
	c := first.Sessions().known["own"]
	c.Connection = connectionDirect
	if err := first.Sessions().note(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	first.end()

	second := serveTestHost(t, root)
	chat := b.chat(second, HostLaunch{ID: "own"})
	chat.over("ACP 2.18.0")
	if got := chat.talk("two", "question two", "answer two"); strings.Count(got, "answer one") != 1 || !strings.Contains(got, "question one") {
		t.Errorf("the new session was told %q", got)
	}
	if got := chat.talk("three", "question three", "answer three"); got != "question three" {
		t.Errorf("after its answer it was told %q", got)
	}
	second.end()

	third := serveTestHost(t, root)
	if got := b.chat(third, HostLaunch{ID: "own"}).talk("four", "question four", "answer four"); got != "question four" {
		t.Errorf("in the next host it was told %q", got)
	}
	if got := b.adapter.Launches(); len(got) != 3 || got[1] != "" || got[2] == "" {
		t.Errorf("the sessions: %q", got)
	}
}

// Without the adapter the same conversation stays readable, and opens as soon as
// the adapter is there.
func TestConversationWaitsForItsAdapter(t *testing.T) {
	b := newBridgeBench(t)
	root := diffTestRepo(t)
	first := serveTestHost(t, root)
	b.chat(first, HostLaunch{ID: "own"}).talk("one", "question one", "answer one")
	first.end()

	second := serveTestHost(t, root)
	b.problem = &ACPAdapterProblem{Line: "Claude Code did not start: this machine has no Node.js."}
	if _, err := b.launch(second, HostLaunch{ID: "own"}); err == nil || !strings.Contains(err.Error(), "Node.js") {
		t.Errorf("the refusal: %v", err)
	}
	b.problem = nil
	if got := b.chat(second, HostLaunch{ID: "own", Again: true}).talk("two", "question two", "answer two"); got != "question two" {
		t.Errorf("the session was told %q", got)
	}
	if got := b.adapter.Launches(); !slices.Equal(got, []string{"", "fake-session-1"}) || len(b.direct.Launches()) != 0 {
		t.Errorf("the sessions: %q; another connection %q", got, b.direct.Launches())
	}
}

// A session that the provider no longer has is replaced by a new one that is told
// what was said, and the version of the adapter is not blamed.
func TestLostSessionBeginsAfreshOverTheAdapter(t *testing.T) {
	blamed := 0
	b := newClaudeBench(t, "good-then-crash")
	b.next("session-gone")
	b.next("plain")
	t.Cleanup(SetACPAdapters(standInAdapters{blamed: &blamed}))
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
	b.turns(3)
	chat.idle()
	sent := b.agent.Params("session/prompt")
	if got := string(sent[len(sent)-1]); !strings.Contains(got, "text of one") || !strings.Contains(got, "text of three") {
		t.Errorf("the new session was told %s", got)
	}
	if blamed != 0 || len(b.direct.Received()) != 0 {
		t.Errorf("the version was blamed %d times; another connection got %d messages", blamed, len(b.direct.Received()))
	}
	refused := func(err error) bool { return hostBridges["claude"].anyVersion(fmt.Errorf("start: %w", err)) }
	if !refused(chattransport.ErrNotOffered) || !refused(acp.ErrSessionGone) || refused(errors.New("the adapter ended")) {
		t.Error("the wrong refusals are kept from the version")
	}
}

// Codex that does not leave approvals to the owner is closed and gets no message.
func TestCodexWithoutTheOwnerDoesNotStart(t *testing.T) {
	b := newCodexBench(t, "mode-stuck")
	b.deaf = true
	_, err := b.launch(serveTestHost(t, diffTestRepo(t)), HostLaunch{ID: "own"})
	if !errors.Is(err, acp.ErrNotOwnersMode) || b.failed != 0 {
		t.Errorf("%v; the version was blamed %d times", err, b.failed)
	}
	if len(b.direct.Launches()) != 0 || len(b.wrote("turn")) != 0 || len(b.wrote("end")) != 1 {
		t.Errorf("another connection %d, turns %d, adapters ended %d", len(b.direct.Launches()), len(b.wrote("turn")), len(b.wrote("end")))
	}
}

// In a conversation of his own the owner's word that nobody is asked is held
// tighter too, and he reads it.
func TestCodexThatWouldAskNobodyAsks(t *testing.T) {
	b := newCodexBench(t, "settings")
	c := b.chat(serveTestHost(t, diffTestRepo(t)), HostLaunch{ID: "own", Settings: []string{"approval=never"}})
	c.over("ACP 2.17.0")
	c.until("the line", func() bool { return strings.Contains(c.transcriptText(), `approval_policy="never" does not exist`) })
	if start := strings.Join(b.wrote("start"), "\n"); !strings.Contains(start, "on-request") || strings.Contains(start, "never") {
		t.Errorf("started with %s", start)
	}
}

// A choice of read-only that an earlier version kept as a launch setting is in
// force over the adapter.
func TestReadOnlyOfAnEarlierConversationHolds(t *testing.T) {
	b := newCodexBench(t, "settings", "settings")
	root := diffTestRepo(t)
	first := serveTestHost(t, root)
	c := b.chat(first, HostLaunch{ID: "own"})
	if err := chattransport.Configure(t.Context(), c.Driver(), chattransport.Choice{Option: chattransport.OptionMode, Value: "read-only"}); err != nil {
		t.Fatal(err)
	}
	c.send("one", "question one")
	c.ends("one")
	kept := first.Sessions().known["own"]
	kept.Connection = connectionDirect
	if err := first.Sessions().note(t.Context(), kept); err != nil {
		t.Fatal(err)
	}
	first.end()
	c = b.chat(serveTestHost(t, root), HostLaunch{ID: "own"})
	c.over("ACP 2.17.0")
	c.until("the mode", func() bool { return c.State().Facts.Mode.Current == "read-only" })
}
