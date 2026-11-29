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

func TestNativeTransportReattachKeepsProcessAndPendingTurn(t *testing.T) {
	n := NewNativeTransport()
	defer n.Close()
	fixture := &nativeTransportFixture{events: make(chan chattransport.Event, 8)}
	session := chattransport.Session{Binary: "/provider", Dir: t.TempDir(), Args: []string{"--model", "selected", "literal argument"}, Env: []string{"ENV=value", "EXTRA=literal value"}, SessionID: "saved-session"}
	var cleanup atomic.Int32
	caller, cancel := context.WithCancel(t.Context())
	durable, fresh, err := n.LaunchNativeChat(caller, "provider", fixture, session, func() { cleanup.Add(1) })
	if err != nil || !fresh {
		t.Fatalf("launch: fresh=%v err=%v", fresh, err)
	}
	if !reflect.DeepEqual(fixture.session, session) {
		t.Fatalf("changed launch envelope: %#v", fixture.session)
	}
	turn := chattransport.Turn{ID: "stable-turn", Text: "operator message"}
	if err := durable.Send(t.Context(), turn); err != nil {
		t.Fatal(err)
	}
	cancel()
	if fixture.ctx.Err() != nil {
		t.Fatal("client cancellation stopped the host process")
	}
	// Repeated and concurrent reattachments must retain uncertain delivery.
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			other, fresh, err := n.LaunchNativeChat(t.Context(), "provider", fixture, session, nil)
			if err != nil || fresh || other != durable {
				t.Errorf("reattach: fresh=%v err=%v", fresh, err)
			}
		})
	}
	wg.Wait()
	if pending := durable.Pending(); pending == nil || *pending != turn {
		t.Fatalf("pending turn changed: %+v", pending)
	}
	if fixture.starts.Load() != 1 || fixture.sends.Load() != 1 {
		t.Fatal("reattachment relaunched or resent")
	}
	if _, _, err := n.LaunchNativeChat(t.Context(), "other", fixture, session, nil); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("provider replacement: %v", err)
	}
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	if fixture.closes.Load() != 1 || cleanup.Load() != 1 || fixture.ctx.Err() == nil {
		t.Fatal("host did not close its process and launch resources exactly once")
	}
	if _, err := n.NativeChat("provider"); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed host: %v", err)
	}
}

func TestNativeTransportShutdownCancelsInFlightLaunch(t *testing.T) {
	n := NewNativeTransport()
	entered := make(chan struct{})
	fixture := &nativeTransportFixture{events: make(chan chattransport.Event), start: func(ctx context.Context) error { close(entered); <-ctx.Done(); return ctx.Err() }}
	result := make(chan error, 1)
	root := t.TempDir()
	go func() {
		_, _, err := n.LaunchNativeChat(t.Context(), "provider", fixture, chattransport.Session{Dir: root}, nil)
		result <- err
	}()
	<-entered
	closed := make(chan struct{})
	go func() { _ = n.Close(); close(closed) }()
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
	n := NewNativeTransport()
	defer n.Close()
	fixture := &nativeTransportFixture{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := n.LaunchNativeChat(ctx, "provider", fixture, chattransport.Session{}, nil); !errors.Is(err, context.Canceled) {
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
