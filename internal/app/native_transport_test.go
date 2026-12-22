package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/model"
)

type nativeTransportFixture struct {
	chattransport.Transport
	starts  atomic.Int32
	closes  atomic.Int32
	sends   atomic.Int32
	events  chan chattransport.Event
	ctx     context.Context
	session chattransport.Session
	start   func(context.Context) error
}

func (f *nativeTransportFixture) Start(ctx context.Context, session chattransport.Session) error {
	f.starts.Add(1)
	f.ctx, f.session = ctx, session
	if f.start != nil {
		return f.start(ctx)
	}
	return nil
}
func (f *nativeTransportFixture) Events() <-chan chattransport.Event { return f.events }
func (f *nativeTransportFixture) Close() error                       { f.closes.Add(1); return nil }
func (f *nativeTransportFixture) Send(context.Context, chattransport.Turn) error {
	f.sends.Add(1)
	return nil
}
func (f *nativeTransportFixture) SessionID() string { return f.session.SessionID }

func (f *nativeTransportFixture) Permissions() <-chan chattransport.PermissionAsk { return nil }

func (f *nativeTransportFixture) launch(t *testing.T, env []string, session string, cleanup func()) HostChatLaunch {
	l := marshalTestLaunch(t, sessiontest.TransportDriver("claude", func(string) (chattransport.Transport, error) { return f, nil }))
	l.Env, l.ProviderSession, l.Cleanup = env, session, cleanup
	return l
}

// marshalTestLaunch is a launch of the Marshal on Claude whose driver is a
// stand-in.
func marshalTestLaunch(t *testing.T, driver chattransport.DriverFactory) HostChatLaunch {
	t.Helper()
	t.Cleanup(SetHostDriverForTest(func(string) chattransport.DriverFactory { return driver }))
	return HostChatLaunch{HostLaunch: HostLaunch{Provider: "claude", Binary: "/provider",
		Args: []string{"--permission-mode", "manual", "--restricted", "--tools", "Read,Glob,Grep,Edit,Write"}}}
}

func nativeTestHost(t *testing.T) *ExecutionHost {
	t.Helper()
	root := diffTestRepo(t)
	if _, err := Bootstrap(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	rt, err := Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	h, err := NewExecutionHost(rt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Shutdown(context.Background()) })
	return h
}

func TestNativeChatHasOneProcessForEveryView(t *testing.T) {
	h := nativeTestHost(t)
	n := h.NativeTransport()
	fixture := &nativeTransportFixture{events: make(chan chattransport.Event, 8)}
	var cleanup atomic.Int32
	launch := fixture.launch(t, []string{"ENV=value", "EXTRA=literal value"}, "saved-session", func() { cleanup.Add(1) })
	session := chattransport.Session{Binary: "/provider", Dir: h.runtime.ProjectRoot(), Args: launch.Args, Env: launch.Env, SessionID: "saved-session"}
	caller, cancel := context.WithCancel(t.Context())
	first, fresh, err := h.LaunchNativeChat(caller, launch)
	if err != nil || !fresh {
		t.Fatalf("launch: fresh=%v err=%v", fresh, err)
	}
	if !reflect.DeepEqual(fixture.session, session) {
		t.Fatalf("changed launch envelope: %#v", fixture.session)
	}
	turn := chattransport.Turn{ID: "stable-turn", Text: "operator message", Owner: true}
	if err := first.Send(t.Context(), turn); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := first.Close(); err != nil || fixture.ctx.Err() != nil || fixture.closes.Load() != 0 {
		t.Fatal("closing a view stopped the host process")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			other, fresh, err := h.LaunchNativeChat(t.Context(), launch)
			if err != nil || fresh || other.ConversationID() != first.ConversationID() {
				t.Errorf("reattach: fresh=%v err=%v", fresh, err)
				return
			}
			if err := other.Send(t.Context(), turn); err != nil {
				t.Errorf("the same message again: %v", err)
			}
		})
	}
	wg.Wait()
	for deadline := time.Now().Add(10 * time.Second); fixture.sends.Load() == 0 && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
	}
	if fixture.starts.Load() != 1 || fixture.sends.Load() != 1 {
		t.Fatalf("%d starts and %d sends", fixture.starts.Load(), fixture.sends.Load())
	}
	other := launch
	other.Provider = "codex"
	if _, _, err := h.LaunchNativeChat(t.Context(), other); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("provider replacement: %v", err)
	}
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	if fixture.closes.Load() != 1 || cleanup.Load() != 1 || fixture.ctx.Err() == nil {
		t.Fatal("host did not close its process and launch resources exactly once")
	}
	if _, err := n.NativeChat("claude"); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed host: %v", err)
	}
}

func TestNativeTransportShutdownCancelsInFlightLaunch(t *testing.T) {
	h := nativeTestHost(t)
	entered := make(chan struct{})
	fixture := &nativeTransportFixture{events: make(chan chattransport.Event), start: func(ctx context.Context) error { close(entered); <-ctx.Done(); return ctx.Err() }}
	result := make(chan error, 1)
	launch := fixture.launch(t, nil, "", nil)
	go func() {
		_, _, err := h.LaunchNativeChat(t.Context(), launch)
		result <- err
	}()
	<-entered
	closed := make(chan struct{})
	go func() { _ = h.NativeTransport().Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown blocked behind provider I/O")
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("launch error: %v", err)
	}
}

func TestNativeTransportCanceledAdmissionDoesNotLaunch(t *testing.T) {
	h := nativeTestHost(t)
	fixture := &nativeTransportFixture{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := h.LaunchNativeChat(ctx, fixture.launch(t, nil, "", nil)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if fixture.starts.Load() != 0 {
		t.Fatal("canceled admission launched a process")
	}
}

func TestNativeModelProbeSurvivesClientDetach(t *testing.T) {
	host := NewNativeTransport()
	defer host.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	host.modelProber = func(ctx context.Context, _ string) (string, bool) {
		calls.Add(1)
		close(entered)
		select {
		case <-release:
			return "selected-model", true
		case <-ctx.Done():
			return "", false
		}
	}
	first, detach := context.WithCancel(t.Context())
	firstDone := make(chan struct{})
	go func() { defer close(firstDone); host.CurrentModel(first, "provider") }()
	<-entered
	detach()
	<-firstDone
	close(release)
	for range 3 {
		model, found := host.CurrentModel(t.Context(), "provider")
		if !found || model != "selected-model" {
			t.Fatalf("reattached probe: %q %v", model, found)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("client recreation launched %d model probes", calls.Load())
	}
}

func TestNativeModelProbeShutdownJoinsProvider(t *testing.T) {
	host := NewNativeTransport()
	defer host.Close()
	entered, stopped := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	host.modelProber = func(ctx context.Context, _ string) (string, bool) {
		calls.Add(1)
		close(entered)
		<-ctx.Done()
		close(stopped)
		return "", false
	}
	result := make(chan bool, 1)
	go func() {
		_, found := host.CurrentModel(t.Context(), "provider")
		result <- found
	}()
	<-entered
	if err := host.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("shutdown returned before the provider probe stopped")
	}
	select {
	case found := <-result:
		if found {
			t.Fatal("canceled probe reported a model")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown left the attached client waiting")
	}
	if _, found := host.CurrentModel(t.Context(), "provider"); found || calls.Load() != 1 {
		t.Fatal("closed host admitted another provider probe")
	}
}

// A conversation never goes on with the rights of the other work mode.
func TestMarshalNeverKeepsTheRightsOfTheOtherMode(t *testing.T) {
	if hostEdition() != hostEditionDefault {
		t.Skip("only the default edition frees the Marshal")
	}
	h := nativeTestHost(t)
	fixture := &nativeTransportFixture{events: make(chan chattransport.Event)}
	launch := fixture.launch(t, nil, "", nil)
	launch.Free, launch.Args = true, nil
	open, _, err := h.LaunchNativeChat(t.Context(), launch)
	if err != nil || !open.HasRightsOf(true) || open.HasRightsOf(false) {
		t.Fatalf("the free Marshal: %v", err)
	}
	confined := fixture.launch(t, nil, "", nil)
	if _, _, err := h.LaunchNativeChat(t.Context(), confined); !errors.Is(err, ErrOtherRights) {
		t.Fatalf("a confined launch took over the free conversation: %v", err)
	}
	if err := h.NativeTransport().StopNativeChat(); err != nil {
		t.Fatal(err)
	}
	if view, fresh, err := h.LaunchNativeChat(t.Context(), confined); err != nil || !fresh || !view.HasRightsOf(false) {
		t.Fatalf("after the end: fresh=%v err=%v", fresh, err)
	}
	unsafe := confined
	unsafe.Args = nil
	if err := h.NativeTransport().StopNativeChat(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.LaunchNativeChat(t.Context(), unsafe); !errors.Is(err, model.ErrPolicyDenied) {
		t.Fatalf("started without the settings that hold it back: %v", err)
	}
}
