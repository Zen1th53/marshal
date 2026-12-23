package tui

import (
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/usage"
)

func enginesOnPath(t *testing.T, names ...string) {
	t.Helper()
	saved := v2ProbeParts
	t.Cleanup(func() { v2ProbeParts = saved })
	v2ProbeParts.lookPath = func(name string) (string, error) {
		if slices.Contains(names, name) {
			return "/synthetic/" + name, nil
		}
		return "", errors.New("not on PATH")
	}
}

func showReadings(w *Workspace, quotas ...usage.Quota) {
	w.usage.mu.Lock()
	w.usage.read, w.usage.quotas = true, quotas
	w.usage.mu.Unlock()
}

// The first choice of the Marshal waits for the limits of the engines that show
// their sign-in there, for five seconds at most, and only where it matters.
func TestFirstChoiceWaitsForTheLimits(t *testing.T) {
	read := func(name string) usage.Quota { return quotaLeft(name, 50, time.Now().Add(time.Hour)) }
	checking := usage.Quota{Provider: "claude", Reason: usage.CheckingLimits}
	for _, tc := range []struct {
		name    string
		engines []string
		prepare func(*testing.T, *Workspace)
		answers time.Duration // when Claude's reading comes, 0 for never
		wait    time.Duration
	}{
		{name: "one engine", engines: []string{"claude"}},
		{name: "Codex answers for itself", engines: []string{"codex"}},
		{name: "read already", engines: []string{"codex", "claude"}, prepare: func(_ *testing.T, w *Workspace) { showReadings(w, read("claude")) }},
		{name: "chosen already", engines: []string{"codex", "claude"}, prepare: func(t *testing.T, w *Workspace) {
			if err := w.savePlannerChoice(w.providerRoot(), "claude"); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "nobody reads them", engines: []string{"codex", "claude"}, prepare: func(_ *testing.T, w *Workspace) { w.polling = nil }},
		{name: "they come", engines: []string{"codex", "claude"}, answers: 1050 * time.Millisecond, wait: 1100 * time.Millisecond},
		{name: "they never come", engines: []string{"codex", "claude"}, wait: plannerReadingWait},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MARSHAL_NO_USAGE_PROBES", "")
			enginesOnPath(t, tc.engines...)
			w := pickerWorkspace(t)
			w.polling = &app.PollingService{}
			showReadings(w, checking)
			if tc.prepare != nil {
				tc.prepare(t, w)
			}
			synctest.Test(t, func(t *testing.T) {
				if tc.answers > 0 {
					time.AfterFunc(tc.answers, func() { showReadings(w, read("claude")) })
				}
				began := time.Now()
				w.awaitPlannerReadings(t.Context())
				if took := time.Since(began); took != tc.wait {
					t.Errorf("waited %s, want %s", took, tc.wait)
				}
			})
		})
	}
}

// An engine that was installed after the last look is not called missing when
// the owner chooses it.
func TestChosenEngineIsLookedForAtOnce(t *testing.T) {
	enginesOnPath(t, "codex", "claude")
	w := pickerWorkspace(t)
	installed := func(name string) bool {
		w.v2m.mu.Lock()
		defer w.v2m.mu.Unlock()
		return w.v2m.probe.Installed[name]
	}
	w.showEngine("claude")
	if installed("claude") {
		t.Fatal("looked before the first regular look")
	}
	w.v2m.mu.Lock()
	w.v2m.at, w.v2m.probe.Installed = time.Now(), map[string]bool{"codex": true}
	w.v2m.mu.Unlock()
	w.showEngine("codex")
	if installed("claude") {
		t.Fatal("looked again for an engine that is there")
	}
	w.showEngine("claude")
	if !installed("claude") || !installed("codex") {
		t.Fatal("the engine is still called missing")
	}
}

// A failure that concerns one terminal is said there and is not the project's
// failure, which every window shows.
func TestFailureOfOneTerminalStaysThere(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		every bool
	}{
		{"any failure", errors.New("the disk is full"), true},
		{"only here", errors.Join(errors.New("a sign-in to claude is already open in another terminal"), errOnlyHere), false},
	} {
		w := quitTestWorkspace(t)
		w.recordCommandResult("/harness login claude", "", tc.err)
		if quitAnswer(w) == "" || (w.boardCommandFailure().text != "") != tc.every {
			t.Errorf("%s: this window says %q, every window %q", tc.name, quitAnswer(w), w.boardCommandFailure().text)
		}
		w.Close()
	}
}
