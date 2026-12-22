package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/crashsend"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// crashFixture points the CLI's crash sender at a fake Cloud (endpoint ""
// is switched off), temporary preferences and a terminal seam, and stores
// one sendable failure in the ring.
type crashFixture struct {
	hits   *atomic.Int64
	prefs  string
	record bugreport.FailureRecord
	sender func() *crashsend.Sender
}

func newCrashFixture(t *testing.T, endpointOn, terminal bool) *crashFixture {
	t.Helper()
	reportHome(t)
	f := &crashFixture{hits: &atomic.Int64{}, prefs: filepath.Join(t.TempDir(), "preferences.json")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == cloud.CrashReportPath {
			f.hits.Add(1)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(srv.Close)
	endpoint := ""
	if endpointOn {
		endpoint = srv.URL
	}
	previousSender, previousTerminal := crashSenderFor, crashPromptTerminal
	t.Cleanup(func() { crashSenderFor, crashPromptTerminal = previousSender, previousTerminal })
	crashSenderFor = func(dir string) *crashsend.Sender {
		s := crashsend.New(dir, "1.2.3")
		s.Config = func() cloud.Config { return cloud.Config{Endpoint: endpoint} }
		s.PreferencesPath = func() (string, error) { return f.prefs, nil }
		return s
	}
	crashPromptTerminal = func(*command) bool { return terminal }
	dir, err := bugReportDir()
	if err != nil {
		t.Fatal(err)
	}
	f.sender = func() *crashsend.Sender { return crashSenderFor(dir) }
	stack := []string{"github.com/Zen1th53/marshal/internal/app.(*Host).serve"}
	f.record = bugreport.FailureRecord{
		ID: bugreport.NewReportID(), Sig: bugreport.Sig(bugreport.KindPanic, "runtime.index_out_of_range", stack),
		Kind: bugreport.KindPanic, ErrorClass: "runtime.index_out_of_range", Command: "serve", Source: bugreport.SourceCrashFile,
		Stack: stack, ProjectRoot: t.TempDir(), OccurredAt: time.Now().UTC().Add(-time.Minute), Env: bugreport.CurrentEnvironment(),
	}
	data, _ := json.Marshal([]bugreport.FailureRecord{f.record})
	if err := os.WriteFile(filepath.Join(dir, "failures.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *crashFixture) consent() string { return f.sender().Consent() }

// run executes args in a fresh project and returns stderr.
func (f *crashFixture) run(t *testing.T, input string, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	Execute(context.Background(), f.record.ProjectRoot, args, strings.NewReader(input), &stdout, &stderr)
	return stdout.String() + stderr.String()
}

func TestCrashReportQuestionAlwaysIsSavedAndSent(t *testing.T) {
	f := newCrashFixture(t, true, true)
	out := f.run(t, "a\n", "run")
	if !strings.Contains(out, crashsend.Question([]bugreport.FailureRecord{f.record})) || !strings.Contains(out, "[a] always") {
		t.Fatalf("no question:\n%s", out)
	}
	if !strings.Contains(out, crashsend.Outcome(crashsend.ChoiceAlways)) {
		t.Fatalf("no outcome:\n%s", out)
	}
	if f.consent() != settingscatalog.CrashReportsAlways {
		t.Fatalf("consent = %q", f.consent())
	}
	if f.hits.Load() != 1 {
		t.Fatalf("crash reports sent = %d", f.hits.Load())
	}
	// Asked once: the next start neither asks nor sends it again.
	out = f.run(t, "a\n", "run")
	if strings.Contains(out, "Send anonymous crash reports") || f.hits.Load() != 1 {
		t.Fatalf("asked or sent again (%d):\n%s", f.hits.Load(), out)
	}
}

func TestCrashReportQuestionThisTimeAndNever(t *testing.T) {
	f := newCrashFixture(t, true, true)
	f.run(t, "t\n", "run")
	if f.consent() != settingscatalog.CrashReportsAsk || f.hits.Load() != 1 {
		t.Fatalf("this time: consent %q, sent %d", f.consent(), f.hits.Load())
	}

	g := newCrashFixture(t, true, true)
	out := g.run(t, "n\n", "run")
	if g.consent() != settingscatalog.CrashReportsNever || g.hits.Load() != 0 {
		t.Fatalf("never: consent %q, sent %d", g.consent(), g.hits.Load())
	}
	if !strings.Contains(out, crashsend.Outcome(crashsend.ChoiceNever)) {
		t.Fatalf("never outcome:\n%s", out)
	}
}

func TestCrashReportNotAskedWithoutTerminalOrOnMachinePaths(t *testing.T) {
	f := newCrashFixture(t, true, false)
	if out := f.run(t, "a\n", "run"); strings.Contains(out, "Send anonymous crash reports") {
		t.Fatalf("asked without a terminal:\n%s", out)
	}
	if f.consent() != settingscatalog.CrashReportsAsk || f.hits.Load() != 0 {
		t.Fatalf("non-TTY: consent %q, sent %d", f.consent(), f.hits.Load())
	}

	g := newCrashFixture(t, true, true)
	for _, args := range [][]string{{"--json", "run"}, {"--json", "tui"}, {"mcp", "status"}, {"status"}} {
		if out := g.run(t, "a\n", args...); strings.Contains(out, "Send anonymous crash reports") {
			t.Fatalf("%v asked:\n%s", args, out)
		}
	}
	if g.consent() != settingscatalog.CrashReportsAsk || g.hits.Load() != 0 {
		t.Fatalf("machine paths: consent %q, sent %d", g.consent(), g.hits.Load())
	}
	// The failure is still unasked, for the TUI or a later terminal start.
	if p, _ := g.sender().Pending(); len(p) != 1 {
		t.Fatalf("pending = %+v", p)
	}
}

func TestCrashReportEndpointOffAsksAndSendsNothing(t *testing.T) {
	f := newCrashFixture(t, false, true)
	if err := f.sender().SetConsent(settingscatalog.CrashReportsAlways, "owner"); err != nil {
		t.Fatal(err)
	}
	out := f.run(t, "a\n", "run")
	if strings.Contains(out, "Send anonymous crash reports") || f.hits.Load() != 0 {
		t.Fatalf("endpoint off: sent %d\n%s", f.hits.Load(), out)
	}
}

func TestCrashReportAlwaysSendsWithoutAsking(t *testing.T) {
	f := newCrashFixture(t, true, false)
	if err := f.sender().SetConsent(settingscatalog.CrashReportsAlways, "owner"); err != nil {
		t.Fatal(err)
	}
	out := f.run(t, "", "run")
	if strings.Contains(out, "Send anonymous crash reports") || f.hits.Load() != 1 {
		t.Fatalf("always: sent %d\n%s", f.hits.Load(), out)
	}
}

func TestCrashReportNeverSendsNothing(t *testing.T) {
	f := newCrashFixture(t, true, true)
	if err := f.sender().SetConsent(settingscatalog.CrashReportsNever, "owner"); err != nil {
		t.Fatal(err)
	}
	out := f.run(t, "a\n", "run")
	if strings.Contains(out, "Send anonymous crash reports") || f.hits.Load() != 0 {
		t.Fatalf("never: sent %d\n%s", f.hits.Load(), out)
	}
}

func TestCrashReportHookQueuesRecoveredPanic(t *testing.T) {
	f := newCrashFixture(t, true, false)
	if err := f.sender().SetConsent(settingscatalog.CrashReportsAlways, "owner"); err != nil {
		t.Fatal(err)
	}
	s := f.sender()
	remove := s.Install()
	defer remove()
	c := &command{root: t.TempDir(), stderr: &bytes.Buffer{}}
	c.reportPanic([]string{"status"}, "boom")
	if result := s.Flush(context.Background()); result.Sent != 1 || f.hits.Load() != 1 {
		t.Fatalf("flushing a recovered panic sent %d reports (%+v)", f.hits.Load(), result)
	}
}

func TestReadLineStopsAtNewline(t *testing.T) {
	r := strings.NewReader(" t \nrest")
	if got := readLine(r); got != "t" {
		t.Fatalf("readLine = %q", got)
	}
	rest := make([]byte, 8)
	n, _ := r.Read(rest)
	if string(rest[:n]) != "rest" {
		t.Fatalf("readLine took more than its line: %q", rest[:n])
	}
}

func TestCrashReportUnrelatedFailureIsNotAskedWhenControlCentreRefuses(t *testing.T) {
	// This start is refused by the setup. An earlier failure can wait for
	// the matching project's Board instead of being asked here.
	f := newCrashFixture(t, true, true)
	out := f.run(t, "t\n", "tui")
	if strings.Contains(out, "Send anonymous crash reports") || f.hits.Load() != 0 {
		t.Fatalf("an unrelated failure was asked about or sent (%d):\n%s", f.hits.Load(), out)
	}
	if f.consent() != settingscatalog.CrashReportsAsk {
		t.Fatalf("this time was saved: %q", f.consent())
	}
	// Without a terminal the launcher neither asks nor sends.
	g := newCrashFixture(t, true, false)
	if out := g.run(t, "a\n", "tui"); strings.Contains(out, "Send anonymous crash reports") || g.hits.Load() != 0 {
		t.Fatalf("non-TTY launcher: sent %d\n%s", g.hits.Load(), out)
	}
}
