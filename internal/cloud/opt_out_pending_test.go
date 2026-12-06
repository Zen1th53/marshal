package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
)

// fakeCloud records what reached it; down answers 503, which the client
// treats as an unreachable Cloud.
type fakeCloud struct {
	*httptest.Server
	down     atomic.Bool
	busy     atomic.Bool // answers 429
	mu       sync.Mutex
	requests []string // path, or "opt-out:<id>" / "event:<kind>"
}

func newFakeCloud(t *testing.T) *fakeCloud {
	t.Helper()
	f := &fakeCloud{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if f.busy.Load() {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		entry := r.URL.Path
		if r.URL.Path == "/v1/telemetry/events" {
			var batch []struct {
				Kind           string `json:"kind"`
				InstallationID string `json:"installation_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&batch)
			for _, e := range batch {
				if e.Kind == "telemetry_opt_out" {
					entry = "opt-out:" + e.InstallationID
				} else {
					entry = "event:" + e.Kind
				}
				f.record(entry)
			}
			_, _ = io.WriteString(w, `{}`)
			return
		}
		f.record(entry)
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeCloud) record(s string) { f.mu.Lock(); f.requests = append(f.requests, s); f.mu.Unlock() }
func (f *fakeCloud) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}
func (f *fakeCloud) reset() { f.mu.Lock(); f.requests = nil; f.mu.Unlock() }

// An identity that was never registered is unknown to every Cloud: turning
// telemetry off must not send it anywhere for the first time.
func TestSetTelemetrySendsNoOptOutForUnregisteredIdentity(t *testing.T) {
	cloud := newFakeCloud(t)
	t.Setenv(EnvEndpoint, cloud.URL)
	dir := t.TempDir()
	if _, err := NewStore(dir).TelemetryPreference(t.Context()); err != nil {
		t.Fatal(err)
	}
	st, changed, err := SetTelemetry(t.Context(), dir, false, "1.2.3")
	if err != nil || !changed || !st.TelemetryDisabled {
		t.Fatalf("disable: changed=%v disabled=%v err=%v", changed, st.TelemetryDisabled, err)
	}
	if got := cloud.seen(); len(got) != 0 {
		t.Fatalf("an unregistered identity was sent: %v", got)
	}
	if st.TelemetryOptOutPending {
		t.Fatal("an unregistered identity left an opt-out pending")
	}
}

func registeredMachine(t *testing.T, cloud *fakeCloud) (string, State) {
	t.Helper()
	t.Setenv(EnvEndpoint, cloud.URL)
	dir := t.TempDir()
	if ok, err := RegisterInstallation(t.Context(), LoadConfig(), dir, "1.2.3"); !ok || err != nil {
		t.Fatalf("register: %v %v", ok, err)
	}
	st, err := NewStore(dir).Load()
	if err != nil || !st.registered() {
		t.Fatalf("not registered: %v", err)
	}
	cloud.reset()
	return dir, st
}

// An opt-out that met an unreachable Cloud is kept and delivered at the next
// start, once; that start reports nothing else.
func TestOptOutPendingIsRetriedAtNextStart(t *testing.T) {
	cloud := newFakeCloud(t)
	dir, before := registeredMachine(t, cloud)
	cloud.down.Store(true)
	st, _, err := SetTelemetry(t.Context(), dir, false, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if !st.TelemetryOptOutPending {
		t.Fatal("a failed opt-out was not kept for retry")
	}
	if saved, _ := NewStore(dir).Load(); !saved.TelemetryOptOutPending {
		t.Fatal("the pending opt-out was not persisted")
	}
	cloud.down.Store(false)
	for i := 0; i < 2; i++ {
		stop := StartInstallationTelemetry(t.Context(), LoadConfig(), dir, "1.2.3", &ActiveMode{})
		stop()
	}
	want := []string{"opt-out:" + before.InstallationID}
	if got := cloud.seen(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Cloud saw %v, want %v", got, want)
	}
	if saved, _ := NewStore(dir).Load(); saved.TelemetryOptOutPending || !saved.TelemetryDisabled {
		t.Fatalf("after delivery: pending=%v disabled=%v", saved.TelemetryOptOutPending, saved.TelemetryDisabled)
	}
}

// A Cloud that answers "too many requests" has not taken the opt-out.
func TestOptOutPendingSurvivesTooManyRequests(t *testing.T) {
	cloud := newFakeCloud(t)
	dir, _ := registeredMachine(t, cloud)
	cloud.busy.Store(true)
	st, _, err := SetTelemetry(t.Context(), dir, false, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if !st.TelemetryOptOutPending {
		t.Fatal("a rate-limited opt-out was dropped")
	}
}

// A pending opt-out goes only to the Cloud that registered the identity.
func TestOptOutPendingGoesOnlyToRegisteringCloud(t *testing.T) {
	first := newFakeCloud(t)
	dir, _ := registeredMachine(t, first)
	first.down.Store(true)
	if _, _, err := SetTelemetry(t.Context(), dir, false, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	other := newFakeCloud(t)
	t.Setenv(EnvEndpoint, other.URL)
	stop := StartInstallationTelemetry(t.Context(), LoadConfig(), dir, "1.2.3", &ActiveMode{})
	stop()
	if got := other.seen(); len(got) != 0 {
		t.Fatalf("another Cloud was sent the identity: %v", got)
	}
	if saved, _ := NewStore(dir).Load(); !saved.TelemetryOptOutPending {
		t.Fatal("the opt-out for the registering Cloud was dropped")
	}
}

// Enable replaces the identity; the old one's pending opt-out is tried first.
func TestEnableDeliversPendingOptOutBeforeNewIdentity(t *testing.T) {
	cloud := newFakeCloud(t)
	dir, before := registeredMachine(t, cloud)
	cloud.down.Store(true)
	if _, _, err := SetTelemetry(t.Context(), dir, false, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	cloud.down.Store(false)
	st, changed, err := SetTelemetry(t.Context(), dir, true, "1.2.3")
	if err != nil || !changed || st.InstallationID == before.InstallationID {
		t.Fatalf("enable: new identity=%v changed=%v err=%v", st.InstallationID != before.InstallationID, changed, err)
	}
	if got := cloud.seen(); !reflect.DeepEqual(got, []string{"opt-out:" + before.InstallationID}) {
		t.Fatalf("Cloud saw %v", got)
	}
}

// The client never follows a redirect: the installation ID and signed body go
// only to the configured endpoint, and a redirect counts as unreachable.
func TestClientDoesNotFollowRedirects(t *testing.T) {
	var elsewhere atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere.Add(1)
		_, _ = io.WriteString(w, `{}`)
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()
	c, err := NewClient(redirector.URL, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	err = c.SendOptOut(context.Background(), State{InstallationID: "inst-0123456789abcdef"})
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("redirect answered %v, want ErrUnreachable", err)
	}
	if elsewhere.Load() != 0 {
		t.Fatalf("the redirect target received %d requests", elsewhere.Load())
	}
}

// The client reaches the Cloud through HTTP(S)_PROXY like other programs.
func TestClientUsesProxyFromEnvironment(t *testing.T) {
	c, err := NewClient("https://cloud.example.test", "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	transport, ok := c.http.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport = %T", c.http.Transport)
	}
	if transport.Proxy == nil || reflect.ValueOf(transport.Proxy).Pointer() != reflect.ValueOf(http.ProxyFromEnvironment).Pointer() {
		t.Fatal("the Cloud client ignores HTTP_PROXY/HTTPS_PROXY")
	}
}

// Enable while the Cloud is unreachable still replaces the identity, but the
// old identity's opt-out is kept and delivered at a later start, alone and
// only to the Cloud that registered it; the new identity is never in it.
func TestEnableKeepsTheOldIdentitysOptOutUntilDelivered(t *testing.T) {
	cloud := newFakeCloud(t)
	dir, before := registeredMachine(t, cloud)
	cloud.down.Store(true)
	if _, _, err := SetTelemetry(t.Context(), dir, false, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	st, changed, err := SetTelemetry(t.Context(), dir, true, "1.2.3")
	if err != nil || !changed || st.InstallationID == before.InstallationID {
		t.Fatalf("enable: %+v %v %v", st, changed, err)
	}
	want := []PendingOptOut{{InstallationID: before.InstallationID, Endpoint: before.RegisteredEndpoint}}
	if saved, _ := NewStore(dir).Load(); !reflect.DeepEqual(saved.PendingOptOuts, want) {
		t.Fatalf("pending = %+v, want %+v", saved.PendingOptOuts, want)
	}
	// Another Cloud is never sent the old identity.
	other := newFakeCloud(t)
	t.Setenv(EnvEndpoint, other.URL)
	SendPendingOptOut(t.Context(), LoadConfig(), dir, "1.2.3", telemetryTimeout)
	if got := other.seen(); len(got) != 0 {
		t.Fatalf("another Cloud saw %v", got)
	}
	t.Setenv(EnvEndpoint, cloud.URL)
	cloud.down.Store(false)
	cloud.reset()
	SendPendingOptOut(t.Context(), LoadConfig(), dir, "1.2.3", telemetryTimeout)
	if got := cloud.seen(); !reflect.DeepEqual(got, []string{"opt-out:" + before.InstallationID}) {
		t.Fatalf("Cloud saw %v", got)
	}
	saved, _ := NewStore(dir).Load()
	if len(saved.PendingOptOuts) != 0 || saved.InstallationID != st.InstallationID || saved.TelemetryDisabled {
		t.Fatalf("after delivery: %+v", saved)
	}
	cloud.reset()
	SendPendingOptOut(t.Context(), LoadConfig(), dir, "1.2.3", telemetryTimeout)
	if got := cloud.seen(); len(got) != 0 {
		t.Fatalf("delivered twice: %v", got)
	}
}
