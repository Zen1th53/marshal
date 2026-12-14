package crashsend

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// fakeCloud is the Community Cloud's crash endpoint: it answers each POST
// with the next status in statuses (the last one repeats).
type fakeCloud struct {
	mu         sync.Mutex
	statuses   []int
	retryAfter string
	bodies     [][]byte
	headers    []http.Header
	srv        *httptest.Server
}

func newFakeCloud(t *testing.T, statuses ...int) *fakeCloud {
	t.Helper()
	f := &fakeCloud{statuses: statuses}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != cloud.CrashReportPath || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.bodies = append(f.bodies, body)
		f.headers = append(f.headers, r.Header.Clone())
		status := f.statuses[0]
		if len(f.statuses) > 1 {
			f.statuses = f.statuses[1:]
		}
		retry := f.retryAfter
		f.mu.Unlock()
		if retry != "" {
			w.Header().Set("Retry-After", retry)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"status":"x"}`)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeCloud) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.bodies)
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

// testSender is a Sender on temporary folders with a fake clock, pointed at
// endpoint ("" = switched off).
func testSender(t *testing.T, endpoint string) (*Sender, *clock) {
	t.Helper()
	dir := t.TempDir()
	prefs := filepath.Join(t.TempDir(), "preferences.json")
	c := &clock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	s := &Sender{
		Dir:             dir,
		Now:             c.now,
		Config:          func() cloud.Config { return cloud.Config{Endpoint: endpoint} },
		PreferencesPath: func() (string, error) { return prefs, nil },
		Version:         "1.2.3",
	}
	return s, c
}

func setConsent(t *testing.T, s *Sender, value string) {
	t.Helper()
	if err := s.SetConsent(value, "owner"); err != nil {
		t.Fatal(err)
	}
}

// record is a failure record as the ring stores it, with a fixed
// environment (no tmux or provider lookups).
func record(t *testing.T, at time.Time, class string) bugreport.FailureRecord {
	t.Helper()
	stack := []string{"github.com/Zen1th53/marshal/internal/tui.(*Workspace).handleKey", "github.com/Zen1th53/marshal/internal/cli.Execute"}
	return bugreport.FailureRecord{
		ID: bugreport.NewReportID(), Sig: bugreport.Sig(bugreport.KindPanic, class, stack),
		Kind: bugreport.KindPanic, ErrorClass: class, Command: "tui", ExitCode: 2,
		Source: bugreport.SourceRecover, Stack: stack, OccurredAt: at,
		ProjectRoot: "/Users/alice/secret-project",
		Env: bugreport.Environment{
			Version: "0.7.0", Commit: "abcdef1", BuildDate: "2026-12-01T00:00:00Z", Edition: "default",
			SchemaVersion: "112", OS: "darwin", Arch: "arm64", GoVersion: "go1.26.0", TmuxVersion: "3.5a",
			TermProgram: "iTerm.app", Providers: []bugreport.Provider{{Name: "claude", Version: "2.1.0", Login: "logged_in"}},
		},
	}
}

// writeRing stores records as the machine ring does.
func writeRing(t *testing.T, s *Sender, records ...bugreport.FailureRecord) {
	t.Helper()
	data, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "failures.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func queued(t *testing.T, s *Sender) []string {
	t.Helper()
	state, err := s.load()
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(state.Queue))
	for _, entry := range state.Queue {
		ids = append(ids, entry.ID)
	}
	return ids
}

func TestAlwaysQueuesAndSendsTheV1PayloadOnce(t *testing.T) {
	f := newFakeCloud(t, http.StatusAccepted)
	s, c := testSender(t, f.srv.URL)
	setConsent(t, s, settingscatalog.CrashReportsAlways)
	rec := record(t, c.now(), "runtime.nil_deref")
	s.OnRecord(rec)
	if ids := queued(t, s); len(ids) != 1 || ids[0] != rec.ID {
		t.Fatalf("queue = %v", ids)
	}
	if f.count() != 0 {
		t.Fatal("the failure hook sent on its own")
	}
	res := s.Flush(context.Background())
	if res.Sent != 1 || f.count() != 1 {
		t.Fatalf("flush = %+v, requests %d", res, f.count())
	}
	wantBytes, _ := bugreport.AutoPayload(rec)
	if encoded, _ := wantBytes.Marshal(); !bytes.Equal(f.bodies[0], encoded) {
		t.Fatalf("the bytes sent are not the bytes validated:\n%s\n%s", f.bodies[0], encoded)
	}
	var got bugreport.Payload
	if err := json.Unmarshal(f.bodies[0], &got); err != nil {
		t.Fatalf("invalid payload JSON: %v\n%s", err, f.bodies[0])
	}
	if got.ReportID != rec.ID || got.Sig != wantBytes.Sig || got.Kind != "panic" || got.OccurredAt != "2026-12-07T12:00:00Z" {
		t.Fatalf("payload = %+v", got)
	}
	if strings.Contains(string(f.bodies[0]), "secret-project") || strings.Contains(string(f.bodies[0]), "alice") {
		t.Fatalf("payload leaks the project root: %s", f.bodies[0])
	}
	h := f.headers[0]
	if h.Get("Content-Type") != "application/json" || h.Get("Authorization") != "" || h.Get("Cookie") != "" {
		t.Fatalf("headers = %v", h)
	}
	// The same id is never sent again: not from the hook, not from Enqueue.
	s.OnRecord(rec)
	if n, _ := s.Enqueue(rec); n != 0 || len(queued(t, s)) != 0 {
		t.Fatal("a sent report was queued again")
	}
	if res := s.Flush(context.Background()); res.Sent != 0 || f.count() != 1 {
		t.Fatalf("second flush = %+v, requests %d", res, f.count())
	}
}

func TestRejectedReportsAreDropped(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusRequestEntityTooLarge} {
		f := newFakeCloud(t, status)
		s, c := testSender(t, f.srv.URL)
		setConsent(t, s, settingscatalog.CrashReportsAlways)
		s.OnRecord(record(t, c.now(), "runtime.nil_deref"))
		if res := s.Flush(context.Background()); res.Dropped != 1 || len(queued(t, s)) != 0 {
			t.Fatalf("%d: flush = %+v queue %v", status, res, queued(t, s))
		}
		c.advance(48 * time.Hour)
		s.Flush(context.Background())
		if f.count() != 1 {
			t.Fatalf("%d: a rejected report was retried", status)
		}
	}
}

func TestRateLimitedWaitsForRetryAfterAndStopsThePass(t *testing.T) {
	f := newFakeCloud(t, http.StatusTooManyRequests, http.StatusAccepted)
	f.retryAfter = "3600"
	s, c := testSender(t, f.srv.URL)
	setConsent(t, s, settingscatalog.CrashReportsAlways)
	s.OnRecord(record(t, c.now(), "runtime.nil_deref"))
	s.OnRecord(record(t, c.now(), "runtime.index_out_of_range"))
	res := s.Flush(context.Background())
	if res.Retry != 1 || f.count() != 1 || len(queued(t, s)) != 2 {
		t.Fatalf("429: flush = %+v requests %d queue %v", res, f.count(), queued(t, s))
	}
	c.advance(30 * time.Minute) // past the 1-minute backoff, before Retry-After
	f.mu.Lock()
	f.retryAfter = ""
	f.mu.Unlock()
	s.Flush(context.Background())
	if f.count() != 2 {
		// The second entry was not attempted in the 429 pass, so it is due.
		t.Fatalf("requests = %d", f.count())
	}
	c.advance(31 * time.Minute)
	s.Flush(context.Background())
	if f.count() != 3 || len(queued(t, s)) != 0 {
		t.Fatalf("after Retry-After: requests %d queue %v", f.count(), queued(t, s))
	}
}

func TestServerErrorsRetryWithBackoffThenGiveUp(t *testing.T) {
	f := newFakeCloud(t, http.StatusInternalServerError)
	s, c := testSender(t, f.srv.URL)
	setConsent(t, s, settingscatalog.CrashReportsAlways)
	s.OnRecord(record(t, c.now(), "runtime.nil_deref"))
	s.Flush(context.Background())
	s.Flush(context.Background()) // not due yet
	if f.count() != 1 {
		t.Fatalf("retried before its backoff: %d", f.count())
	}
	for i := 0; i < maxAttempts+2; i++ {
		c.advance(25 * time.Hour)
		s.Flush(context.Background())
	}
	ids := s.Undelivered(false)
	if len(ids) != 1 || len(s.Undelivered(true)) != 1 {
		t.Fatalf("missing drop: %v", ids)
	}
	if err := s.AcknowledgeReport(ids); err != nil || len(s.Undelivered(false)) != 0 || len(s.Undelivered(true)) != 1 {
		t.Fatalf("notices not independent: %v", err)
	}
	if f.count() != maxAttempts || len(queued(t, s)) != 0 {
		t.Fatalf("attempts %d (want %d), queue %v", f.count(), maxAttempts, queued(t, s))
	}
}

func TestUnreachableServerKeepsTheReport(t *testing.T) {
	f := newFakeCloud(t, http.StatusAccepted)
	url := f.srv.URL
	f.srv.Close()
	s, c := testSender(t, url)
	setConsent(t, s, settingscatalog.CrashReportsAlways)
	s.OnRecord(record(t, c.now(), "runtime.nil_deref"))
	if res := s.Flush(context.Background()); res.Retry != 1 || len(queued(t, s)) != 1 {
		t.Fatalf("flush = %+v queue %v", res, queued(t, s))
	}
}

func TestEndpointOffNeitherAsksQueuesNorSends(t *testing.T) {
	f := newFakeCloud(t, http.StatusAccepted)
	s, c := testSender(t, "") // MARSHAL_CLOUD_ENDPOINT=off resolves to no endpoint
	setConsent(t, s, settingscatalog.CrashReportsAlways)
	rec := record(t, c.now(), "runtime.nil_deref")
	writeRing(t, s, rec)
	s.OnRecord(rec)
	if n, _ := s.Catchup(); n != 0 || len(queued(t, s)) != 0 {
		t.Fatal("queued with the endpoint off")
	}
	setConsent(t, s, settingscatalog.CrashReportsAsk)
	if p, _ := s.Pending(); len(p) != 0 {
		t.Fatal("asked with the endpoint off")
	}
	// A report queued before the endpoint was switched off stays unsent.
	s.Config = func() cloud.Config { return cloud.Config{Endpoint: f.srv.URL} }
	if err := s.Decide(ChoiceOnce, []bugreport.FailureRecord{rec}, "owner"); err != nil {
		t.Fatal(err)
	}
	s.Config = func() cloud.Config { return cloud.Config{} }
	if res := s.Flush(context.Background()); !res.Skipped || f.count() != 0 {
		t.Fatalf("sent with the endpoint off: %+v", res)
	}
}

func TestEndpointOffParity(t *testing.T) {
	for _, v := range []string{"off", "OFF", " none ", "disabled", "0", "false", "", "https://example.test"} {
		t.Setenv(cloud.EnvEndpoint, v)
		cfgOff := !cloud.LoadConfig().Enabled() && !cloud.LoadConfig().DevelopmentBuild
		if got := settingscatalog.CrashReportsEndpointOff(v); got != cfgOff {
			t.Errorf("%q: settings says off=%v, cloud says off=%v", v, got, cfgOff)
		}
	}
}

func TestNeverSendsNothingAndDropsTheQueue(t *testing.T) {
	f := newFakeCloud(t, http.StatusAccepted)
	s, c := testSender(t, f.srv.URL)
	setConsent(t, s, settingscatalog.CrashReportsAlways)
	s.OnRecord(record(t, c.now(), "runtime.nil_deref"))
	setConsent(t, s, settingscatalog.CrashReportsNever)
	s.OnRecord(record(t, c.now(), "runtime.index_out_of_range"))
	if res := s.Flush(context.Background()); !res.Skipped || f.count() != 0 || len(queued(t, s)) != 0 {
		t.Fatalf("never: flush %+v requests %d queue %v", res, f.count(), queued(t, s))
	}
	writeRing(t, s, record(t, c.now(), "runtime.nil_deref"))
	if p, _ := s.Pending(); len(p) != 0 {
		t.Fatal("never still asks")
	}
	if n, _ := s.Catchup(); n != 0 {
		t.Fatal("never caught up")
	}
}

func TestUnsetConsentAsksOnceAndSendsNothingUntilAnswered(t *testing.T) {
	f := newFakeCloud(t, http.StatusAccepted)
	s, c := testSender(t, f.srv.URL)
	if s.Consent() != settingscatalog.CrashReportsAsk {
		t.Fatalf("default consent %q", s.Consent())
	}
	first := record(t, c.now().Add(-time.Hour), "runtime.nil_deref")
	s.OnRecord(first)
	if len(queued(t, s)) != 0 {
		t.Fatal("queued without consent")
	}
	if res := s.Flush(context.Background()); f.count() != 0 {
		t.Fatalf("sent without consent: %+v", res)
	}
	old := record(t, c.now().Add(-30*24*time.Hour), "runtime.nil_deref")
	tmux := record(t, c.now(), "start.tmux_missing")
	tmux.Kind = bugreport.KindStartFailed
	writeRing(t, s, old, first, tmux)
	pending, err := s.Pending()
	if err != nil || len(pending) != 1 || pending[0].ID != first.ID {
		t.Fatalf("pending = %+v, %v", pending, err)
	}
	if q := Question(pending); !strings.Contains(q, first.ID) || !strings.Contains(q, "Never file paths") {
		t.Fatalf("question = %q", q)
	}

	// This time: queued and sent, nothing remembered, nothing asked again
	// about the same failure.
	if err := s.Decide(ChoiceOnce, pending, "owner"); err != nil {
		t.Fatal(err)
	}
	if s.Consent() != settingscatalog.CrashReportsAsk {
		t.Fatal("this time was remembered")
	}
	if p, _ := s.Pending(); len(p) != 0 {
		t.Fatal("asked twice about one failure")
	}
	s.Flush(context.Background())
	if f.count() != 1 {
		t.Fatalf("this time did not send: %d", f.count())
	}

	// A new failure asks again; not now sends nothing and does not ask
	// about it again.
	second := record(t, c.now(), "runtime.index_out_of_range")
	writeRing(t, s, first, second)
	pending, _ = s.Pending()
	if len(pending) != 1 || pending[0].ID != second.ID {
		t.Fatalf("second pending = %+v", pending)
	}
	if err := s.Decide(ChoiceNotNow, pending, "owner"); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Pending(); len(p) != 0 || len(queued(t, s)) != 0 {
		t.Fatal("not now queued or asked again")
	}

	// Always is remembered and queues what it was asked about.
	third := record(t, c.now(), "fatal.concurrent_map")
	writeRing(t, s, first, second, third)
	pending, _ = s.Pending()
	if err := s.Decide(ChoiceAlways, pending, "owner"); err != nil {
		t.Fatal(err)
	}
	if s.Consent() != settingscatalog.CrashReportsAlways || len(queued(t, s)) != 1 {
		t.Fatalf("always: consent %q queue %v", s.Consent(), queued(t, s))
	}
	// Never is remembered and drops the queue.
	if err := s.Decide(ChoiceNever, nil, "owner"); err != nil {
		t.Fatal(err)
	}
	if s.Consent() != settingscatalog.CrashReportsNever || len(queued(t, s)) != 0 {
		t.Fatalf("never: consent %q queue %v", s.Consent(), queued(t, s))
	}
}

func TestCatchupQueuesUnhandledRecordsUnderAlways(t *testing.T) {
	f := newFakeCloud(t, http.StatusAccepted)
	s, c := testSender(t, f.srv.URL)
	rec := record(t, c.now(), "runtime.nil_deref")
	writeRing(t, s, rec)
	if n, _ := s.Catchup(); n != 0 {
		t.Fatal("caught up without consent")
	}
	setConsent(t, s, settingscatalog.CrashReportsAlways)
	if n, _ := s.Catchup(); n != 1 {
		t.Fatal("always did not catch up")
	}
	if n, _ := s.Catchup(); n != 0 {
		t.Fatal("caught up twice")
	}
}

func TestFlushWithAnEmptyQueueWritesNothing(t *testing.T) {
	f := newFakeCloud(t, http.StatusAccepted)
	for _, consent := range []string{settingscatalog.CrashReportsAsk, settingscatalog.CrashReportsNever, settingscatalog.CrashReportsAlways} {
		s, _ := testSender(t, f.srv.URL)
		setConsent(t, s, consent)
		if res := s.Flush(context.Background()); !res.Skipped {
			t.Fatalf("%s: %+v", consent, res)
		}
		if _, err := os.Stat(filepath.Join(s.Dir, "crash-send.json")); !os.IsNotExist(err) {
			t.Fatalf("%s: an empty flush wrote the queue file (%v)", consent, err)
		}
	}
	if f.count() != 0 {
		t.Fatal("an empty flush sent")
	}
}

func TestQueueIsCapped(t *testing.T) {
	s, c := testSender(t, "http://127.0.0.1:1")
	setConsent(t, s, settingscatalog.CrashReportsAlways)
	var last string
	for i := 0; i < maxQueue+5; i++ {
		rec := record(t, c.now(), "runtime.nil_deref")
		last = rec.ID
		s.OnRecord(rec)
	}
	ids := queued(t, s)
	if len(ids) != maxQueue || ids[len(ids)-1] != last {
		t.Fatalf("queue len %d", len(ids))
	}
	info, err := os.Stat(filepath.Join(s.Dir, "crash-send.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("queue file mode: %v %v", info, err)
	}
}

func TestOnlyOneFlushAtATime(t *testing.T) {
	f := newFakeCloud(t, http.StatusAccepted)
	s, c := testSender(t, f.srv.URL)
	setConsent(t, s, settingscatalog.CrashReportsAlways)
	s.OnRecord(record(t, c.now(), "runtime.nil_deref"))
	// Another process holds the flush lock.
	unlock, err := lockFile(s.flushPath(), false)
	if err != nil {
		t.Fatal(err)
	}
	other := &Sender{Dir: s.Dir, Now: s.Now, Config: s.Config, PreferencesPath: s.PreferencesPath}
	if res := other.Flush(context.Background()); !res.Skipped || f.count() != 0 {
		t.Skipf("advisory locks are per process here: %+v", res)
	}
	unlock()
	if res := s.Flush(context.Background()); res.Sent != 1 {
		t.Fatalf("flush after unlock = %+v", res)
	}
}

func TestFlushAsyncAndWait(t *testing.T) {
	f := newFakeCloud(t, http.StatusAccepted)
	s, c := testSender(t, f.srv.URL)
	setConsent(t, s, settingscatalog.CrashReportsAlways)
	s.OnRecord(record(t, c.now(), "runtime.nil_deref"))
	s.FlushAsync(context.Background())
	s.Wait(5 * time.Second)
	if f.count() != 1 {
		t.Fatalf("requests = %d", f.count())
	}
}

func TestInstallHooksTheRing(t *testing.T) {
	f := newFakeCloud(t, http.StatusAccepted)
	s, c := testSender(t, f.srv.URL)
	setConsent(t, s, settingscatalog.CrashReportsAlways)
	remove := s.Install()
	defer remove()
	ring := &bugreport.Ring{Dir: s.Dir, Now: c.now}
	rec, err := ring.Record(bugreport.Failure{Kind: bugreport.KindUpdateFailed, ErrorClass: "update.install", Command: "update"})
	if err != nil {
		t.Fatal(err)
	}
	if ids := queued(t, s); len(ids) != 1 || ids[0] != rec.ID {
		t.Fatalf("queue = %v", ids)
	}
}

func TestParseAnswer(t *testing.T) {
	for in, want := range map[string]Choice{"a": ChoiceAlways, "Always": ChoiceAlways, "t": ChoiceOnce, " this time ": ChoiceOnce, "n": ChoiceNever, "never": ChoiceNever, "": ChoiceNotNow, "maybe": ChoiceNotNow} {
		if got := ParseAnswer(in); got != want {
			t.Errorf("ParseAnswer(%q) = %s, want %s", in, got, want)
		}
	}
}

type countingCrashClient int

func (c *countingCrashClient) SendCrashReport(context.Context, []byte) (cloud.CrashResult, error) {
	*c = *c + 1
	return cloud.CrashResult{Outcome: cloud.CrashAccepted}, nil
}

func TestCatchupNeverSendsCrashesRecordedUnderOptOut(t *testing.T) {
	for _, optOut := range []string{"never", "endpoint_off"} {
		t.Run(optOut, func(t *testing.T) {
			s, clock := testSender(t, "https://crashes.example.test")
			var client countingCrashClient
			s.NewClient = func(string) (Client, error) { return &client, nil }
			if optOut == "never" {
				setConsent(t, s, settingscatalog.CrashReportsNever)
			} else {
				setConsent(t, s, settingscatalog.CrashReportsAlways)
				s.Config = func() cloud.Config { return cloud.Config{} }
			}
			rec := record(t, clock.now(), "runtime.nil_deref")
			writeRing(t, s, rec)
			s.OnRecord(rec)
			clock.advance(48 * time.Hour)
			setConsent(t, s, settingscatalog.CrashReportsAsk)
			s.Config = func() cloud.Config { return cloud.Config{Endpoint: "https://crashes.example.test"} }
			pending, err := s.Pending()
			if err != nil || len(pending) > 0 {
				t.Errorf("pending = %+v, %v", pending, err)
			}
			setConsent(t, s, settingscatalog.CrashReportsAlways)
			n, err := s.Catchup()
			res := s.Flush(context.Background())
			if err != nil || n != 0 || res.Sent != 0 || client != 0 {
				t.Fatalf("catchup = %d, %v, flush = %+v, sends = %d", n, err, res, client)
			}
		})
	}
}

func TestCrashQuestionDisclosesPayloadCategories(t *testing.T) {
	question := Question([]bugreport.FailureRecord{record(t, time.Now(), "runtime.nil_deref")})
	for _, want := range []string{"error class", "commit", "build date", "edition", "state schema", "CPU", "WSL", "Go and tmux", "terminal", "provider CLIs", "signed-in", "Marshal function", "time to the minute"} {
		if !strings.Contains(question, want) {
			t.Errorf("question omits %q", want)
		}
	}
}

func TestDelayedCrashImportUsesOriginalOptOut(t *testing.T) {
	for _, optOut := range []string{"never", "endpoint_off", "eligible"} {
		t.Run(optOut, func(t *testing.T) {
			s, c := testSender(t, "https://crashes.example.test")
			c.t = time.Now().UTC()
			var client countingCrashClient
			s.NewClient = func(string) (Client, error) { return &client, nil }
			initial := settingscatalog.CrashReportsAsk
			if optOut == "never" {
				initial = settingscatalog.CrashReportsNever
			}
			setConsent(t, s, initial)
			prefsPath, _ := s.preferencesPath()
			prefs, err := settingscatalog.ReadPreferences(prefsPath)
			if err != nil {
				t.Fatal(err)
			}
			exited := c.now().Truncate(time.Minute).Add(-time.Minute)
			for i := range prefs.Changes {
				prefs.Changes[i].At = exited.Add(-time.Minute)
			}
			data, err := json.Marshal(prefs)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(prefsPath, data, 0o600); err != nil {
				t.Fatal(err)
			}
			setConsent(t, s, settingscatalog.CrashReportsAlways)
			path := filepath.Join(s.Dir, "crash-fake.log")
			trace := "--- marshal-crash {\"kind\":\"serve\",\"reports_enabled\":" +
				map[bool]string{true: "true", false: "false"}[optOut != "endpoint_off"] + "}\n" +
				"panic: fake private message\n\ngoroutine 1 [running]:\n" +
				"github.com/Zen1th53/marshal/internal/cli.Execute(...)\n\t/fake/path.go:10\n"
			if err := os.WriteFile(path, []byte(trace), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, exited, exited); err != nil {
				t.Fatal(err)
			}
			ring := &bugreport.Ring{Dir: s.Dir}
			records, err := ring.ImportCrashes()
			if err != nil || len(records) != 1 {
				t.Fatalf("import = %+v, %v", records, err)
			}
			n, err := s.Catchup()
			res := s.Flush(context.Background())
			want := 0
			if optOut == "eligible" {
				want = 1
			}
			if err != nil || n != want || res.Sent != want || int(client) != want {
				t.Fatalf("catchup = %d, %v, flush = %+v, sends = %d; want %d", n, err, res, client, want)
			}
		})
	}
}

func TestCatchupKeepsOldRecordsWithoutOptOutProvenanceLocal(t *testing.T) {
	s, c := testSender(t, "https://crashes.example.test")
	setConsent(t, s, settingscatalog.CrashReportsAlways)
	rec := record(t, c.now(), "runtime.nil_deref")
	data, err := json.Marshal([]bugreport.FailureRecord{rec})
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte(`,"auto_report_blocked":false`), nil, 1)
	if err := os.WriteFile(filepath.Join(s.Dir, "failures.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := s.Catchup()
	if err != nil || n != 0 {
		t.Fatalf("catchup = %d, %v", n, err)
	}
}
