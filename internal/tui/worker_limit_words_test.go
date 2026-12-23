package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The card of a Manual step at its provider's limit offers what is possible:
// a move only when something else can take the step, a time only when the
// provider named one.
func TestCardOfAStepAtItsLimit(t *testing.T) {
	now := time.Date(2026, 5, 4, 9, 0, 0, 0, time.Local)
	reset := now.Add(90 * time.Minute)
	for name, tc := range map[string]struct {
		ask    marshal.LimitAsk
		title  string
		keys   string
		labels []string
		says   []string
		not    string
	}{
		"another provider and a reset": {
			marshal.LimitAsk{ID: "1", Stage: "build", From: "codex", To: "claude", ResetAt: reset},
			"Codex has no limit left", "ywx", []string{"Move to Claude", "Wait for the reset at 10:30", "Stop"},
			[]string{"The build of T1 stopped. Marshal moved nothing.", "Move: only the build of T1 goes to Claude.", "starts again on Codex after the reset"}, "No other provider",
		},
		"no reset time": {
			marshal.LimitAsk{ID: "2", Stage: "review", From: "codex", To: "claude"},
			"Codex has no limit left", "ywx", []string{"Move to Claude", "Wait", "Stop"},
			[]string{"The review of T1 stopped.", "Codex named no reset time, so start the review of T1 again when you want."}, "Reset",
		},
		"nothing else can take it": {
			marshal.LimitAsk{ID: "3", Stage: "build", From: "codex", ResetAt: reset},
			"Codex has no limit left", "wx", []string{"Wait for the reset at 10:30", "Stop"},
			[]string{"No other provider that is turned on can take it now."}, "Move:",
		},
		"another model of the same provider": {
			marshal.LimitAsk{ID: "4", Stage: "check", From: "agy", FromModel: "model-a", To: "agy", ToModel: "model-b"},
			"Antigravity has no limit left for model-a", "ywx", []string{"Move to model-b on Antigravity", "Wait", "Stop"},
			[]string{"The final check stopped.", "only the final check goes to model-b on Antigravity"}, "No other provider",
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := workerLimitDecision(limitQuestion{run: "RUN-1", task: "T1", ask: tc.ask}, now)
			keys, labels := "", []string{}
			for _, a := range d.card.Actions {
				keys, labels = keys+a.Key, append(labels, a.Label)
			}
			if d.card.Title != tc.title || keys != tc.keys || strings.Join(labels, "|") != strings.Join(tc.labels, "|") {
				t.Errorf("the card: %q, keys %q, %q", d.card.Title, keys, labels)
			}
			text := d.card.Summary + "\n" + d.card.ChangedNote
			for _, line := range d.card.Lines {
				text += "\n" + line.Label + " " + line.Text
			}
			for _, want := range tc.says {
				if !strings.Contains(text, want) {
					t.Errorf("it does not say %q:\n%s", want, text)
				}
			}
			if strings.Contains(text, tc.not) {
				t.Errorf("it says %q:\n%s", tc.not, text)
			}
			if !strings.Contains(text, "Work done so far is kept.") || !strings.Contains(d.key, tc.ask.ID) {
				t.Errorf("key %q:\n%s", d.key, text)
			}
			for _, a := range d.card.Actions {
				if workerLimitChoice(a.Key) == "" {
					t.Errorf("the key %q does nothing", a.Key)
				}
			}
		})
	}
}

// A step whose owner chose to wait starts once, a little after the reset, also
// when Marshal was started again in between.
func TestWaitingStepStartsOnceAfterTheReset(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-limit-wait", false)
	enableManualPlanningForTest(t, w)
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	reset := time.Now().Add(-time.Hour)
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, State: marshal.Verifying, Settings: settings, Tasks: []marshal.Task{{PlanTaskID: "one", State: marshal.Merged}},
		LimitAsk: &marshal.LimitAsk{ID: "limit-ask-1", Stage: "check", From: "codex", ResetAt: reset, Answer: marshal.LimitWait}}
	const id = "RUN-waits"
	if _, err := rt.Store().SetMarshalRun(t.Context(), rt.ProjectID(), id, run, 0); err != nil {
		t.Fatal(err)
	}
	panel := newMarshalPanel(id, "codex", run, "")
	waits := func() bool {
		t.Helper()
		record, err := rt.Store().GetMarshalRun(t.Context(), rt.ProjectID(), id)
		if err != nil {
			t.Fatal(err)
		}
		return record.Value.LimitAsk != nil
	}
	const released = "The limit of Codex was due back: the final check starts again."
	w.startLimitWaits(panel, reset.Add(limitWaitGrace-time.Second))
	w.startLimitWaits(panel, reset.Add(limitWaitGrace))
	w.startLimitWaits(panel, reset.Add(limitWaitGrace))
	chatWaitFor(t, "the question to close", func() bool { return !waits() })
	chatWaitFor(t, "the line in Activity", func() bool { return strings.Contains(lastShown(w), released) })

	// The next start still shows the old panel for a moment. The question is
	// closed, so nothing starts a second time.
	s := w.v2CardState()
	s.mu.Lock()
	s.limitResumed = nil
	s.mu.Unlock()
	w.startLimitWaits(panel, time.Now())
	w.commandWG.Wait()
	if got := strings.Count(lastShown(w), released); got != 1 {
		t.Errorf("it started %d times:\n%s", got, lastShown(w))
	}
}

func lastShown(w *Workspace) string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.state.LastOutput
}
