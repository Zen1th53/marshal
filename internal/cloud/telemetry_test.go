package cloud

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// The privacy guarantee is structural: there is no field on Event that could
// hold a prompt, a path or a project name. This test states that as an
// assertion, so adding such a field fails the build rather than shipping.
const (
	testInstallation = "inst-0000000000000001"
	testSession      = "sess-0000000000000001"
)

func TestEventCarriesNoFreeFormField(t *testing.T) {
	allowed := map[string]string{
		"Kind":           "cloud.EventKind",
		"InstallationID": "string",
		"SessionID":      "string",
		"ClientVersion":  "string",
		"OS":             "string",
		"Arch":           "string",
		"Mode":           "cloud.TelemetryMode",
		"ErrorClass":     "cloud.ErrorClass",
		"OccurredAt":     "time.Time",
	}

	typ := reflect.TypeOf(Event{})
	if typ.NumField() != len(allowed) {
		t.Fatalf("Event has %d fields, expected %d; a new field needs a privacy review",
			typ.NumField(), len(allowed))
	}
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		want, ok := allowed[f.Name]
		if !ok {
			t.Fatalf("Event has an unreviewed field %q of type %s", f.Name, f.Type)
		}
		if got := f.Type.String(); got != want {
			t.Fatalf("field %s is %s, expected %s", f.Name, got, want)
		}
		// A map or a slice of anything is how free-form data arrives.
		switch f.Type.Kind() {
		case reflect.Map, reflect.Slice, reflect.Interface:
			t.Fatalf("field %s is a %s, which can carry arbitrary content", f.Name, f.Type.Kind())
		}
	}
}

// Recording must never let a caller attach content. The API takes enums only,
// so this checks the values that actually reach the wire.
func TestRecordedEventsCarryOnlyClosedValues(t *testing.T) {
	r := NewReporter(nil, testInstallation, testSession, "1.0.0", nil)

	r.Record(KindAppStart, TelemetryStandard, "")
	r.Record(KindErrorClass, TelemetryStandard, ErrorNetwork)
	r.Record(KindHeartbeat, TelemetryStandard, "")

	r.mu.Lock()
	queued := append([]Event(nil), r.queue...)
	r.mu.Unlock()

	if len(queued) != 3 {
		t.Fatalf("expected 3 events, got %d", len(queued))
	}
	for _, e := range queued {
		if !validKind(e.Kind) {
			t.Fatalf("event kind %q is outside the closed set", e.Kind)
		}
		if e.Mode != "" && e.Mode != TelemetryStandard {
			t.Fatalf("mode %q is outside the closed set", e.Mode)
		}
		if e.ErrorClass != "" && !validErrorClass(e.ErrorClass) {
			t.Fatalf("error class %q is outside the closed set", e.ErrorClass)
		}
		if e.InstallationID != testInstallation || e.SessionID != testSession {
			t.Fatal("identifiers were altered")
		}
		// OS and Arch describe the binary, not the machine.
		if e.OS == "" || e.Arch == "" {
			t.Fatal("platform fields are empty")
		}
	}
}

func validKind(k EventKind) bool {
	switch k {
	case KindRegistration, KindAppStart, KindHeartbeat, KindErrorClass:
		return true
	}
	return false
}

func validErrorClass(c ErrorClass) bool {
	switch c {
	case ErrorNetwork, ErrorAuth,
		ErrorRateLimited, ErrorServer, ErrorClient, ErrorSandbox, ErrorUnknown:
		return true
	}
	return false
}

// The serialised payload is what actually leaves the machine, so it is worth
// checking directly rather than trusting the struct definition alone.
func TestSerialisedPayloadCarriesNothingSensitive(t *testing.T) {
	r := NewReporter(nil, testInstallation, testSession, "1.0.0", nil)
	r.Record(KindErrorClass, TelemetryStandard, ErrorNetwork)

	r.mu.Lock()
	payload, err := json.Marshal(r.queue)
	r.mu.Unlock()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	// Nothing about this machine, this project, or this user may appear.
	body := strings.ToLower(string(payload))
	for _, forbidden := range machineIdentifiers(t) {
		if len(forbidden) < 4 {
			continue
		}
		if strings.Contains(body, strings.ToLower(forbidden)) {
			t.Fatalf("payload contains %q", forbidden)
		}
	}
	for _, forbidden := range []string{"/home/", "/users/", "c:\\", ".go", "prompt", "goal", "command"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("payload contains %q", forbidden)
		}
	}
}

// A queue that grew without limit would turn an outage into a memory leak.
func TestQueueIsBounded(t *testing.T) {
	r := NewReporter(nil, testInstallation, testSession, "1.0.0", nil)
	for i := 0; i < maxQueue*3; i++ {
		r.Record(KindHeartbeat, TelemetryStandard, "")
	}
	if q := len(r.queue); q != maxQueue {
		t.Fatalf("queue holds %d, want the bound %d", q, maxQueue)
	}
}

// A nil Reporter must accept and discard, so call sites need no nil checks.
func TestNilReporterIsSafe(t *testing.T) {
	var r *Reporter
	r.Record(KindAppStart, TelemetryStandard, "")
	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("nil flush: %v", err)
	}
}

// telemetrySink captures batches the client sends.
type telemetrySink struct {
	mu      sync.Mutex
	batches [][]Event
	status  int
}

func newTelemetrySink(t *testing.T) (*telemetrySink, *Client) {
	t.Helper()
	sink := &telemetrySink{status: http.StatusOK}
	client := contractClient(t, func(w http.ResponseWriter, r *http.Request) {
		sink.mu.Lock()
		status := sink.status
		sink.mu.Unlock()
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		var batch []Event
		json.NewDecoder(r.Body).Decode(&batch)
		sink.mu.Lock()
		sink.batches = append(sink.batches, batch)
		sink.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"accepted": len(batch), "submitted": len(batch)})
	})
	return sink, client
}

func (s *telemetrySink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, b := range s.batches {
		n += len(b)
	}
	return n
}

func TestFlushSendsQueuedEvents(t *testing.T) {
	sink, client := newTelemetrySink(t)
	r := NewReporter(client, testInstallation, testSession, "1.0.0", nil)

	for i := 0; i < 10; i++ {
		r.Record(KindHeartbeat, TelemetryStandard, "")
	}
	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if sink.count() != 10 {
		t.Fatalf("server received %d events, want 10", sink.count())
	}
	if len(r.queue) != 0 {
		t.Fatalf("queue not drained: %d left", len(r.queue))
	}
}

// The server refuses batches over 128, so the client must split them.
func TestFlushSplitsOversizedBatches(t *testing.T) {
	sink, client := newTelemetrySink(t)
	r := NewReporter(client, testInstallation, testSession, "1.0.0", nil)

	for i := 0; i < maxQueue; i++ {
		r.Record(KindHeartbeat, TelemetryStandard, "")
	}
	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("flush: %v", err)
	}

	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.batches) < 2 {
		t.Fatalf("expected the queue to be split, got %d batch(es)", len(sink.batches))
	}
	for i, b := range sink.batches {
		if len(b) > maxBatch {
			t.Fatalf("batch %d has %d events, over the server's limit of %d", i, len(b), maxBatch)
		}
	}
}

// A failed send must return the events to the queue, so a brief outage costs
// nothing — but the bound must still hold afterwards.
func TestFailedFlushRequeuesWithinTheBound(t *testing.T) {
	sink, client := newTelemetrySink(t)
	r := NewReporter(client, testInstallation, testSession, "1.0.0", nil)

	for i := 0; i < 20; i++ {
		r.Record(KindHeartbeat, TelemetryStandard, "")
	}
	sink.mu.Lock()
	sink.status = http.StatusServiceUnavailable
	sink.mu.Unlock()

	if err := r.Flush(context.Background()); err == nil {
		t.Fatal("a failing server produced a successful flush")
	}
	if len(r.queue) != 20 {
		t.Fatalf("events were lost on failure: %d queued, want 20", len(r.queue))
	}

	// Recovery sends them.
	sink.mu.Lock()
	sink.status = http.StatusOK
	sink.mu.Unlock()
	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("flush after recovery: %v", err)
	}
	if sink.count() != 20 {
		t.Fatalf("server received %d after recovery, want 20", sink.count())
	}
}

// An error class on a non-error event, or its absence on one, is a caller
// mistake the server would silently drop. The client normalises instead.
func TestRecordNormalisesErrorClass(t *testing.T) {
	r := NewReporter(nil, testInstallation, testSession, "1.0.0", nil)
	r.Record(KindHeartbeat, TelemetryStandard, ErrorNetwork) // class on a non-error
	r.Record(KindErrorClass, TelemetryStandard, "")          // no class on an error

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.queue[0].ErrorClass != "" {
		t.Fatalf("error class survived on a %s event", r.queue[0].Kind)
	}
	if r.queue[1].ErrorClass != ErrorUnknown {
		t.Fatalf("missing error class was not defaulted, got %q", r.queue[1].ErrorClass)
	}
}

func TestReporterConcurrentUse(t *testing.T) {
	sink, client := newTelemetrySink(t)
	_ = sink
	r := NewReporter(client, testInstallation, testSession, "1.0.0", nil)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				r.Record(KindHeartbeat, TelemetryStandard, "")
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 20; j++ {
			_ = r.Flush(context.Background())
		}
	}()
	wg.Wait()
}
