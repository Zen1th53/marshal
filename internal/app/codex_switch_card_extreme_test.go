//go:build !governed

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

// Work held back for a spent Codex home starts on the other home after Switch,
// and after Wait on the same home once the shown reset has passed, not at the
// end of the fixed time dispatch keeps a spent model out.
func TestCodexSwitchCardAnswerReleasesHeldWork(t *testing.T) {
	setup := func(t *testing.T) (*codexCardFixture, func() string) {
		f := newCodexCardFixture(t)
		record := f.setCodexHome
		f.setCodexHome = func(dir string) { setProcessCodexHome(dir); record(dir) }
		r := &Runtime{}
		r.pollingService.Store(f.PollingService)
		ms := &MarshalService{runtime: r, ModelQuotaLeft: func(provider, model string) (int, bool, bool) {
			q, _ := usage.DispatchQuota(f.Quotas(), provider)
			left, known := codexHomeLeft(q, model, f.at)
			return left, known, q.HasModelSpecificWindows(model)
		}}
		f.at = codexShortReset.Add(-10 * time.Minute)
		f.read(1, 53, 60, 90)
		f.read(0, 0, 40, 90)
		// Every model is asked, so each gets its own hold.
		return f, func() string {
			var reasons []string
			for _, model := range []string{codexMain, codexOther} {
				if ms.markKnownEmptyFor("codex", model, f.at) {
					reasons = append(reasons, model+" is held")
				}
				if reason := ms.workerLimitReason("codex", model, f.at); reason != "" {
					reasons = append(reasons, reason)
				}
			}
			return strings.Join(reasons, "; ")
		}
	}
	t.Run("switch", func(t *testing.T) {
		f, held := setup(t)
		if held() == "" {
			t.Fatal("work started on the spent home")
		}
		card := f.card()
		if _, err := f.AnswerCodexSwitch(card.ID, card.Candidate.Label, CodexSwitchHome); err != nil {
			t.Fatal(err)
		}
		if reason := held(); reason != "" {
			t.Fatalf("still held after Switch: %s", reason)
		}
	})
	t.Run("wait", func(t *testing.T) {
		f, held := setup(t)
		card := f.card()
		if _, err := f.AnswerCodexSwitch(card.ID, card.Candidate.Label, CodexSwitchWait); err != nil {
			t.Fatal(err)
		}
		for f.at.Before(codexShortReset) {
			if held() == "" {
				t.Fatalf("work started at %s, before the reset", f.at)
			}
			f.at = f.at.Add(time.Minute)
		}
		f.at = codexShortReset.Add(time.Second)
		if reason := held(); reason != "" {
			t.Fatalf("still held after the reset: %s", reason)
		}
		if len(f.set) != 0 {
			t.Fatalf("Wait changed the home: %q", f.set)
		}
	})
}
