package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/hostlog"
)

// bridgeBench has a stand-in for each of the two connections of Claude, and for
// the place where the adapters come from.
type bridgeBench struct {
	t               *testing.T
	adapter, direct *sessiontest.Provider

	mu       sync.Mutex
	newest   *hostChatDriver
	wanted   bool
	versions []string // what the source gives out, the newest first
	problem  error
	convert  error
	open     error // of the adapter's driver, once
	build    error
	shares   bool
	given    HostLaunch
	wish     ACPAdapterWish
	started  chattransport.Session // of the adapter
	last     func()                // what the adapter says when it is ended
	did      []string
}

func newBridgeBench(t *testing.T) *bridgeBench {
	t.Helper()
	hostTestHome(t)
	b := &bridgeBench{t: t, adapter: sessiontest.NewProvider(allAbilities), direct: sessiontest.NewProvider(allAbilities),
		wanted: true, versions: []string{"2.18.0", "2.17.0"}}
	t.Cleanup(SetHostDriverForTest(func(string) chattransport.DriverFactory { return b.driver(b.direct) }))
	t.Cleanup(SetACPAdapters(b))
	b.register()
	return b
}

func (b *bridgeBench) register() {
	before, had := hostBridges["claude"]
	registerHostBridge("claude", hostBridge{sharesSessions: b.shares, anyVersion: func(err error) bool { return errors.Is(err, errCompany) }, convert: func(l HostLaunch) (bridgedLaunch, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.given = l
		made := bridgedLaunch{Open: b.openAdapter, Env: []string{"FROM=launch"}, OwnTools: []string{"mcp__marshal__plan"}}
		if l.Model != "" {
			made.Choices = []chattransport.Choice{{Option: chattransport.OptionModel, Value: l.Model}}
		}
		return made, b.convert
	}})
	b.t.Cleanup(func() {
		if delete(hostBridges, "claude"); had {
			hostBridges["claude"] = before
		}
	})
}

func (b *bridgeBench) driver(p *sessiontest.Provider) chattransport.DriverFactory {
	return func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
		d := &hostChatDriver{Driver: p.Driver(o), script: p, sent: map[string][]chattransport.Attachment{}}
		b.mu.Lock()
		b.newest = d
		b.mu.Unlock()
		return d, nil
	}
}

var errCompany = errors.New("the company decides")

// adapterDriver fails to start in the way the bench says.
type adapterDriver struct {
	*hostChatDriver
	b *bridgeBench
}

func (d adapterDriver) Start(ctx context.Context, s chattransport.Session) error {
	d.b.mu.Lock()
	fails := d.b.open
	d.b.started, d.b.open = s, nil
	d.b.mu.Unlock()
	if fails != nil {
		return fails
	}
	err := d.hostChatDriver.Start(ctx, s)
	if err == nil && d.b.given.Model != "" {
		models := chattransport.ModelFacts{Current: "small", List: []chattransport.ModelOption{{ID: "small"}, {ID: "large"}}}
		d.Report(chattransport.Facts{Model: models})
	}
	return err
}

func (d adapterDriver) Close() error {
	d.b.mu.Lock()
	last := d.b.last
	d.b.last = nil
	d.b.mu.Unlock()
	if last != nil {
		last()
	}
	return d.hostChatDriver.Close()
}

func (b *bridgeBench) openAdapter(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	if b.build != nil {
		return nil, b.build
	}
	d, err := b.driver(b.adapter)(o)
	return adapterDriver{d.(*hostChatDriver), b}, err
}

func (b *bridgeBench) Wanted(string) bool { return b.wanted }

func (b *bridgeBench) Adapter(_ context.Context, provider string, wish ACPAdapterWish) (*ACPAdapter, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.wish = wish
	if b.problem != nil {
		return nil, b.problem
	}
	version := b.versions[0]
	did := func(what string) func() {
		return func() { b.mu.Lock(); defer b.mu.Unlock(); b.did = append(b.did, what+" "+version) }
	}
	return &ACPAdapter{Version: version, Binary: "/bin/node", Command: []string{"index.js"}, Env: []string{"CLI=" + wish.CLI},
		Opened: did("opened"), TurnDone: did("done"), Close: did("closed"),
		Failed: func(error) string {
			did("failed")()
			b.mu.Lock()
			defer b.mu.Unlock()
			if len(b.versions) == 1 {
				return ""
			}
			b.versions = b.versions[1:]
			return "Claude Code adapter " + version + " did not start. Marshal went back to " + b.versions[0] + "."
		},
		TurnCrashed: func() string { did("crashed")(); return "Claude Code adapter " + version + " is not used again." }}, nil
}

func (b *bridgeBench) done() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Join(b.did, ", ")
}

func (b *bridgeBench) current() *hostChatDriver {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.newest
}

func (b *bridgeBench) launch(h *servedHost, l HostLaunch) (*carriedChat, error) {
	l.Role, l.Provider, l.Binary = HostRoleSession, "claude", "/bin/claude"
	session, err := h.Sessions().Launch(b.t.Context(), l)
	if err != nil {
		return nil, err
	}
	return &carriedChat{hostChat: &hostChat{HostSession: session, t: b.t, host: h, driver: b.current()}}, nil
}

func (b *bridgeBench) chat(h *servedHost, l HostLaunch) *carriedChat {
	b.t.Helper()
	c, err := b.launch(h, l)
	if err != nil {
		b.t.Fatal(err)
	}
	return c
}

// notes are the lines about the connection, as the owner reads them.
func (c *carriedChat) notes(want ...string) {
	c.t.Helper()
	var got []string
	c.until("notes "+strings.Join(want, "|"), func() bool {
		got = nil
		page, err := ReadSessionTranscript(c.t.Context(), c.journal, hostlog.TranscriptCursor{Session: c.ID()}, 900)
		if err != nil {
			c.t.Fatal(err)
		}
		for _, r := range page.Records {
			if r.Note == control.NoteWarning {
				got = append(got, string(r.Detail))
			}
		}
		return len(got) >= len(want)
	})
	if !slices.Equal(got, want) {
		c.t.Errorf("the owner reads\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// arrived is the owner's word about a message that a crash cut off.
func (c *carriedChat) arrived(id string) {
	c.t.Helper()
	if err := c.Arrived(c.t.Context(), id); err != nil {
		c.t.Fatal(err)
	}
}

func (c *carriedChat) over(connection string) {
	c.t.Helper()
	if got := c.State().Conversation.Connection; got != connection {
		c.t.Errorf("the connection is %q, want %q", got, connection)
	}
}

// An adapter that never answers is given up, and the owner's own stop is not.
func TestAdapterThatHangs(t *testing.T) {
	newDriver := func(b *bridgeBench) *bridgedDriver {
		b.versions = []string{"2.17.0"}
		b.adapter.Fail(sessiontest.StepStart, sessiontest.Silent)
		return newBridgedDriver(HostLaunch{Provider: "claude"}, hostBridges["claude"], b, b.driver(b.direct), chattransport.DriverOptions{})
	}
	t.Run("given up", func(t *testing.T) {
		b := newBridgeBench(t)
		d := newDriver(b)
		d.openTime = 50 * time.Millisecond
		direct := map[bool]int{true: 1}[directConnections]
		if err := d.Start(t.Context(), chattransport.Session{}); (err == nil) != directConnections || len(b.direct.Launches()) != direct {
			t.Errorf("%v; Marshal's own connection started %d times", err, len(b.direct.Launches()))
		}
		_ = d.Close()
	})
	t.Run("stopped", func(t *testing.T) {
		b := newBridgeBench(t)
		d := newDriver(b)
		ended := make(chan error, 1)
		go func() { ended <- d.Start(t.Context(), chattransport.Session{}) }()
		for b.current() == nil {
			time.Sleep(time.Millisecond)
		}
		_ = d.Close()
		if err := <-ended; err == nil || len(b.direct.Launches()) != 0 {
			t.Errorf("%v; Marshal's own connection started %d times", err, len(b.direct.Launches()))
		}
		if _, open := <-d.Events(); open {
			t.Error("the stream goes on after Close")
		}
	})
}

// What the client gave reaches the converter unchanged, and the adapter gets its
// own program, the environment and the launch's model.
func TestLaunchOverTheAdapter(t *testing.T) {
	b := newBridgeBench(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := b.chat(h, HostLaunch{ID: "own", Model: "large", Args: []string{"--verbose"}, Env: []string{"A=b"}})
	if b.given.Model != "large" || !slices.Equal(b.given.Args, []string{"--verbose"}) || !slices.Equal(b.given.Env, []string{"A=b"}) {
		t.Errorf("the converter got %q with %q and the model %q", b.given.Args, b.given.Env, b.given.Model)
	}
	s := b.started
	if s.Binary != "/bin/node" || !slices.Equal(s.Args, []string{"index.js"}) || !slices.Equal(s.Env, []string{"FROM=launch", "CLI=/bin/claude"}) || s.Dir != h.runtime.ProjectRoot() {
		t.Errorf("the adapter was started as %+v", s)
	}
	if b.wish.NoDownload != (hostEdition() == hostEditionGoverned) {
		t.Errorf("a download without a question: %v", !b.wish.NoDownload)
	}
	hosted := chat.HostSession.driver.(*hostedDriver)
	if got := hosted.present(1).Model.Current; got != "large" {
		t.Errorf("the adapter uses the model %q", got)
	}
	ask := chattransport.Observation{Ask: &chattransport.PermissionAsk{ToolName: "mcp__marshal__plan"}}
	rules := hosted.rules
	rules.ownTools = hosted.bridged().ownTools()
	if !rules.rule(ask).allow {
		t.Error("Marshal's own tool asks the owner")
	}
}

// Only conversations of the owner's own have a bridge, and without a converter
// or a source of adapters there is none at all.
func TestWhereABridgeIs(t *testing.T) {
	for key, cell := range hostCells {
		if want := key.role == HostRoleSession && (key.provider == "claude" || key.provider == "codex") ||
			codexMarshalOverACP && key == (hostCellKey{hostEditionDefault, HostRoleMarshal, "codex"}) ||
			claudeMarshalOverACP && key == (hostCellKey{hostEditionDefault, HostRoleMarshal, "claude"}); cell.bridge != want {
			t.Errorf("%+v has a bridge: %v", key, cell.bridge)
		}
	}
	plain := func(b *bridgeBench) {
		chat := b.chat(serveTestHost(t, diffTestRepo(t)), HostLaunch{ID: "own"})
		if chat.HostSession.driver.(*hostedDriver).bridged() != nil || len(b.direct.Launches()) != 1 {
			t.Error("the conversation does not have its present driver")
		}
		chat.over("")
	}
	b := newBridgeBench(t)
	delete(hostBridges, "claude")
	plain(b)
	if directConnections {
		b = newBridgeBench(t)
		defer SetACPAdapters(nil)()
		plain(b)
	}
}

// A process that ended is started again on the same connection, with the next
// number and the provider's session.
func TestResumeOverTheAdapter(t *testing.T) {
	b := newBridgeBench(t)
	chat := b.chat(serveTestHost(t, diffTestRepo(t)), HostLaunch{ID: "own"})
	chat.talk("one", "question one", "answer one")
	chat.send("two", "question two")
	chat.received("two")
	chat.driver.Say("part of answer two")
	b.adapter.Fail(sessiontest.StepOutput, sessiontest.Crash)
	chat.driver.Say("lost")
	chat.until("the end of the process", func() bool { return !chat.State().Running })
	chat.notes("Claude Code adapter 2.18.0 is not used again.")
	chat.arrived("two")

	chat.send("three", "question three")
	chat.received("three")
	chat.driver = b.current()
	if got := chat.answered("three", "answer three"); got != "question three" {
		t.Errorf("the provider was told %q", got)
	}
	if got := b.adapter.Launches(); !slices.Equal(got, []string{"", "fake-session-1"}) || len(b.direct.Launches()) != 0 {
		t.Errorf("the adapter started as %q", got)
	}
	if g := chat.State().Conversation.Generation; g != 2 {
		t.Errorf("the second process has the number %d", g)
	}
	if got, want := b.done(), "opened 2.18.0, done 2.18.0, crashed 2.18.0, closed 2.18.0, opened 2.18.0, done 2.18.0"; got != want {
		t.Errorf("the source was told\n%s\nwant\n%s", got, want)
	}
}

// bridgeControl plays the provider behind whichever driver is the newest.
type bridgeControl struct {
	b      *bridgeBench
	script *sessiontest.Provider
}

func (c bridgeControl) hosted() hostedControl { return hostedControl{c.b.current().Driver, c.script} }

// A crash at the start of the adapter is no end: the other connection starts.
func (c bridgeControl) CrashAt(step sessiontest.Step) {
	c.script.Fail(step, sessiontest.Crash)
	if step == sessiontest.StepStart && c.script != c.b.direct {
		c.b.direct.Fail(step, sessiontest.Crash)
	}
}
func (c bridgeControl) Say(text string) { c.hosted().Say(text) }
func (c bridgeControl) Ask(call string) <-chan chattransport.Decision {
	return c.hosted().Ask(call)
}
func (c bridgeControl) Finish()                      { c.hosted().Finish() }
func (c bridgeControl) FinishUsing(tokens, ms int64) { c.hosted().FinishUsing(tokens, ms) }
func (c bridgeControl) TakeBack()                    { c.hosted().TakeBack() }

// An adapter's process ends before the next one starts, and speaks until then.
func (c bridgeControl) Late(text string) {
	if d := c.b.current(); c.b.wanted {
		c.b.last = func() { d.Say(text); d.Finish() }
		return
	}
	c.hosted().Late(text)
}

func (c bridgeControl) LateFacts(f chattransport.Facts) {
	if d := c.b.current(); c.b.wanted {
		c.b.last = func() { d.Report(f) }
		return
	}
	c.hosted().LateFacts(f)
}

func (c bridgeControl) Report(f chattransport.Facts) { c.hosted().Report(f) }
func (c bridgeControl) Launches() []string           { return c.script.Launches() }
func (c bridgeControl) Received() []string           { return hostedControl{nil, c.script}.Received() }

func TestBridgedDriverConforms(t *testing.T) {
	for _, over := range []string{connectionDirect, connectionACP} {
		if over == connectionDirect && !directConnections {
			continue
		}
		t.Run(over, func(t *testing.T) {
			sessiontest.Run(t, func(t *testing.T, generation uint64) sessiontest.Subject {
				b := newBridgeBench(t)
				b.wanted = over == connectionACP
				b.versions = []string{"2.17.0"}
				script := b.direct
				if b.wanted {
					script = b.adapter
				}
				d := newBridgedDriver(HostLaunch{Provider: "claude"}, hostBridges["claude"], b, b.driver(b.direct), chattransport.DriverOptions{Generation: generation})
				if b.wanted {
					d.host = &HostSession{conversation: HostConversation{Connection: "ACP 2.17.0"}}
				}
				return sessiontest.Subject{Driver: d, Control: bridgeControl{b, script}}
			})
		})
	}
}

// The words with which an adapter refuses a turn at a limit, see acp.Limits.
func TestLimitOfAnAdapterIsKnown(t *testing.T) {
	if !NamesProviderLimit("usage limit reached: Quota exceeded (-32003)") {
		t.Error("a conversation would not wait for the limit")
	}
}
