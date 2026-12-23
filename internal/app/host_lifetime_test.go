package app

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
	"github.com/google/uuid"
)

// lifetimeTestBoard counts its browsers when open is set.
type lifetimeTestBoard struct {
	done  chan struct{}
	told  *[]string
	links int
}

func (*lifetimeTestBoard) Link() (string, error) { return "http://127.0.0.1/?t=x", nil }
func (*lifetimeTestBoard) LinkReused() bool      { return false }
func (b *lifetimeTestBoard) CommandFailure(u *CommandFailureUpdate) CommandFailureState {
	if u != nil {
		*b.told = append(*b.told, u.Text)
	}
	return CommandFailureState{}
}
func (b *lifetimeTestBoard) Done() <-chan struct{} { return b.done }
func (*lifetimeTestBoard) Close()                  {}

type countingTestBoard struct {
	*lifetimeTestBoard
	open int
	err  error
}

func (b *countingTestBoard) OpenBrowsers() (int, error) { return b.open, b.err }

// servedHost is a host as `marshal serve` runs it, with a clock of the test.
type servedHost struct {
	*ExecutionHost
	t     *testing.T
	life  *hostLifetime
	board *lifetimeBoard
	owner context.Context
	told  []string
	stop  context.CancelFunc
	done  chan error
	once  sync.Once

	clock sync.Mutex
	time  time.Time
}

// hostTestHome gives the hosts of a test their own user folder. It is short
// because it holds sockets.
func hostTestHome(t *testing.T) {
	t.Helper()
	home, err := os.MkdirTemp("", "hl-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
}

func serveTestHost(t *testing.T, root string) *servedHost {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	h := &servedHost{t: t, stop: cancel, done: make(chan error, 1), time: time.Now()}
	ready := make(chan HostBoard, 1)
	go func() {
		h.done <- ServeHost(ctx, root, HostAdapters{
			StartBoard: func(_ context.Context, _ *Runtime, host *ExecutionHost) (HostBoard, error) {
				h.ExecutionHost = host
				return &lifetimeTestBoard{done: make(chan struct{}), told: &h.told}, nil
			},
			ServeRuntime: func(ctx context.Context, _ *Runtime, _ string) error { <-ctx.Done(); return nil },
			ServeOperator: func(ctx context.Context, _ *Runtime, _ *ExecutionHost, _ *workerlaunch.Credential, board HostBoard, _ string) error {
				ready <- board
				<-ctx.Done()
				return nil
			},
		})
	}()
	select {
	case board := <-ready:
		h.board = board.(*lifetimeBoard)
	case err := <-h.done:
		t.Fatalf("the host ended at once: %v", err)
	case <-time.After(time.Minute):
		t.Fatal("the host does not start")
	}
	t.Cleanup(func() { h.end() })
	h.life = hostLifetimeOf(h.ExecutionHost)
	h.life.mu.Lock()
	h.life.now, h.life.looked = h.now, h.now()
	h.life.mu.Unlock()
	local, err := h.runtime.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	h.owner = local.Context(t.Context())
	return h
}

func (h *servedHost) now() time.Time {
	h.clock.Lock()
	defer h.clock.Unlock()
	return h.time
}

// pass lets the time pass in the host's own steps, and reports whether the host
// decided to end.
func (h *servedHost) pass(d time.Duration) bool {
	h.t.Helper()
	for ; d > 0; d -= hostLifetimeEvery {
		h.jump(hostLifetimeEvery)
		if h.life.look(h.t.Context()) {
			return true
		}
	}
	return false
}

func (h *servedHost) jump(d time.Duration) {
	h.clock.Lock()
	h.time = h.time.Add(d)
	h.clock.Unlock()
}

// end stops the host like a signal does.
func (h *servedHost) end() {
	h.stop()
	h.returned()
}

func (h *servedHost) returned() {
	h.t.Helper()
	select {
	case err := <-h.done: // nil again once it was closed
		if err != nil {
			h.t.Errorf("the host ended with: %v", err)
		}
		h.once.Do(func() { close(h.done) })
	case <-time.After(time.Minute):
		h.t.Fatal("the host does not end")
	}
}

func (h *servedHost) operation(session string, op control.SessionOperation) (control.SessionReply, error) {
	return h.SessionOperation(h.owner, control.SessionCommand{RequestID: "r-" + op.Name() + uuid.NewString(), ProjectID: h.runtime.ProjectIdentity(), Session: session, Operation: op})
}

func TestHostStartedByATerminalEndsWhenIdle(t *testing.T) {
	hostTestHome(t)
	t.Setenv(HostStartedByClientEnv, "1")
	root := diffTestRepo(t)
	h := serveTestHost(t, root)
	if value, set := os.LookupEnv(HostStartedByClientEnv); set {
		t.Errorf("programs of the host inherit the mark %q", value)
	}
	events, err := h.Subscribe(t.Context(), control.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	if why := h.StaysFor(t.Context()); len(why) != 0 {
		t.Fatalf("a host that does nothing stays for %q", why)
	}
	if h.pass(hostIdleExit - 2*hostLifetimeEvery) {
		t.Fatal("the host ended too early")
	}
	if !h.pass(3 * hostLifetimeEvery) {
		t.Fatalf("the host stays: %q", h.StaysFor(t.Context()))
	}
	if h.Phase() != HostLeaving {
		t.Errorf("phase is %q", h.Phase())
	}
	h.returned()
	announced := false
	for event := range events.Events() {
		announced = announced || event.TargetID == HostLifetimeActivity
	}
	if !announced {
		t.Error("the end was not announced")
	}
	if _, err := os.Stat(statepath.Path(root, hostlog.FileName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a project without conversations got a journal: %v", err)
	}
	if hostLifetimeOf(h.ExecutionHost) != nil {
		t.Error("the ended host is still kept")
	}
	if os.Getenv(HostStartedByClientEnv) != "1" {
		t.Error("the mark did not come back for a host that replaces its program")
	}
}

func TestExplicitHostNeverEndsByItself(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	if h.pass(time.Hour) || h.Phase() != HostServing {
		t.Fatalf("the host ended by itself, phase %q", h.Phase())
	}
	// It ends when it is asked to.
	if err := h.Drain(); err != nil {
		t.Fatal(err)
	}
	if !h.pass(hostLifetimeEvery) {
		t.Fatal("an idle host does not end after Drain")
	}
	h.returned()
}

func TestSleepIsNotIdleTime(t *testing.T) {
	hostTestHome(t)
	t.Setenv(HostStartedByClientEnv, "1")
	h := serveTestHost(t, diffTestRepo(t))
	if _, err := h.operation("", control.ClientJoined{Client: "terminal-1", Kind: control.ClientTerminal}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		h.jump(8 * time.Hour)
		if h.life.look(t.Context()) {
			t.Fatal("the host ended because the computer slept")
		}
	}
	if busy, _ := h.life.connected(t.Context()); !busy {
		t.Error("the terminal lost its lease while the computer slept")
	}
	h.jump(-time.Hour) // the clock was set back
	if h.life.look(t.Context()) {
		t.Error("the host ended because the clock was set")
	}
}

// Each single reason keeps the host, and so does one that cannot be read.
func TestEachReasonAloneKeepsTheHost(t *testing.T) {
	hostTestHome(t)
	t.Setenv(HostStartedByClientEnv, "1")
	h := serveTestHost(t, diffTestRepo(t))
	h.life.mu.Lock()
	real := h.life.reasons
	h.life.mu.Unlock()
	if len(real) != 6 {
		t.Fatalf("%d reasons", len(real))
	}
	l := newHostLifetime(h.ExecutionHost, h.life.sessions, true)
	l.now = h.now
	l.phase = HostServing
	step := func(d time.Duration) bool {
		for ; d > 0; d -= hostLifetimeEvery {
			h.jump(hostLifetimeEvery)
			if l.look(t.Context()) {
				return true
			}
		}
		return false
	}
	for i := range real {
		for _, unread := range []error{nil, errors.New("unreadable")} {
			l.reasons = nil
			for j, reason := range real {
				l.reasons = append(l.reasons, hostStayReason{reason.name, func(context.Context) (bool, error) {
					if i != j {
						return false, nil
					}
					return unread == nil, unread
				}})
			}
			if step(2*hostIdleExit) || l.phase != HostServing {
				t.Fatalf("%q (error %v) does not keep the host", real[i].name, unread)
			}
		}
	}
	l.reasons = nil
	if !step(hostIdleExit + 2*hostLifetimeEvery) {
		t.Fatal("without a reason the host stays")
	}
}

// What really happens in a host is found as the reason it is.
func TestHostKnowsWhatKeepsIt(t *testing.T) {
	hostTestHome(t)
	t.Setenv(HostStartedByClientEnv, "1")
	h := serveTestHost(t, diffTestRepo(t))
	chat := startHostChat(t, h, "chat", chattransport.Capabilities{Resume: true, Interrupt: true, Permissions: true})
	const connected, working, waits, decision, limit, board = 0, 1, 2, 3, 4, 5
	run := func(state marshal.RunState, pause *marshal.Pause) func() {
		settings := marshal.Settings{}
		if err := settings.Validate(); err != nil {
			settings = marshal.DefaultSettings()
		}
		value := marshal.Run{PlanID: "plan", PlanVersion: 1, State: state, Settings: settings, Pause: pause}
		store, project := h.runtime.Store(), h.runtime.ProjectID()
		id := "run-" + string(state) + uuid.NewString()
		revision, err := store.SetMarshalRun(t.Context(), project, id, value, 0)
		if err != nil {
			t.Fatal(err)
		}
		return func() {
			value.State, value.Pause = marshal.Closed, nil
			if _, err := store.SetMarshalRun(t.Context(), project, id, value, revision); err != nil {
				t.Fatal(err)
			}
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	free := func(when string) {
		t.Helper()
		why := h.StaysFor(t.Context())
		for deadline := time.Now().Add(30 * time.Second); len(why) != 0; why = h.StaysFor(t.Context()) {
			if time.Now().After(deadline) {
				t.Fatalf("%s the host stays for %q", when, why)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	for _, test := range []struct {
		name  string
		start func() (over func())
		want  []int
	}{
		{"an open request", h.ClientRequest, []int{connected}},
		{"a joined terminal", func() func() {
			_, err := h.operation("", control.ClientJoined{Client: "terminal-1", Kind: control.ClientTerminal})
			must(err)
			return func() { _, err := h.operation("", control.ClientLeft{Client: "terminal-1"}); must(err) }
		}, []int{connected}},
		{"a running execution", func() func() {
			h.mu.Lock()
			h.executions["x"] = &hostExecution{state: control.MarshalExecutionState{Running: true}, cancel: func() {}}
			h.mu.Unlock()
			return func() { h.mu.Lock(); delete(h.executions, "x"); h.mu.Unlock() }
		}, []int{working}},
		{"a worker", func() func() {
			n := h.nativeTransport
			n.mu.Lock()
			n.tasks["task"] = &nativeTask{}
			n.mu.Unlock()
			return func() { n.mu.Lock(); delete(n.tasks, "task"); n.mu.Unlock() }
		}, []int{working}},
		{"a run between two steps", func() func() { return run(marshal.Dispatching, nil) }, []int{working}},
		{"a run that waits for the owner", func() func() { return run(marshal.AwaitingUser, nil) }, []int{decision}},
		{"a plan that waits for approval", func() func() { return run(marshal.Drafting, nil) }, []int{decision}},
		{"a wait for a limit", func() func() {
			return run(marshal.Dispatching, &marshal.Pause{Reason: "limit", Until: time.Now().Add(time.Hour)})
		}, []int{working, limit}},
		{"a turn", func() func() {
			chat.say("turn")
			chat.received("turn")
			return func() { chat.driver.Finish(); chat.idle() }
		}, []int{waits}},
		{"a held message", func() func() {
			chat.say("first")
			chat.received("first")
			chat.say("held")
			must(chat.Stop(t.Context()))
			chat.idle()
			return func() {
				open := chat.open()
				if len(open) != 1 || !open[0].Held {
					t.Fatalf("waiting: %+v", open)
				}
				_, err := chat.Queue().Remove(t.Context(), open[0].ID, open[0].Revision)
				must(err)
			}
		}, []int{waits}},
		{"a permission request", func() func() {
			chat.say("asks")
			chat.received("asks")
			chat.driver.Ask("call")
			ask := chat.ask()
			return func() {
				must(chat.Decide(h.owner, HostAnswer{ID: ask.Decision.ID, Allow: true}))
				chat.driver.Finish()
				chat.idle()
			}
		}, []int{waits, decision}},
		{"a question of Marshal", func() func() {
			revision, tree, err := h.Sessions().PresentWork(t.Context())
			must(err)
			_, err = h.Sessions().Decisions().AskOwner(t.Context(), SessionDecisionRequest{ID: "q", Session: "chat", Revision: revision, Tree: tree,
				Subject: []byte("plan"), Question: "Start this plan?", Choices: []string{"approve", "reject"}})
			must(err)
			return func() { _, err := h.Sessions().Decisions().Withdraw(t.Context(), "q"); must(err) }
		}, []int{decision}},
		{"a Board link", func() func() {
			_, err := h.board.Link()
			must(err)
			return func() { h.board.HostBoard = &countingTestBoard{h.board.HostBoard.(*lifetimeTestBoard), 0, nil} }
		}, []int{board}},
		{"a browser", func() func() {
			b := h.board.HostBoard.(*countingTestBoard)
			b.open = 1
			return func() { b.open = 0 }
		}, []int{board}},
		{"a Board that cannot tell", func() func() {
			b := h.board.HostBoard.(*countingTestBoard)
			b.err = errors.New("no")
			return func() { b.err = nil }
		}, []int{board}},
	} {
		// The start of the chat, and what the case before left, can still be on
		// their way.
		free("before " + test.name)
		over := test.start()
		why := h.StaysFor(t.Context())
		if len(why) != len(test.want) {
			t.Errorf("%s: %q", test.name, why)
		}
		for i, at := range test.want {
			if i < len(why) && !strings.HasPrefix(why[i], h.life.reasons[at].name) {
				t.Errorf("%s: %q, want %q", test.name, why[i], h.life.reasons[at].name)
			}
		}
		over()
	}
	free("at the end")
	if !h.pass(hostIdleExit + 2*hostLifetimeEvery) {
		t.Fatal("the host does not end")
	}
	h.returned()
}

func TestClientLease(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	join := func() {
		t.Helper()
		reply, err := h.operation("", control.ClientJoined{Client: "terminal-1", Kind: control.ClientTerminal})
		if err != nil || reply.Lease == nil || !reply.Lease.RenewBefore.After(h.now()) {
			t.Fatalf("%+v %v", reply, err)
		}
	}
	here := func() bool { busy, _ := h.life.connected(t.Context()); return busy }
	join()
	h.pass(hostClientLease - 2*hostLifetimeEvery)
	join() // renewed
	h.pass(hostClientLease - 2*hostLifetimeEvery)
	if !here() {
		t.Fatal("a renewed lease ended")
	}
	h.pass(3 * hostLifetimeEvery)
	if here() {
		t.Fatal("a terminal that died is still counted")
	}
	// A host that ends with its terminal has no leases.
	alone, owner := sessionOperationHost(t)
	command := control.SessionCommand{RequestID: "r", ProjectID: alone.runtime.ProjectIdentity(), Operation: control.ClientJoined{Client: "terminal-1", Kind: control.ClientTerminal}}
	if _, err := alone.SessionOperation(owner, command); !errors.Is(err, model.ErrUnavailable) {
		t.Errorf("join: %v", err)
	}
	if err := alone.Drain(); !errors.Is(err, model.ErrUnavailable) || alone.Phase() != HostServing || alone.Sessions() != nil {
		t.Errorf("drain: %v, phase %q", err, alone.Phase())
	}
	alone.ClientRequest()()
}

// While a host drains, the turn goes on to its end, its request can be answered,
// and a new message waits for the next host. A client that comes after the last
// moment gets that next host.
func TestDrainingFinishesAndHandsOver(t *testing.T) {
	hostTestHome(t)
	root := diffTestRepo(t)
	h := serveTestHost(t, root)
	chat := startHostChat(t, h, "chat", chattransport.Capabilities{Resume: true, Permissions: true})
	chat.say("one")
	chat.received("one")
	answer := chat.driver.Ask("call")
	ask := chat.ask()
	if err := h.Drain(); err != nil {
		t.Fatal(err)
	}
	if h.pass(time.Hour) || h.Phase() != HostDraining {
		t.Fatalf("the host left a running turn, phase %q", h.Phase())
	}
	if _, err := h.operation("", control.ClientJoined{Client: "terminal-2", Kind: control.ClientTerminal}); err != nil {
		t.Errorf("a terminal cannot follow the end: %v", err)
	}
	chat.say("two")
	if err := chat.Decide(h.owner, HostAnswer{ID: ask.Decision.ID, Allow: true}); err != nil {
		t.Fatal(err)
	}
	if got := <-answer; !got.Allow {
		t.Fatalf("the provider got %+v", got)
	}
	if _, err := h.Sessions().Open(t.Context(), HostSessionStart{Provider: "fake", Driver: chat.driver.factory()}); !errors.Is(err, model.ErrUnavailable) {
		t.Errorf("a draining host starts a conversation: %v", err)
	}
	chat.driver.Finish()
	chat.idle()
	if !h.pass(2 * hostLifetimeEvery) {
		t.Fatal("the host does not end after its last turn")
	}
	if _, err := h.life.join("terminal-3"); !errors.Is(err, model.ErrUnavailable) {
		t.Errorf("joined a host that is leaving: %v", err)
	}
	h.returned()
	chat.receivedAre("one")

	next := serveTestHost(t, root)
	if next.Phase() != HostServing {
		t.Fatalf("the next host is %q", next.Phase())
	}
	if why := next.StaysFor(t.Context()); !slices.Equal(why, []string{next.life.reasons[2].name}) {
		t.Errorf("the next host stays for %q", why)
	}
	again := chat.reopen(next)
	again.received("two")
	again.receivedAre("one", "two")
	if launches := again.driver.script.Launches(); !slices.Equal(launches, []string{"", chat.State().Conversation.ProviderSession}) {
		t.Errorf("launches: %q", launches)
	}
	if generation := again.State().Conversation.Generation; generation != 2 {
		t.Errorf("generation %d", generation)
	}
}

func TestHostNoticesReachTheBoard(t *testing.T) {
	hostTestHome(t)
	root := diffTestRepo(t)
	if _, err := Bootstrap(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statepath.Path(root, hostlog.FileName), []byte("this is no journal, and Marshal must not replace it"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := serveTestHost(t, root)
	if len(h.told) != 1 || !strings.Contains(h.told[0], "conversations") || strings.Contains(h.told[0], root) {
		t.Errorf("the owner reads %q", h.told)
	}
	if _, err := h.Sessions().Open(t.Context(), HostSessionStart{Provider: "fake", Driver: newHostChatDriver(chattransport.Capabilities{}).factory()}); err == nil {
		t.Error("a conversation started without a journal")
	}
	// What cannot be read counts as work.
	if why := h.StaysFor(t.Context()); len(why) != 2 {
		t.Errorf("the host stays for %q", why)
	}
	if data, err := os.ReadFile(statepath.Path(root, hostlog.FileName)); err != nil || !strings.HasPrefix(string(data), "this is no journal") {
		t.Errorf("the unreadable journal was changed: %v", err)
	}
}
