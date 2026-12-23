package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

// HostStartedByClientEnv is set to "1" for a host that a terminal started
// because it needed one. Only such a host ends by itself. The host removes the
// variable, so that no program below it inherits it.
const HostStartedByClientEnv = "MARSHAL_HOST_STARTED_BY_CLIENT"

// HostLifetimeActivity is the target of the live event that announces a change
// of HostPhase.
const HostLifetimeActivity = "host"

const (
	// hostIdleExit is how long nothing at all may happen before a host that was
	// started by a terminal ends.
	hostIdleExit = 5 * time.Minute
	// hostLifetimeEvery is how often the host looks at itself.
	hostLifetimeEvery = 2 * time.Second
	// A client renews its lease in half of its time.
	hostClientLease = 90 * time.Second
)

// HostPhase says whether the host takes on new work.
type HostPhase string

const (
	HostServing HostPhase = "serving"
	// HostDraining finishes what runs. Approvals can still be answered, and a
	// new message is saved for the next host.
	HostDraining HostPhase = "draining"
	// HostLeaving is past the point where a client can still join. It has to
	// wait until this host has ended, and then gets a new one.
	HostLeaving HostPhase = "leaving"
)

// HostBrowsers is a HostBoard that knows how many browsers have it open. As long
// as a Board does not know that, every link it gave out counts as an open one.
type HostBrowsers interface{ OpenBrowsers() (int, error) }

// hostParts holds what belongs to a running host beside its execution: the
// lifetime and the conversations. ServeHost adds and removes them.
var hostParts sync.Map // *ExecutionHost to *hostLifetime

func hostLifetimeOf(h *ExecutionHost) *hostLifetime {
	if value, ok := hostParts.Load(h); ok {
		return value.(*hostLifetime)
	}
	return nil
}

// hostLifetime knows who uses the host and decides when it may end.
type hostLifetime struct {
	host     *ExecutionHost
	sessions *HostSessions
	board    HostBrowsers // set before run
	byClient bool         // started by a terminal, so it ends when idle
	now      func() time.Time
	reasons  []hostStayReason

	mu    sync.Mutex
	phase HostPhase
	// ordered says that somebody asked this host to end. It does not serve again.
	ordered bool
	// awake counts the time in which this computer was not asleep, as far as
	// the host saw it. Leases and the idle time are measured with it.
	awake    time.Duration
	looked   time.Time
	idleFrom time.Duration
	clients  map[control.Ref]time.Duration // the end of each lease
	requests int                           // open requests of clients
	activity uint64                        // counts requests, joins and leaves
	seen     uint64                        // activity at the last look
}

// hostStayReason is one entry of the list of reasons to stay. An error counts
// as a reason: only what is known to be idle lets the host end.
type hostStayReason struct {
	name string
	busy func(context.Context) (bool, error)
}

func newHostLifetime(h *ExecutionHost, sessions *HostSessions, byClient bool) *hostLifetime {
	l := &hostLifetime{host: h, sessions: sessions, byClient: byClient, now: time.Now,
		phase: HostServing, clients: map[control.Ref]time.Duration{}}
	l.reasons = []hostStayReason{
		{"a terminal or browser is connected", l.connected},
		{"work is running", l.working},
		{"a message waits or may not have arrived", sessions.unsettled},
		{"a decision waits for you", l.deciding},
		{"work waits for a provider's limit", l.limited},
		{"the Web Board may be open", l.browsing},
	}
	return l
}

// Phase says whether this host takes on new work. A host that ends together
// with its terminal always does.
func (h *ExecutionHost) Phase() HostPhase {
	l := hostLifetimeOf(h)
	if l == nil {
		return HostServing
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.phase
}

// StaysFor lists why the host does not end by itself now, in words for the
// owner. What cannot be read is listed too. An empty list means that it is
// idle.
func (h *ExecutionHost) StaysFor(ctx context.Context) []string {
	if l := hostLifetimeOf(h); l != nil {
		return l.staysFor(ctx)
	}
	return nil
}

// Drain makes the host finish and end. Running turns and workers go on to their
// end, approvals can be answered, and new messages are saved for the next host.
// It returns at once; repeating it changes nothing.
func (h *ExecutionHost) Drain() error {
	l := hostLifetimeOf(h)
	if l == nil {
		return fmt.Errorf("%w: this host ends with its terminal", model.ErrUnavailable)
	}
	l.mu.Lock()
	l.ordered = true
	l.mu.Unlock()
	l.enter(HostDraining)
	return nil
}

// ClientRequest says that a client has a request open, for example the stream
// of live events. The client is gone when done was called.
func (h *ExecutionHost) ClientRequest() (done func()) {
	l := hostLifetimeOf(h)
	if l == nil {
		return func() {}
	}
	l.count(1)
	return sync.OnceFunc(func() { l.count(-1) })
}

func (l *hostLifetime) count(n int) {
	l.mu.Lock()
	l.requests += n
	l.activity++
	l.mu.Unlock()
}

// enter moves the phase forward and announces it. Only leaveIdle moves it back.
func (l *hostLifetime) enter(phase HostPhase) {
	l.mu.Lock()
	changed := l.phase != phase && l.phase != HostLeaving
	if changed {
		l.phase = phase
	}
	l.mu.Unlock()
	if changed {
		l.host.hub.Publish(HostLifetimeActivity, 0)
	}
}

func (l *hostLifetime) draining() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.phase != HostServing
}

// run looks at the host until ctx ends or the host may end; then it calls
// leave.
func (l *hostLifetime) run(ctx context.Context, leave func()) {
	tick := time.NewTicker(hostLifetimeEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if l.look(ctx) {
				leave()
				return
			}
		}
	}
}

// look reports whether the host ends now.
func (l *hostLifetime) look(ctx context.Context) bool {
	l.mu.Lock()
	now := l.now()
	if passed := now.Sub(l.looked); !l.looked.IsZero() && passed > 0 {
		// A longer gap means that the computer slept or the clock was set.
		// Neither says that nobody needed the host.
		l.awake += min(passed, 2*hostLifetimeEvery)
	}
	l.looked = now
	for client, end := range l.clients {
		if end <= l.awake {
			delete(l.clients, client)
		}
	}
	phase := l.phase
	l.mu.Unlock()

	if phase != HostServing {
		if !l.finished(ctx) {
			return false
		}
		l.enter(HostLeaving)
		return true
	}
	if !l.byClient {
		return false
	}
	idle := len(l.staysFor(ctx)) == 0
	l.mu.Lock()
	// Whoever came while the reasons were read is not in them.
	if !idle || l.activity != l.seen || l.phase != HostServing {
		l.idleFrom, l.seen = l.awake, l.activity
		l.mu.Unlock()
		return false
	}
	if l.awake-l.idleFrom < hostIdleExit {
		l.mu.Unlock()
		return false
	}
	l.phase = HostDraining
	l.mu.Unlock()
	// Announced first: whoever still listens knows that this is no crash.
	l.host.hub.Publish(HostLifetimeActivity, 0)
	return l.leaveIdle(l.finished(ctx))
}

// leaveIdle ends an idle host, unless somebody came or work began after it had
// begun to end: then it serves again. Only an order to end stands.
func (l *hostLifetime) leaveIdle(finished bool) bool {
	l.mu.Lock()
	leaves := finished && (l.ordered || l.activity == l.seen)
	serves := !leaves && !l.ordered
	switch {
	case leaves:
		l.phase = HostLeaving
	case serves:
		l.phase, l.idleFrom, l.seen = HostServing, l.awake, l.activity
	}
	l.mu.Unlock()
	l.host.hub.Publish(HostLifetimeActivity, 0)
	if serves {
		l.sessions.wakeAll() // what was saved for the next host goes out here
	}
	return leaves
}

func (l *hostLifetime) staysFor(ctx context.Context) []string {
	var why []string
	for _, reason := range l.reasons {
		busy, err := reason.busy(ctx)
		if err != nil {
			why = append(why, reason.name+" (this could not be read)")
		} else if busy {
			why = append(why, reason.name)
		}
	}
	return why
}

// finished reports that a draining host has nothing left to finish. What waits
// is saved and goes on in the next host.
func (l *hostLifetime) finished(ctx context.Context) bool {
	if working, err := l.working(ctx); err != nil || working {
		return false
	}
	return !l.sessions.turnRunning()
}

func (l *hostLifetime) join(client control.Ref) (control.ClientLease, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.phase == HostLeaving {
		return control.ClientLease{}, fmt.Errorf("%w: this Marshal host is ending; open the project again to start a new one", model.ErrUnavailable)
	}
	l.clients[client] = l.awake + hostClientLease
	l.activity++
	return control.ClientLease{RenewBefore: l.now().Add(hostClientLease / 2), Others: len(l.clients) - 1}, nil
}

func (l *hostLifetime) leave(client control.Ref) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.clients, client)
	l.activity++
}

func (l *hostLifetime) connected(context.Context) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.clients) > 0 || l.requests > 0, nil
}

// working covers runs, workers and the Marshal's own calls.
func (l *hostLifetime) working(ctx context.Context) (bool, error) {
	h := l.host
	h.mu.Lock()
	busy := len(h.nativeCancels) > 0 || len(h.proposalSubmissions) > 0 || len(h.queuedOwnerAnswerCancels) > 0
	for _, e := range h.executions {
		busy = busy || e.state.Running
	}
	h.mu.Unlock()
	if busy || h.nativeTransport.busy() {
		return true, nil
	}
	attempts := &h.runtime.manualAttempts
	attempts.mu.Lock()
	busy = len(attempts.live) > 0
	attempts.mu.Unlock()
	if busy {
		return true, nil
	}
	runs, err := l.runs(ctx)
	if err != nil {
		return false, err
	}
	for _, run := range runs {
		switch run.State {
		case marshal.Closed, marshal.Drafting, marshal.AwaitingUser:
		default:
			// Nothing in this host drives it, or the check above had found it.
			// A drain leaves it to the next host, as a stop does.
			return !l.draining(), nil
		}
	}
	return false, nil
}

// busy reports a worker or a window. The Marshal's conversation is one of
// HostSessions: it counts while the agent works, not while it is only open.
func (n *NativeTransport) busy() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.windows) > 0 {
		return true
	}
	for _, task := range n.tasks {
		if task.ended == "" {
			return true
		}
	}
	return false
}

func (l *hostLifetime) runs(ctx context.Context) ([]marshal.Run, error) {
	store := l.host.runtime.Store()
	if store == nil {
		return nil, model.ErrUnavailable
	}
	// Runs are stored under the runtime's fixed project ID, or under the
	// project's own one.
	var runs []marshal.Run
	for _, project := range slices.Compact([]string{l.host.runtime.ProjectID(), l.host.runtime.ProjectIdentity()}) {
		records, err := store.MarshalRuns(ctx, project)
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			runs = append(runs, record.Value)
		}
	}
	return runs, nil
}

func (l *hostLifetime) deciding(ctx context.Context) (bool, error) {
	if len(l.host.PendingPermissions()) > 0 {
		return true, nil
	}
	if _, err := l.host.CurrentOwnerQuestion(ctx); err == nil {
		return true, nil
	} else if !errors.Is(err, model.ErrNotFound) {
		return false, err
	}
	if waits, err := l.sessions.decisionWaits(ctx); err != nil || waits {
		return waits, err
	}
	runs, err := l.runs(ctx)
	if err != nil {
		return false, err
	}
	for _, run := range runs {
		// A draft waits for the owner's approval once it has a plan.
		if run.State == marshal.AwaitingUser || run.State == marshal.Drafting && run.PlanID != "" {
			return true, nil
		}
	}
	engine := l.host.runtime.Execution()
	if engine == nil {
		return false, nil
	}
	executions, err := engine.ListRuns(ctx)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(executions, func(run execution.ExecutionRun) bool {
		return run.State == execution.RunNeedsApproval
	}), nil
}

func (l *hostLifetime) limited(ctx context.Context) (bool, error) {
	runs, err := l.runs(ctx)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(runs, func(run marshal.Run) bool {
		return run.State != marshal.Closed && run.Pause != nil && !run.Pause.Until.IsZero()
	}), nil
}

func (l *hostLifetime) browsing(context.Context) (bool, error) {
	if l.board == nil {
		return false, errors.New("the Web Board is not known")
	}
	open, err := l.board.OpenBrowsers()
	return open > 0, err
}

// lifetimeBoard notes that a link was given out: before the first one no
// browser can have this host's Board open.
type lifetimeBoard struct {
	HostBoard
	mu     sync.Mutex
	linked bool
}

func (b *lifetimeBoard) Link() (string, error) {
	b.mu.Lock()
	b.linked = true
	b.mu.Unlock()
	return b.HostBoard.Link()
}

func (b *lifetimeBoard) OpenBrowsers() (int, error) {
	if board, ok := b.HostBoard.(HostBrowsers); ok {
		return board.OpenBrowsers()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.linked {
		return 0, errors.New("this Board does not know whether a browser has it open")
	}
	return 0, nil
}

// takeStartedByClient reads and removes HostStartedByClientEnv. restore puts it
// back for a host that replaces its own program.
func takeStartedByClient() (byClient bool, restore func()) {
	value, set := os.LookupEnv(HostStartedByClientEnv)
	if !set {
		return false, func() {}
	}
	_ = os.Unsetenv(HostStartedByClientEnv)
	return strings.TrimSpace(value) == "1", func() { _ = os.Setenv(HostStartedByClientEnv, value) }
}

func init() {
	registerSessionOperation(func(_ context.Context, h *ExecutionHost, _ control.SessionCommand, op control.ClientJoined) (control.SessionReply, error) {
		l := hostLifetimeOf(h)
		if l == nil {
			return control.SessionReply{}, fmt.Errorf("%w: this host ends with its terminal", model.ErrUnavailable)
		}
		lease, err := l.join(op.Client)
		if err != nil {
			return control.SessionReply{}, err
		}
		return control.SessionReply{Lease: &lease}, nil
	})
	registerSessionOperation(func(_ context.Context, h *ExecutionHost, _ control.SessionCommand, op control.ClientLeft) (control.SessionReply, error) {
		if l := hostLifetimeOf(h); l != nil {
			l.leave(op.Client)
		}
		return control.SessionReply{}, nil
	})
}
