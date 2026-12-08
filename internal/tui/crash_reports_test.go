package tui

import (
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

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/crashsend"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// crashTUIFixture gives the TUI a crash sender on temporary folders: a fake
// Cloud counting reports, preferences under a temporary HOME (the same file
// /marshal settings writes) and one failure nobody was asked about.
func crashTUIFixture(t *testing.T) (*atomic.Int64, *crashsend.Sender, bugreport.FailureRecord) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == cloud.CrashReportPath {
			hits.Add(1)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	newSender := func() *crashsend.Sender {
		s := crashsend.New(dir, "1.2.3")
		s.Config = func() cloud.Config { return cloud.Config{Endpoint: srv.URL} }
		return s
	}
	previous := crashAskParts.sender
	crashAskParts.sender = newSender
	t.Cleanup(func() { crashAskParts.sender = previous })
	stack := []string{"github.com/Zen1th53/marshal/internal/tui.(*Workspace).handleKey"}
	rec := bugreport.FailureRecord{
		ID: bugreport.NewReportID(), Sig: bugreport.Sig(bugreport.KindPanic, "runtime.nil_deref", stack),
		Kind: bugreport.KindPanic, ErrorClass: "runtime.nil_deref", Command: "tui", Source: bugreport.SourceTUIChild,
		Stack: stack, ProjectRoot: t.TempDir(), OccurredAt: time.Now().UTC().Add(-time.Minute), Env: bugreport.CurrentEnvironment(),
	}
	data, _ := json.Marshal([]bugreport.FailureRecord{rec})
	if err := os.WriteFile(filepath.Join(dir, "failures.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return &hits, newSender(), rec
}

func waitForCrashReport(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHomeAsksAboutCrashReports(t *testing.T) {
	ready := vm.Board{NowLine: vm.NowLine{FromYou: "nothing", FromYouOK: true}, Ready: vm.Readiness{TelemetryAsk: true}}
	p := homePrimaryOf(ready, homeIn{crashAsk: "MR-ABCDEFGH"})
	if p.kind != "crash" {
		t.Fatalf("primary = %+v", p)
	}
	line, needs := homeFromYou(ready, p)
	if !needs || !strings.Contains(line, "MR-ABCDEFGH") || !strings.Contains(line, "y always send them · t this time · n never") || !strings.Contains(line, "Details in /marshal settings") {
		t.Fatalf("From you = %q", line)
	}
	for _, r := range "tn" {
		if !homeKeyShown(ready, p, r) {
			t.Errorf("%c does not act on the crash question", r)
		}
	}
	// Without the question, n is nobody's and t is the usage counts'.
	p = homePrimaryOf(ready, homeIn{})
	if p.kind != "telemetry" || homeKeyShown(ready, p, 'n') || !homeKeyShown(ready, p, 't') {
		t.Fatalf("without the question: %+v", p)
	}
	// A paused card holds From you: the question waits.
	paused := homePausedBoard()
	if p := homePrimaryOf(paused, homeIn{crashAsk: "MR-ABCDEFGH"}); p.kind == "crash" || homeKeyShown(paused, p, 'n') {
		t.Fatalf("asked over a paused card: %+v", p)
	}
}

func TestCrashAskLoadsPendingInTheBackground(t *testing.T) {
	_, _, rec := crashTUIFixture(t)
	w := emptyBoardWorkspace(t)
	w.workDir = rec.ProjectRoot
	defer w.Close()
	waitForCrashReport(t, "the question", func() bool { return w.crashAskNow() == rec.ID })
}

func TestCrashAskNotShownWithEndpointOff(t *testing.T) {
	crashTUIFixture(t)
	crashAskParts.sender = func() *crashsend.Sender {
		s := crashsend.New(t.TempDir(), "1.2.3")
		s.Config = func() cloud.Config { return cloud.Config{} }
		return s
	}
	w := emptyBoardWorkspace(t)
	defer w.Close()
	w.crashAskNow()
	time.Sleep(50 * time.Millisecond)
	if id := w.crashAskNow(); id != "" {
		t.Fatalf("asked with the endpoint off: %s", id)
	}
}

func TestCrashAskAnswers(t *testing.T) {
	for _, tc := range []struct {
		choice  crashsend.Choice
		consent string
		sent    int64
	}{
		{crashsend.ChoiceAlways, settingscatalog.CrashReportsAlways, 1},
		{crashsend.ChoiceOnce, settingscatalog.CrashReportsAsk, 1},
		{crashsend.ChoiceNever, settingscatalog.CrashReportsNever, 0},
	} {
		t.Run(string(tc.choice), func(t *testing.T) {
			hits, sender, rec := crashTUIFixture(t)
			w := emptyBoardWorkspace(t)
			w.workDir = rec.ProjectRoot
			defer w.Close()
			waitForCrashReport(t, "the question", func() bool { return w.crashAskNow() == rec.ID })
			w.chooseCrashReports(context.Background(), tc.choice)
			if w.crashAskNow() != "" {
				t.Fatal("the question stayed on the line")
			}
			waitForCrashReport(t, "the choice", func() bool { return sender.Consent() == tc.consent && hits.Load() == tc.sent })
			if p, _ := sender.Pending(); len(p) != 0 {
				t.Fatalf("asked again: %+v", p)
			}
		})
	}
}

func TestCrashReportsSettingAndWebChoice(t *testing.T) {
	hits, sender, rec := crashTUIFixture(t)
	w := emptyBoardWorkspace(t)
	w.workDir = rec.ProjectRoot
	defer w.Close()
	if usage, ok := userSettingUsage(settingscatalog.CrashReportsKey); !ok || !strings.Contains(usage, "<always|never|ask>") || !strings.Contains(usage, "next crash") {
		t.Fatalf("usage = %q %v", usage, ok)
	}
	var offered *webboard.SettingCapability
	for _, c := range w.webTeamCapabilities(context.Background()) {
		if c.Op == "team/crash-reports.choose" {
			c := c
			offered = &c
		}
	}
	if offered == nil || strings.Join(offered.Values, ",") != "always,never,ask" || offered.Target.ID != settingscatalog.CrashReportsKey {
		t.Fatalf("capability = %+v", offered)
	}
	waitForCrashReport(t, "the question", func() bool { return w.crashAskNow() == rec.ID })
	res, effect := w.webTeamEffect(context.Background(), store.WebIntent{Op: "team/crash-reports.choose", Key: settingscatalog.CrashReportsKey}, webboard.SettingPayload{Value: "always"})
	if res.Status != "done" || effect != "crash-reports-choice" {
		t.Fatalf("web choice = %+v %q", res, effect)
	}
	if sender.Consent() != settingscatalog.CrashReportsAlways || w.crashAskNow() != "" {
		t.Fatalf("consent %q, question %q", sender.Consent(), w.crashAskNow())
	}
	waitForCrashReport(t, "the report", func() bool { return hits.Load() == 1 })
	// The binding follows the saved value: the old offer is gone.
	for _, c := range w.webTeamCapabilities(context.Background()) {
		if c.Op == "team/crash-reports.choose" && c.AttemptID == offered.AttemptID {
			t.Fatal("a stale crash report choice is still offered")
		}
	}
	if _, err := w.applyUserSetting(settingscatalog.CrashReportsKey, "maybe", "owner"); err == nil {
		t.Fatal("an invalid value was saved")
	}
	if _, err := w.applyUserSetting(settingscatalog.CrashReportsKey, "never", "owner"); err != nil || sender.Consent() != settingscatalog.CrashReportsNever {
		t.Fatalf("never: %v %q", err, sender.Consent())
	}
}

// The home's keys reach the question: n answers never (y and t share the
// same path through homeYes and chooseCrashReports).
func TestCrashAskHomeKeys(t *testing.T) {
	_, sender, rec := crashTUIFixture(t)
	w := emptyBoardWorkspace(t)
	w.workDir = rec.ProjectRoot
	defer w.Close()
	w.endOpening()
	w.frameLines(80, 24)
	waitForCrashReport(t, "the question", func() bool { return w.crashAskNow() == rec.ID })
	if p := homePrimaryOf(w.boardV2(), w.homeIn()); p.kind != "crash" {
		t.Skipf("the home holds another prompt here: %+v", p)
	}
	if !w.handleHomeKey(KeyEvent{Type: KeyRune, Rune: 'n'}) {
		t.Fatal("n was not taken while the question is shown")
	}
	waitForCrashReport(t, "never", func() bool { return sender.Consent() == settingscatalog.CrashReportsNever })
	if w.handleHomeKey(KeyEvent{Type: KeyRune, Rune: 'n'}) {
		t.Fatal("n was taken with no question shown")
	}
}

func TestCrashAskLinePointsToPayloadDisclosure(t *testing.T) {
	if line := crashAskLine("MR-ABCDEFGH"); !strings.Contains(line, "/marshal settings") {
		t.Fatalf("question omits the payload details location: %s", line)
	}
}
