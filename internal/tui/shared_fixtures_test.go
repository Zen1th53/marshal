package tui

// Fixtures that tests on every platform share. The tests of the Linux-only
// files use them too.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/Zen1th53/marshal/internal/usage"
)

func acceptanceWorkspace(t *testing.T) (*store.Store, *Workspace, context.Context) {
	t.Helper()
	ctx := context.Background()
	repo := testgit.New(t)
	if _, err := app.Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatalf("bootstrap acceptance runtime: %v", err)
	}
	runtime, err := app.Open(ctx, repo.Path())
	if err != nil {
		t.Fatalf("open acceptance runtime: %v", err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	binding, found := projectid.LoadBinding(filepath.Join(repo.Path(), projectid.StateDirName))
	if !found {
		t.Fatal("bootstrapped acceptance project has no durable project identity")
	}
	st := runtime.Store()
	ws := NewWorkspace(st, runtime.ProjectID(), "ACCEPTANCE-session")
	ws.workDir = repo.Path()
	t.Cleanup(ws.Close)
	ws.AttachRuntime(runtime, binding.ID)
	return st, ws, ctx
}

// holdProposalLine builds a MARSHAL_PROPOSAL "hold" line. ids is the inner
// JSON array as a string, the way the Marshal writes it.
func holdProposalLine(ids, reason string) string {
	data, err := json.Marshal(map[string]string{"action": "hold", "ids": ids, "reason": reason})
	if err != nil {
		panic(err)
	}
	return marshalProposalPrefix + string(data)
}

type taskSpec struct {
	id    string
	state marshal.TaskState
}

// changeChatWorkspace is a Board with a native chat, an active run "run" whose
// tasks hold the given states, and the marshalSession bound to it.
func changeChatWorkspace(t *testing.T, specs []taskSpec) (*Workspace, *fakeChatTransport) {
	t.Helper()
	w, _, tr := boardWithNativeChat(t)
	m := w.marshalSession()
	m.mu.Lock()
	m.runID = "run"
	m.service = w.runtime.Marshal()
	m.mu.Unlock()
	run := marshal.Run{PlanID: "PLAN-1", PlanVersion: 1, State: marshal.AwaitingUser, Settings: marshal.DefaultSettings(), Tasks: tasksFrom(specs)}
	if _, err := m.service.Store.SetMarshalRun(t.Context(), w.projectID, "run", run, 0); err != nil {
		t.Fatal(err)
	}
	return w, tr
}

// withDrawnChat opens a running Marshal chat on a fake provider.
func withDrawnChat(t *testing.T, w *Workspace) *fakeChatTransport {
	t.Helper()
	tr := newFakeChatTransport()
	w.attachNativeChat(tr, w.providerRoot(), nil, nil, nil, nil, "", false, "codex")
	t.Cleanup(w.stopNativeChat)
	return tr
}

// installPickerStubs puts an executable stub for each name on PATH, so
// installedNeutralProviders counts it as installed without running it.
func installPickerStubs(t *testing.T, names ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\necho 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// quotaLeft is a known quota with one window that has pct percent left,
// resetting at reset.
func quotaLeft(provider string, pct float64, reset time.Time) usage.Quota {
	return usage.Quota{
		Provider: provider,
		Known:    true,
		Windows:  []usage.Window{{Label: "5h", LeftPercent: pct, ResetsAt: reset}},
	}
}

// pickerWorkspace builds a workspace rooted at a temp dir, with the given
// usage quotas and an empty overview, for the decide tests.
func pickerWorkspace(t *testing.T, quotas ...usage.Quota) *Workspace {
	t.Helper()
	w := &Workspace{workDir: t.TempDir()}
	w.provSource = fakePickerProviders{}
	qs := append([]usage.Quota(nil), quotas...)
	w.usage.readFn = func(time.Time) []usage.Quota { return qs }
	return w
}

var flowNow = time.Date(2026, 11, 20, 19, 31, 0, 0, time.UTC)

// flowRun is a run of n tasks; the first merged of them are merged, the
// next working are dispatched, the rest queued.
func flowRun(state marshal.RunState, n, merged, working int) marshal.Run {
	run := marshal.Run{State: state, PlanID: "PLAN-1", PlanVersion: 1, Settings: marshal.Settings{ReworkLimit: 2}}
	for i := range n {
		t := marshal.Task{PlanTaskID: taskID(i + 1), Title: "task " + taskID(i+1), Worker: "claude", State: marshal.Queued, Files: []string{"web/review.go", "web/codec.go"}}
		switch {
		case i < merged:
			t.State = marshal.Merged
		case i < merged+working:
			t.State = marshal.Dispatched
		}
		run.Tasks = append(run.Tasks, t)
	}
	return run
}

// Keep background provider discovery and crash records out of the snapshot.
func consoleSnapshotWorkspace(t *testing.T) *Workspace {
	t.Helper()
	w := emptyBoardWorkspace(t)
	w.v2m.running = true
	w.crashAsk.once.Do(func() {})
	return w
}

// drawnChats replaces the provider of every chat with a fake transport and
// returns the ones started so far.
func drawnChats(t *testing.T, w *Workspace) func() []*fakeChatTransport {
	t.Helper()
	withChatHost(t, w)
	t.Setenv("MARSHAL_MCP_BINARY", "/usr/bin/true")
	t.Cleanup(SetAuthPreflightForTest(func(context.Context, string, string, []string) error { return nil }))
	var mu sync.Mutex
	var started []*fakeChatTransport
	standInProvider(t, func(string) (chattransport.Transport, error) {
		tr := newFakeChatTransport()
		mu.Lock()
		started = append(started, tr)
		mu.Unlock()
		return tr, nil
	})
	t.Cleanup(w.stopNativeChat)
	return func() []*fakeChatTransport {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(started)
	}
}

func attentionPaint(a *consoleAttention, keys bool) string {
	return strings.Join(a.render(console.ThreadView{Cols: 80, Rows: 20, Plain: true}, keys), "\n")
}

func attentionPress(a *consoleAttention, e KeyEvent) bool {
	a.w.countKey(e)
	took := a.handle(e, true, false)
	attentionPaint(a, true)
	return took
}

// fakeChatTransport stands in for a provider's structured mode: no real
// provider session ever starts in these tests.
type fakeChatTransport struct {
	events chan chattransport.Event
	perms  chan chattransport.PermissionAsk

	mu       sync.Mutex
	session  chattransport.Session
	started  bool
	sent     []string
	decided  map[string]chattransport.Decision
	waiting  map[string]chan chattransport.Decision
	closed   bool
	resumeID string
}

func newFakeChatTransport() *fakeChatTransport {
	return &fakeChatTransport{
		events:  make(chan chattransport.Event, 64),
		perms:   make(chan chattransport.PermissionAsk, 8),
		decided: map[string]chattransport.Decision{},
		waiting: map[string]chan chattransport.Decision{},
	}
}

func (f *fakeChatTransport) Start(_ context.Context, s chattransport.Session) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.session, f.started = s, true
	return nil
}

func (f *fakeChatTransport) Send(_ context.Context, t chattransport.Turn) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, t.Text)
	return nil
}

func (f *fakeChatTransport) Events() <-chan chattransport.Event { return f.events }

func (f *fakeChatTransport) Permissions() <-chan chattransport.PermissionAsk { return f.perms }

func (f *fakeChatTransport) Decide(_ context.Context, ask chattransport.PermissionAsk, d chattransport.Decision) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.decided[ask.ID] = d
	if ch := f.waiting[ask.ID]; ch != nil {
		ch <- d
		delete(f.waiting, ask.ID)
	}
	return nil
}

func (f *fakeChatTransport) Ask(ctx context.Context, ask chattransport.PermissionAsk) (chattransport.Decision, error) {
	f.mu.Lock()
	if d, ok := f.decided[ask.ID]; ok {
		f.mu.Unlock()
		return d, nil
	}
	ch, ok := f.waiting[ask.ID]
	if !ok {
		ch = make(chan chattransport.Decision, 1)
		f.waiting[ask.ID] = ch
		f.mu.Unlock()
		if ask.Provider == "" {
			ask.Provider = "claude"
		}
		if ask.Summary == "" {
			ask.Summary = chattransport.Summarize(ask.Input, 160)
		}
		f.perms <- ask
	} else {
		f.mu.Unlock()
	}
	select {
	case d := <-ch:
		return d, nil
	case <-ctx.Done():
		return chattransport.Decision{}, ctx.Err()
	}
}

func (f *fakeChatTransport) Resume(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resumeID = id
	return nil
}

func (f *fakeChatTransport) SessionID() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.session.SessionID
}

func (f *fakeChatTransport) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakeChatTransport) decision(id string) (chattransport.Decision, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.decided[id]
	return d, ok
}

func (f *fakeChatTransport) sentTurns() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sent...)
}

// waitFor polls cond for up to five seconds.
func chatWaitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(ptyWait(5 * time.Second))
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// workerWorkspace is a project folder with its workspace. Any call to tmux
// fails the test.
func workerWorkspace(t *testing.T) *Workspace {
	t.Helper()
	shim := tmuxshim.Install(t)
	repo := testgit.New(t)
	if err := os.WriteFile(filepath.Join(repo.Path(), ".git", "info", "exclude"), []byte(statepath.DirName+"/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(statepath.Path(repo.Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	w := NewWorkspace(nil, "project", "session")
	w.workDir = repo.Path()
	t.Cleanup(func() {
		w.Close()
		shim.AssertNoCalls()
	})
	return w
}

// workerDriver wraps inner the way every worker of a run is wrapped.
func workerDriver(w *Workspace, inner driver.Driver) driver.Driver {
	service := &app.MarshalService{Drivers: map[string]driver.Driver{"test": inner}}
	w.wrapServiceDrivers(service)
	return service.Drivers["test"]
}

func shellWorker(script string) driver.Native {
	return driver.Native{Provider: "test", Binary: "/bin/sh", Args: func(req driver.Request) []string {
		return []string{"-c", script, "fixture", req.RunID}
	}, Parse: func([]byte) []marshal.CommandRecord { return nil }}
}

func workerRequest(t *testing.T, w *Workspace, run, task string) driver.Request {
	t.Helper()
	worktree := filepath.Join(t.TempDir(), "worktree")
	gitOutputInDir(t, w.workDir, "worktree", "add", "-q", "--detach", worktree)
	return driver.Request{Repository: w.workDir, RunID: run, Worktree: worktree, Brief: "task instruction",
		Task: marshal.Task{PlanTaskID: task, Worker: "test", BaseCommit: gitOutputInDir(t, w.workDir, "rev-parse", "HEAD")}}
}

func waitForWorker(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(ptyWait(10 * time.Second)); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: waited too long", what)
		}
	}
}

// realControlWorkspace constructs the real Workspace over a bootstrapped
// runtime, exactly as the CLI does, for tests that exercise canonical authority
// behaviour. The variadic parameter is retained for callers; it no longer
// controls any navigation surface.
func realControlWorkspace(t *testing.T, sessionID string, _ ...bool) (*Workspace, *app.Runtime) {
	t.Helper()
	repo := testgit.New(t)
	for _, name := range []string{"CAPABILITIES.yaml", "PACK-VERSION.yaml", "RUNTIME-VERSION.yaml"} {
		data, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo.Path(), name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	runtime, err := app.Open(context.Background(), repo.Path())
	if err != nil {
		t.Fatalf("open runtime: %v", err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	status, err := runtime.Status(context.Background())
	if err != nil {
		t.Fatalf("runtime status: %v", err)
	}
	ws := NewWorkspace(runtime.Store(), string(status.Project.ID), sessionID)
	ws.workDir = runtime.ProjectRoot()
	t.Cleanup(func() { ws.Close(); _ = ws.runtime.Close() })
	ws.AttachRuntime(runtime, projectid.ID(runtime.ProjectIdentity()))
	return ws, runtime
}

func tasksFrom(specs []taskSpec) []marshal.Task {
	out := make([]marshal.Task, 0, len(specs))
	for _, s := range specs {
		out = append(out, marshal.Task{PlanTaskID: s.id, State: s.state})
	}
	return out
}

// fakePickerProviders is a providerViewSource whose overview is fixed.
type fakePickerProviders struct {
	ps  []store.ProviderStatus
	err error
}

func (f fakePickerProviders) ProviderOverview(context.Context) ([]store.ProviderStatus, error) {
	return f.ps, f.err
}

func (fakePickerProviders) VerifyHarness(context.Context, string, string) (string, error) {
	return "", nil
}

func (fakePickerProviders) RouteTask(context.Context, string, string) (string, error) {
	return "", nil
}

func taskID(i int) string {
	return "T" + string(rune('0'+i/10)) + string(rune('0'+i%10))
}

func boardWithNativeChat(t *testing.T) (*Workspace, *app.Runtime, *fakeChatTransport) {
	t.Helper()
	w, runtime := realControlWorkspace(t, "SESSION-native-chat", false)
	w.screen = NewScreen(nil)
	w.mu.Lock()
	w.state.Marshal = &MarshalPanel{RunID: "run"}
	w.mu.Unlock()
	tr := newFakeChatTransport()
	w.attachNativeChat(tr, runtime.ProjectRoot(), nil, nil, nil, nil, "", false)
	t.Cleanup(w.stopNativeChat)
	return w, runtime, tr
}

// ptyWait scales a wait by ptyPatience, so every deadline in this suite moves
// together when the race detector slows the processes it is waiting on.
func ptyWait(d time.Duration) time.Duration { return d * ptyPatience }

// tellMarshal sends a message of Marshal's own into the open chat.
func tellMarshal(ctx context.Context, w *Workspace, text string) error {
	return w.sendMarshalChat(ctx, w.chatNow(), chattransport.NewTurn(text)).Err
}

// journalChat is a chat whose conversation a host keeps.
type journalChat struct{ chattransport.Transport }

func (journalChat) ConversationID() string { return "chat-1" }

type silentHost struct {
	control.Client
	control.SessionClient
}

// showThread makes log the conversation of the open chat.
func showThread(t *testing.T, w *Workspace, log *consoleThreadLog) {
	t.Helper()
	if w.journalClient() == nil {
		w.executionClient = silentHost{}
	}
	consoleJournals.Lock()
	if old := consoleJournals.by[w]; old != nil {
		old.cancel()
	}
	j := &consoleJournal{id: "chat-1", client: w.journalClient(), log: log, cancel: func() {}}
	consoleJournals.by[w] = j
	consoleJournals.Unlock()
	w.chat.mu.Lock()
	w.chat.tr = journalChat{newFakeChatTransport()}
	w.chat.mu.Unlock()
	t.Cleanup(func() {
		w.chat.mu.Lock()
		w.chat.tr = nil
		w.chat.mu.Unlock()
		consoleJournals.Lock()
		if consoleJournals.by[w] == j {
			delete(consoleJournals.by, w)
		}
		consoleJournals.Unlock()
	})
}
